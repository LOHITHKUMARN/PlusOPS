import React, { useCallback, useEffect, useState } from 'react';
import { Cpu, HardDrive, Key, Network, RefreshCw, Server, ShieldOff, Trash2 } from 'lucide-react';
import { AgentToken, api, HostMetricSample, HostSummary } from '../lib/api';

interface HostsViewProps {
  orgId: string;
  workspaceId: string;
  userRole: string;
}

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  const i = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  return `${(bytes / Math.pow(1024, i)).toFixed(1)} ${units[i]}`;
}

export function HostsView({ orgId, workspaceId, userRole }: HostsViewProps) {
  const [hosts, setHosts] = useState<HostSummary[]>([]);
  const [tokens, setTokens] = useState<AgentToken[]>([]);
  const [selectedHostId, setSelectedHostId] = useState<string | null>(null);
  const [samples, setSamples] = useState<HostMetricSample[]>([]);
  const [tokenName, setTokenName] = useState('');
  const [newRawToken, setNewRawToken] = useState<string | null>(null);
  const [confirmRevokeHostId, setConfirmRevokeHostId] = useState<string | null>(null);
  const [feedback, setFeedback] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const canManageCredentials =
    userRole === 'super_admin' || userRole === 'org_admin' || userRole === 'engineer';

  const loadData = useCallback(async () => {
    if (!orgId || !workspaceId) return;
    try {
      const [hostsRes, tokensRes] = await Promise.all([
        api.listHosts(orgId, workspaceId),
        api.listAgentTokens(orgId, workspaceId),
      ]);
      setHosts(hostsRes.hosts);
      setTokens(tokensRes.agent_tokens);
      if (selectedHostId) {
        const mRes = await api.getHostMetrics(orgId, workspaceId, selectedHostId);
        setSamples(mRes.samples);
      }
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load hosts');
    } finally {
      setLoading(false);
    }
  }, [orgId, workspaceId, selectedHostId]);

  useEffect(() => {
    void loadData();
    const timer = setInterval(() => void loadData(), 5000);
    return () => clearInterval(timer);
  }, [loadData]);

  async function handleCreateToken(e: React.FormEvent) {
    e.preventDefault();
    if (!tokenName.trim()) return;
    setError(null);
    try {
      const res = await api.createAgentToken(orgId, workspaceId, tokenName.trim());
      setNewRawToken(res.raw_token);
      setTokenName('');
      await loadData();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to create token');
    }
  }

  async function handleRevoke(tokenId: string) {
    setError(null);
    try {
      await api.revokeAgentToken(orgId, workspaceId, tokenId);
      await loadData();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to revoke token');
    }
  }

  async function handleRevokeHostCredential(hostId: string) {
    setError(null);
    setFeedback(null);
    try {
      await api.revokeHostCredential(orgId, workspaceId, hostId);
      setConfirmRevokeHostId(null);
      setFeedback('Host runtime credential revoked.');
      await loadData();
    } catch (err) {
      setConfirmRevokeHostId(null);
      setError(err instanceof Error ? err.message : 'Failed to revoke host credential');
    }
  }

  const selectedHost = hosts.find((h) => h.id === selectedHostId) ?? null;

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-xl font-semibold text-white">Monitored Hosts</h1>
          <p className="text-xs text-slate-400">
            Real-time infrastructure telemetry streamed from PulseOps Go Agents
          </p>
        </div>
        <button
          type="button"
          onClick={() => void loadData()}
          className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-xs text-slate-200 hover:bg-slate-800"
        >
          <RefreshCw className="h-3.5 w-3.5" />
          <span>Refresh</span>
        </button>
      </div>

      {error && (
        <div className="rounded-lg border border-rose-500/40 bg-rose-500/10 px-4 py-2 text-xs text-rose-300">
          {error}
        </div>
      )}

      {feedback && (
        <div className="rounded-lg border border-emerald-500/40 bg-emerald-500/10 px-4 py-2 text-xs text-emerald-300">
          {feedback}
        </div>
      )}

      <div className="rounded-xl border border-slate-800 bg-[#0d1322] overflow-hidden">
        <div className="px-5 py-3.5 border-b border-slate-800 flex items-center gap-2 text-sm font-semibold text-white">
          <Server className="h-4 w-4 text-cyan-400" />
          <span>Hosts ({hosts.length})</span>
        </div>
        {loading && hosts.length === 0 ? (
          <div className="p-8 text-center text-xs text-slate-400">Loading workspace hosts...</div>
        ) : hosts.length === 0 ? (
          <div className="p-8 text-center text-xs text-slate-400">
            No hosts registered yet. Generate an agent token below and start <code className="text-cyan-300">pulseops-agent</code> on your Windows or Linux machine.
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="bg-slate-900/70 text-slate-400 uppercase text-[10px] tracking-wider">
                <tr>
                  <th className="px-4 py-2.5">Host</th>
                  <th className="px-4 py-2.5">Status</th>
                  <th className="px-4 py-2.5">OS / Arch</th>
                  <th className="px-4 py-2.5">CPU</th>
                  <th className="px-4 py-2.5">Memory</th>
                  <th className="px-4 py-2.5">Disk</th>
                  <th className="px-4 py-2.5">Net Rx / Tx</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-800/80">
                {hosts.map((h) => (
                  <tr
                    key={h.id}
                    onClick={() => setSelectedHostId(h.id)}
                    className={`cursor-pointer transition-colors ${
                      selectedHostId === h.id ? 'bg-cyan-500/10' : 'hover:bg-slate-800/40'
                    }`}
                  >
                    <td className="px-4 py-3">
                      <div className="font-medium text-white">{h.hostname}</div>
                      <div className="text-[11px] text-slate-500">{h.ip_address}</div>
                    </td>
                    <td className="px-4 py-3">
                      <span
                        className={`inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-[11px] font-medium ${
                          h.status === 'online'
                            ? 'bg-emerald-500/15 text-emerald-300'
                            : h.status === 'stale'
                              ? 'bg-amber-500/15 text-amber-300'
                              : 'bg-rose-500/15 text-rose-300'
                        }`}
                      >
                        <span
                          className={`h-1.5 w-1.5 rounded-full ${
                            h.status === 'online'
                              ? 'bg-emerald-400'
                              : h.status === 'stale'
                                ? 'bg-amber-400'
                                : 'bg-rose-400'
                          }`}
                        />
                        {h.status}
                      </span>
                    </td>
                    <td className="px-4 py-3 text-slate-300">
                      {h.platform || h.os} ({h.arch})
                    </td>
                    <td className="px-4 py-3 text-slate-200 font-mono">{h.cpu_usage_pct.toFixed(1)}%</td>
                    <td className="px-4 py-3 text-slate-200 font-mono">
                      {h.memory_used_pct.toFixed(1)}% ({formatBytes(h.total_memory_bytes)})
                    </td>
                    <td className="px-4 py-3 text-slate-200 font-mono">{h.disk_used_pct.toFixed(1)}%</td>
                    <td className="px-4 py-3 text-slate-300 font-mono">
                      {formatBytes(h.net_rx_bytes_sec)}/s / {formatBytes(h.net_tx_bytes_sec)}/s
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {selectedHost && (
        <div className="rounded-xl border border-slate-800 bg-[#0d1322] p-5 space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <h2 className="text-sm font-semibold text-white">
                Live Telemetry — {selectedHost.hostname}
              </h2>
              <span className="text-[11px] text-slate-400">
                {selectedHost.cpu_cores} cores • {selectedHost.process_count} processes
              </span>
            </div>
            {canManageCredentials && (
              confirmRevokeHostId === selectedHost.id ? (
                <div className="flex items-center gap-2">
                  <span className="text-[11px] text-amber-300">Revoke runtime credential?</span>
                  <button
                    type="button"
                    onClick={() => void handleRevokeHostCredential(selectedHost.id)}
                    className="rounded-md bg-rose-600 px-2.5 py-1 text-[11px] font-medium text-white hover:bg-rose-500"
                  >
                    Confirm Revoke
                  </button>
                  <button
                    type="button"
                    onClick={() => setConfirmRevokeHostId(null)}
                    className="rounded-md border border-slate-700 px-2.5 py-1 text-[11px] text-slate-300 hover:bg-slate-800"
                  >
                    Cancel
                  </button>
                </div>
              ) : (
                <button
                  type="button"
                  onClick={() => setConfirmRevokeHostId(selectedHost.id)}
                  className="inline-flex items-center gap-1.5 rounded-lg border border-rose-500/40 bg-rose-500/10 px-3 py-1.5 text-xs text-rose-300 hover:bg-rose-500/20"
                >
                  <ShieldOff className="h-3.5 w-3.5" />
                  <span>Revoke Credential</span>
                </button>
              )
            )}
          </div>
          <div className="grid grid-cols-1 sm:grid-cols-3 gap-4">
            <div className="rounded-lg border border-slate-800 bg-slate-900/60 p-3">
              <div className="flex items-center gap-2 text-xs text-slate-400">
                <Cpu className="h-3.5 w-3.5 text-cyan-400" />
                <span>CPU Utilization</span>
              </div>
              <div className="mt-1 text-lg font-semibold text-white font-mono">
                {selectedHost.cpu_usage_pct.toFixed(2)}%
              </div>
            </div>
            <div className="rounded-lg border border-slate-800 bg-slate-900/60 p-3">
              <div className="flex items-center gap-2 text-xs text-slate-400">
                <HardDrive className="h-3.5 w-3.5 text-cyan-400" />
                <span>Memory & Disk</span>
              </div>
              <div className="mt-1 text-lg font-semibold text-white font-mono">
                {selectedHost.memory_used_pct.toFixed(1)}% / {selectedHost.disk_used_pct.toFixed(1)}%
              </div>
            </div>
            <div className="rounded-lg border border-slate-800 bg-slate-900/60 p-3">
              <div className="flex items-center gap-2 text-xs text-slate-400">
                <Network className="h-3.5 w-3.5 text-cyan-400" />
                <span>Recent Samples</span>
              </div>
              <div className="mt-1 text-lg font-semibold text-white font-mono">
                {samples.length} points
              </div>
            </div>
          </div>
        </div>
      )}

      <div className="rounded-xl border border-slate-800 bg-[#0d1322] p-5 space-y-4">
        <div className="flex items-center gap-2 text-sm font-semibold text-white">
          <Key className="h-4 w-4 text-cyan-400" />
          <span>Agent Tokens</span>
        </div>

        {newRawToken && (
          <div className="rounded-lg border border-emerald-500/40 bg-emerald-500/10 p-3 space-y-1.5 text-xs">
            <div className="font-semibold text-emerald-300">
              Agent token created (copy now — shown once):
            </div>
            <code className="block break-all rounded bg-slate-950 p-2 text-cyan-300">
              go run ./agent/cmd/pulseops-agent --token {newRawToken}
            </code>
          </div>
        )}

        <form onSubmit={handleCreateToken} className="flex gap-2">
          <input
            type="text"
            value={tokenName}
            onChange={(e) => setTokenName(e.target.value)}
            placeholder="Token name (e.g. windows-laptop)"
            className="flex-1 rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-xs text-white placeholder-slate-500 focus:border-cyan-500 focus:outline-none"
          />
          <button
            type="submit"
            className="rounded-lg bg-cyan-500 px-3 py-1.5 text-xs font-semibold text-slate-950 hover:bg-cyan-400"
          >
            Generate Token
          </button>
        </form>

        <div className="divide-y divide-slate-800/80">
          {tokens.map((t) => (
            <div key={t.id} className="py-2.5 flex items-center justify-between text-xs">
              <div>
                <div className="font-medium text-slate-200">{t.name}</div>
                <div className="text-slate-500 font-mono">
                  {t.token_prefix}... {t.revoked_at ? '(revoked)' : ''}
                </div>
              </div>
              {!t.revoked_at && (
                <button
                  type="button"
                  onClick={() => void handleRevoke(t.id)}
                  className="inline-flex items-center gap-1 rounded-md border border-slate-700 px-2 py-1 text-[11px] text-rose-300 hover:bg-rose-500/10"
                >
                  <Trash2 className="h-3 w-3" />
                  Revoke
                </button>
              )}
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
