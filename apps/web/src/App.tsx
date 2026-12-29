import { useCallback, useEffect, useState } from 'react';
import { LogOut, Sun, Moon } from 'lucide-react';
import {
  api,
  clearAuthSession,
  getAccessToken,
  Member,
  Organization,
  tryRefreshToken,
  User,
  Workspace,
} from './lib/api';
import { AuthView } from './components/AuthView';
import { Sidebar } from './components/Sidebar';
import { OverviewView } from './components/OverviewView';
import { HostsView } from './components/HostsView';
import { LiveMonitoringView } from './components/LiveMonitoringView';

export function App() {
  const [user, setUser] = useState<User | null>(null);
  const [orgs, setOrgs] = useState<Organization[]>([]);
  const [activeOrgId, setActiveOrgId] = useState<string>('');
  const [workspaces, setWorkspaces] = useState<Workspace[]>([]);
  const [activeWorkspaceId, setActiveWorkspaceId] = useState<string>('');
  const [members, setMembers] = useState<Member[]>([]);
  const [hostCount, setHostCount] = useState(0);
  const [onlineHostCount, setOnlineHostCount] = useState(0);
  const [activePage, setActivePage] = useState('overview');
  const [apiStatus, setApiStatus] = useState('checking...');
  const [booting, setBooting] = useState(true);
  const [darkMode, setDarkMode] = useState(true);

  const loadWorkspaceHosts = useCallback(async (orgId: string, wsId: string) => {
    if (!orgId || !wsId) {
      setHostCount(0);
      setOnlineHostCount(0);
      return;
    }
    try {
      const hRes = await api.listHosts(orgId, wsId);
      setHostCount(hRes.hosts.length);
      setOnlineHostCount(hRes.hosts.filter((h) => h.status === 'online').length);
    } catch {
      setHostCount(0);
      setOnlineHostCount(0);
    }
  }, []);

  const loadOrgDetails = useCallback(async (orgId: string) => {
    if (!orgId) return;
    const [wsRes, memRes] = await Promise.all([
      api.listWorkspaces(orgId),
      api.listMembers(orgId),
    ]);
    setWorkspaces(wsRes.workspaces);
    setMembers(memRes.members);
    const nextWsId = wsRes.workspaces[0]?.id ?? '';
    setActiveWorkspaceId(nextWsId);
    await loadWorkspaceHosts(orgId, nextWsId);
  }, [loadWorkspaceHosts]);

  const loadSession = useCallback(async () => {
    if (!getAccessToken()) {
      const refreshed = await tryRefreshToken();
      if (!refreshed) {
        setBooting(false);
        return;
      }
    }
    try {
      const [meRes, orgsRes, healthRes] = await Promise.all([
        api.me(),
        api.listOrganizations(),
        api.health(),
      ]);
      setUser(meRes.user);
      setOrgs(orgsRes.organizations);
      setApiStatus(`${healthRes.status} (${healthRes.version})`);
      if (orgsRes.organizations.length > 0) {
        const firstOrgId = orgsRes.organizations[0].id;
        setActiveOrgId(firstOrgId);
        await loadOrgDetails(firstOrgId);
      }
    } catch {
      clearAuthSession();
      setUser(null);
    } finally {
      setBooting(false);
    }
  }, [loadOrgDetails]);

  useEffect(() => {
    void loadSession();
  }, [loadSession]);

  useEffect(() => {
    document.documentElement.classList.toggle('dark', darkMode);
  }, [darkMode]);

  async function handleLogout() {
    await api.logout().catch(() => undefined);
    clearAuthSession();
    setUser(null);
    setOrgs([]);
    setWorkspaces([]);
    setMembers([]);
    setActivePage('overview');
  }

  if (booting) {
    return (
      <div className="min-h-screen bg-[#060913] flex items-center justify-center text-sm text-slate-400">
        Initializing PulseOps...
      </div>
    );
  }

  if (!user) {
    return <AuthView onSuccess={() => void loadSession()} />;
  }

  const activeOrg = orgs.find((o) => o.id === activeOrgId) ?? null;

  return (
    <div className="min-h-screen bg-[#060913] text-slate-100 flex">
      <Sidebar activePage={activePage} onSelect={setActivePage} />

      <div className="flex-1 flex flex-col min-w-0">
        <header className="h-14 border-b border-slate-800/80 bg-[#080d1a] px-6 flex items-center justify-between gap-4">
          <div className="flex items-center gap-3">
            <select
              value={activeOrgId}
              onChange={(e) => {
                const nextId = e.target.value;
                setActiveOrgId(nextId);
                void loadOrgDetails(nextId);
              }}
              className="rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-xs text-slate-200 focus:border-cyan-500 focus:outline-none"
            >
              {orgs.map((o) => (
                <option key={o.id} value={o.id}>
                  {o.name}
                </option>
              ))}
            </select>
            <select
              value={activeWorkspaceId}
              onChange={(e) => {
                const wsId = e.target.value;
                setActiveWorkspaceId(wsId);
                void loadWorkspaceHosts(activeOrgId, wsId);
              }}
              aria-label="Active workspace"
              className="rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-xs text-slate-300 focus:border-cyan-500 focus:outline-none"
            >
              {workspaces.map((ws) => (
                <option key={ws.id} value={ws.id}>
                  {ws.name} ({ws.environment})
                </option>
              ))}
            </select>
          </div>

          <div className="flex items-center gap-3">
            <button
              type="button"
              onClick={() => setDarkMode((d) => !d)}
              className="p-2 rounded-lg border border-slate-800 text-slate-400 hover:text-white hover:bg-slate-800/60"
              title="Toggle theme"
            >
              {darkMode ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
            </button>
            <div className="text-right hidden sm:block">
              <div className="text-xs font-medium text-slate-200">{user.full_name}</div>
              <div className="text-[11px] text-slate-500">{user.email}</div>
            </div>
            <button
              type="button"
              onClick={() => void handleLogout()}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-800 px-3 py-1.5 text-xs text-slate-300 hover:bg-slate-800/60 hover:text-white"
            >
              <LogOut className="h-3.5 w-3.5" />
              <span>Logout</span>
            </button>
          </div>
        </header>

        <main className="flex-1 p-6 overflow-y-auto">
          {activePage === 'overview' || activePage === 'team' ? (
            <OverviewView
              activeOrg={activeOrg}
              workspaces={workspaces}
              members={members}
              hostCount={hostCount}
              onlineHostCount={onlineHostCount}
              apiStatus={apiStatus}
              onRefreshOrgData={() => loadOrgDetails(activeOrgId)}
            />
          ) : activePage === 'live' && activeOrg && activeWorkspaceId ? (
            <LiveMonitoringView orgId={activeOrg.id} workspaceId={activeWorkspaceId} />
          ) : activePage === 'hosts' && activeOrg && activeWorkspaceId ? (
            <HostsView
              orgId={activeOrg.id}
              workspaceId={activeWorkspaceId}
              userRole={user.is_super_admin ? 'super_admin' : activeOrg.role}
            />
          ) : (
            <div className="rounded-xl border border-slate-800 bg-[#0d1322] p-8 text-center">
              <h2 className="text-lg font-semibold text-white capitalize">{activePage}</h2>
              <p className="mt-2 text-xs text-slate-400">
                This module is scheduled for an upcoming development phase. Phase 1.5 security hardening is active.
              </p>
            </div>
          )}
        </main>
      </div>
    </div>
  );
}

export default App;
