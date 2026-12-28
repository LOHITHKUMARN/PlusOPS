import React, { useState } from 'react';
import { CheckCircle2, Layers, Plus, Shield, Users } from 'lucide-react';
import { api, Member, Organization, Workspace } from '../lib/api';

interface OverviewViewProps {
  activeOrg: Organization | null;
  workspaces: Workspace[];
  members: Member[];
  hostCount: number;
  onlineHostCount: number;
  apiStatus: string;
  onRefreshOrgData: () => Promise<void>;
}

export function OverviewView({
  activeOrg,
  workspaces,
  members,
  hostCount,
  onlineHostCount,
  apiStatus,
  onRefreshOrgData,
}: OverviewViewProps) {
  const [wsName, setWsName] = useState('');
  const [wsEnv, setWsEnv] = useState('staging');
  const [memberEmail, setMemberEmail] = useState('');
  const [memberRole, setMemberRole] = useState('engineer');
  const [feedback, setFeedback] = useState<string | null>(null);

  async function handleCreateWorkspace(e: React.FormEvent) {
    e.preventDefault();
    if (!activeOrg || !wsName.trim()) return;
    setFeedback(null);
    try {
      await api.createWorkspace(activeOrg.id, wsName.trim(), wsEnv);
      setWsName('');
      await onRefreshOrgData();
      setFeedback('Workspace created.');
    } catch (err) {
      setFeedback(err instanceof Error ? err.message : 'Failed to create workspace');
    }
  }

  async function handleAddMember(e: React.FormEvent) {
    e.preventDefault();
    if (!activeOrg || !memberEmail.trim()) return;
    setFeedback(null);
    try {
      await api.addMember(activeOrg.id, memberEmail.trim(), memberRole);
      setMemberEmail('');
      await onRefreshOrgData();
      setFeedback('Member role updated.');
    } catch (err) {
      setFeedback(err instanceof Error ? err.message : 'Failed to update member');
    }
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-xl font-semibold text-white">PulseOps Overview</h1>
          <p className="text-xs text-slate-400">
            Phase 1 Foundation — Authentication, Multi-Tenant Workspaces & RBAC
          </p>
        </div>
        <div className="inline-flex items-center gap-2 rounded-full border border-emerald-500/30 bg-emerald-500/10 px-3 py-1 text-xs text-emerald-300">
          <CheckCircle2 className="h-3.5 w-3.5" />
          <span>API: {apiStatus}</span>
        </div>
      </div>

      <div className="grid grid-cols-1 md:grid-cols-4 gap-4">
        <div className="rounded-xl border border-slate-800 bg-[#0d1322] p-4">
          <div className="text-xs text-slate-400">Active Organization</div>
          <div className="mt-1 text-lg font-semibold text-white truncate">{activeOrg?.name ?? '—'}</div>
          <div className="mt-1 text-[11px] text-cyan-400 uppercase tracking-wider">{activeOrg?.role ?? 'member'}</div>
        </div>

        <div className="rounded-xl border border-slate-800 bg-[#0d1322] p-4">
          <div className="text-xs text-slate-400">Workspaces</div>
          <div className="mt-1 text-lg font-semibold text-white">{workspaces.length}</div>
          <div className="mt-1 text-[11px] text-slate-500">Isolated environments</div>
        </div>

        <div className="rounded-xl border border-slate-800 bg-[#0d1322] p-4">
          <div className="text-xs text-slate-400">Team Members</div>
          <div className="mt-1 text-lg font-semibold text-white">{members.length}</div>
          <div className="mt-1 text-[11px] text-slate-500">RBAC scoped</div>
        </div>

        <div className="rounded-xl border border-slate-800 bg-[#0d1322] p-4">
          <div className="text-xs text-slate-400">Monitored Hosts</div>
          <div className="mt-1 text-lg font-semibold text-white">{hostCount}</div>
          <div className="mt-1 text-[11px] text-slate-500">{onlineHostCount} online in workspace</div>
        </div>
      </div>

      {feedback && (
        <div className="rounded-lg border border-cyan-500/30 bg-cyan-500/10 px-4 py-2 text-xs text-cyan-200">
          {feedback}
        </div>
      )}

      <div className="grid grid-cols-1 lg:grid-cols-2 gap-6">
        <div className="rounded-xl border border-slate-800 bg-[#0d1322] p-5 space-y-4">
          <div className="flex items-center gap-2 text-sm font-semibold text-white">
            <Layers className="h-4 w-4 text-cyan-400" />
            <span>Workspaces</span>
          </div>

          <div className="divide-y divide-slate-800/80">
            {workspaces.map((ws) => (
              <div key={ws.id} className="py-2.5 flex items-center justify-between text-xs">
                <div>
                  <div className="font-medium text-slate-200">{ws.name}</div>
                  <div className="text-slate-500">{ws.slug}</div>
                </div>
                <span className="rounded-md bg-slate-800 px-2 py-0.5 text-[11px] text-cyan-300">
                  {ws.environment}
                </span>
              </div>
            ))}
          </div>

          <form onSubmit={handleCreateWorkspace} className="pt-2 flex gap-2">
            <input
              type="text"
              value={wsName}
              onChange={(e) => setWsName(e.target.value)}
              placeholder="New workspace name"
              className="flex-1 rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-xs text-white placeholder-slate-500 focus:border-cyan-500 focus:outline-none"
            />
            <select
              value={wsEnv}
              onChange={(e) => setWsEnv(e.target.value)}
              className="rounded-lg border border-slate-700 bg-slate-900 px-2.5 py-1.5 text-xs text-slate-200 focus:border-cyan-500 focus:outline-none"
            >
              <option value="production">production</option>
              <option value="staging">staging</option>
              <option value="development">development</option>
            </select>
            <button
              type="submit"
              className="inline-flex items-center gap-1 rounded-lg bg-cyan-500 px-3 py-1.5 text-xs font-semibold text-slate-950 hover:bg-cyan-400"
            >
              <Plus className="h-3.5 w-3.5" />
              Add
            </button>
          </form>
        </div>

        <div className="rounded-xl border border-slate-800 bg-[#0d1322] p-5 space-y-4">
          <div className="flex items-center gap-2 text-sm font-semibold text-white">
            <Users className="h-4 w-4 text-cyan-400" />
            <span>Team & RBAC</span>
          </div>

          <div className="divide-y divide-slate-800/80">
            {members.map((m) => (
              <div key={m.user_id} className="py-2.5 flex items-center justify-between text-xs">
                <div>
                  <div className="font-medium text-slate-200">{m.full_name}</div>
                  <div className="text-slate-500">{m.email}</div>
                </div>
                <span className="inline-flex items-center gap-1 rounded-md bg-slate-800 px-2 py-0.5 text-[11px] text-slate-200">
                  <Shield className="h-3 w-3 text-cyan-400" />
                  {m.role}
                </span>
              </div>
            ))}
          </div>

          <form onSubmit={handleAddMember} className="pt-2 flex gap-2">
            <input
              type="email"
              value={memberEmail}
              onChange={(e) => setMemberEmail(e.target.value)}
              placeholder="Existing user email"
              className="flex-1 rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-xs text-white placeholder-slate-500 focus:border-cyan-500 focus:outline-none"
            />
            <select
              value={memberRole}
              onChange={(e) => setMemberRole(e.target.value)}
              className="rounded-lg border border-slate-700 bg-slate-900 px-2.5 py-1.5 text-xs text-slate-200 focus:border-cyan-500 focus:outline-none"
            >
              <option value="org_admin">org_admin</option>
              <option value="engineer">engineer</option>
              <option value="developer">developer</option>
              <option value="viewer">viewer</option>
            </select>
            <button
              type="submit"
              className="rounded-lg bg-cyan-500 px-3 py-1.5 text-xs font-semibold text-slate-950 hover:bg-cyan-400"
            >
              Assign
            </button>
          </form>
        </div>
      </div>
    </div>
  );
}
