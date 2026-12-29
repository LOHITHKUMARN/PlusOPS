import React, { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Cpu,
  GitCompare,
  HardDrive,
  Key,
  Network,
  Radio,
  RefreshCw,
  Search,
  Server,
  ShieldOff,
  Trash2,
} from 'lucide-react';
import { AgentToken, api, HostMetricSample, HostSummary } from '../lib/api';
import { ChartSeries, MetricChart } from './MetricChart';
import { useWorkspaceSocket, WorkspaceEvent } from '../hooks/useWorkspaceSocket';

interface HostsViewProps {
  orgId: string;
  workspaceId: string;
  userRole: string;
}

type TimeRange = '15m' | '1h' | '6h' | '24h';

const RANGE_MINUTES: Record<TimeRange, number> = {
  '15m': 15,
  '1h': 60,
  '6h': 360,
  '24h': 1440,
};

const COMPARE_COLORS = ['#06b6d4', '#a855f7', '#10b981', '#f59e0b'];

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  const i = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  return `${(bytes / Math.pow(1024, i)).toFixed(1)} ${units[i]}`;
}

function formatUptime(sec: number): string {
  if (!sec || sec <= 0) return '0m';
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  if (d > 0) return `${d}d ${h}h`;
  if (h > 0) return `${h}h ${m}m`;
  return `${m}m`;
}

export function HostsView({ orgId, workspaceId, userRole }: HostsViewProps) {
  const [hosts, setHosts] = useState<HostSummary[]>([]);
  const [tokens, setTokens] = useState<AgentToken[]>([]);
  const [selectedHostId, setSelectedHostId] = useState<string | null>(null);
  const [samples, setSamples] = useState<HostMetricSample[]>([]);
  const [timeRange, setTimeRange] = useState<TimeRange>('1h');

  const [search, setSearch] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | 'online' | 'stale' | 'offline'>('all');
  const [osFilter, setOsFilter] = useState<string>('all');

  const [compareIds, setCompareIds] = useState<string[]>([]);
  const [compareMode, setCompareMode] = useState(false);
  const [compareSamples, setCompareSamples] = useState<Record<string, HostMetricSample[]>>({});

  const [tokenName, setTokenName] = useState('');
  const [newRawToken, setNewRawToken] = useState<string | null>(null);
  const [confirmRevokeHostId, setConfirmRevokeHostId] = useState<string | null>(null);
  const [feedback, setFeedback] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const canManageCredentials =
    userRole === 'super_admin' || userRole === 'org_admin' || userRole === 'engineer';

  const getRangeBounds = useCallback((range: TimeRange) => {
    const to = new Date();
    const from = new Date(to.getTime() - RANGE_MINUTES[range] * 60_000);
    return { from: from.toISOString(), to: to.toISOString() };
  }, []);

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
        const { from, to } = getRangeBounds(timeRange);
        const mRes = await api.getHostMetrics(orgId, workspaceId, selectedHostId, from, to, 240);
        setSamples(mRes.samples);
      }
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load hosts');
    } finally {
      setLoading(false);
    }
  }, [orgId, workspaceId, selectedHostId, timeRange, getRangeBounds]);

  useEffect(() => {
    void loadData();
    const timer = setInterval(() => void loadData(), 15000);
    return () => clearInterval(timer);
  }, [loadData]);

  useEffect(() => {
    if (!compareMode || compareIds.length === 0) return;
    const { from, to } = getRangeBounds(timeRange);
    void Promise.all(
      compareIds.map(async (id) => {
        const res = await api.getHostMetrics(orgId, workspaceId, id, from, to, 120);
        return [id, res.samples] as const;
      }),
    ).then((entries) => {
      const map: Record<string, HostMetricSample[]> = {};
      for (const [id, list] of entries) map[id] = list;
      setCompareSamples(map);
    });
  }, [compareMode, compareIds, orgId, workspaceId, timeRange, getRangeBounds]);

  const handleSocketEvent = useCallback(
    (ev: WorkspaceEvent) => {
      if (!ev.host_id || !ev.payload) return;
      if (ev.type === 'metric_sample') {
        const sample = ev.payload;
        setHosts((prev) =>
          prev.map((h) =>
            h.id === ev.host_id
              ? {
                  ...h,
                  status: 'online',
                  cpu_usage_pct: sample.cpu_usage_pct ?? h.cpu_usage_pct,
                  memory_used_pct: sample.memory_used_pct ?? h.memory_used_pct,
                  swap_used_pct: sample.swap_used_pct ?? h.swap_used_pct,
                  disk_used_pct: sample.disk_used_pct ?? h.disk_used_pct,
                  net_rx_bytes_sec: sample.net_rx_bytes_sec ?? h.net_rx_bytes_sec,
                  net_tx_bytes_sec: sample.net_tx_bytes_sec ?? h.net_tx_bytes_sec,
                  uptime_seconds: sample.uptime_seconds ?? h.uptime_seconds,
                  process_count: sample.process_count ?? h.process_count,
                }
              : h,
          ),
        );
        if (selectedHostId === ev.host_id) {
          setSamples((prev) => [sample, ...prev].slice(0, 240));
        }
      } else if (ev.type === 'host_heartbeat') {
        setHosts((prev) =>
          prev.map((h) => (h.id === ev.host_id ? { ...h, status: 'online' } : h)),
        );
      }
    },
    [selectedHostId],
  );

  const wsStatus = useWorkspaceSocket(orgId, workspaceId, handleSocketEvent);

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

  function toggleCompare(hostId: string) {
    setCompareIds((prev) =>
      prev.includes(hostId)
        ? prev.filter((id) => id !== hostId)
        : prev.length < 4
          ? [...prev, hostId]
          : prev,
    );
  }

  const uniqueOS = useMemo(
    () => Array.from(new Set(hosts.map((h) => h.os).filter(Boolean))),
    [hosts],
  );

  const filteredHosts = useMemo(() => {
    const q = search.trim().toLowerCase();
    return hosts.filter((h) => {
      if (statusFilter !== 'all' && h.status !== statusFilter) return false;
      if (osFilter !== 'all' && h.os !== osFilter) return false;
      if (q && !h.hostname.toLowerCase().includes(q) && !h.ip_address.toLowerCase().includes(q)) {
        return false;
      }
      return true;
    });
  }, [hosts, search, statusFilter, osFilter]);

  const orderedSamples = useMemo(
    () => [...samples].sort((a, b) => a.collected_at.localeCompare(b.collected_at)),
    [samples],
  );

  const cpuMemSeries: ChartSeries[] = useMemo(
    () => [
      {
        name: 'CPU %',
        color: '#06b6d4',
        area: true,
        data: orderedSamples.map((s) => [s.collected_at, Number(s.cpu_usage_pct.toFixed(2))]),
      },
      {
        name: 'Memory %',
        color: '#a855f7',
        area: true,
        data: orderedSamples.map((s) => [s.collected_at, Number(s.memory_used_pct.toFixed(2))]),
      },
    ],
    [orderedSamples],
  );

  const netSeries: ChartSeries[] = useMemo(
    () => [
      {
        name: 'Net Rx (KB/s)',
        color: '#10b981',
        data: orderedSamples.map((s) => [s.collected_at, Number((s.net_rx_bytes_sec / 1024).toFixed(2))]),
      },
      {
        name: 'Net Tx (KB/s)',
        color: '#f59e0b',
        data: orderedSamples.map((s) => [s.collected_at, Number((s.net_tx_bytes_sec / 1024).toFixed(2))]),
      },
    ],
    [orderedSamples],
  );

  const diskSeries: ChartSeries[] = useMemo(
    () => [
      {
        name: 'Disk Read (KB/s)',
        color: '#38bdf8',
        data: orderedSamples.map((s) => [s.collected_at, Number((s.disk_read_bytes_sec / 1024).toFixed(2))]),
      },
      {
        name: 'Disk Write (KB/s)',
        color: '#fb7185',
        data: orderedSamples.map((s) => [s.collected_at, Number((s.disk_write_bytes_sec / 1024).toFixed(2))]),
      },
    ],
    [orderedSamples],
  );

  const compareCPUSeries: ChartSeries[] = useMemo(
    () =>
      compareIds.map((id, idx) => {
        const host = hosts.find((h) => h.id === id);
        const list = [...(compareSamples[id] ?? [])].sort((a, b) =>
          a.collected_at.localeCompare(b.collected_at),
        );
        return {
          name: host?.hostname ?? id.slice(0, 8),
          color: COMPARE_COLORS[idx % COMPARE_COLORS.length],
          data: list.map((s) => [s.collected_at, Number(s.cpu_usage_pct.toFixed(2))]),
        };
      }),
    [compareIds, compareSamples, hosts],
  );

  const compareMemSeries: ChartSeries[] = useMemo(
    () =>
      compareIds.map((id, idx) => {
        const host = hosts.find((h) => h.id === id);
        const list = [...(compareSamples[id] ?? [])].sort((a, b) =>
          a.collected_at.localeCompare(b.collected_at),
        );
        return {
          name: host?.hostname ?? id.slice(0, 8),
          color: COMPARE_COLORS[idx % COMPARE_COLORS.length],
          data: list.map((s) => [s.collected_at, Number(s.memory_used_pct.toFixed(2))]),
        };
      }),
    [compareIds, compareSamples, hosts],
  );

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
        <div className="flex items-center gap-2">
          <span
            className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-[11px] ${
              wsStatus === 'live'
                ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-300'
                : 'border-slate-700 bg-slate-900 text-slate-400'
            }`}
          >
            <Radio className="h-3 w-3" />
            <span>WS: {wsStatus}</span>
          </span>
          <button
            type="button"
            onClick={() => setCompareMode((m) => !m)}
            disabled={compareIds.length < 2 && !compareMode}
            className={`inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs transition ${
              compareMode
                ? 'border-cyan-500/40 bg-cyan-500/15 text-cyan-300'
                : 'border-slate-700 bg-slate-900 text-slate-200 hover:bg-slate-800 disabled:opacity-40'
            }`}
          >
            <GitCompare className="h-3.5 w-3.5" />
            <span>Compare ({compareIds.length})</span>
          </button>
          <button
            type="button"
            onClick={() => void loadData()}
            className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-xs text-slate-200 hover:bg-slate-800"
          >
            <RefreshCw className="h-3.5 w-3.5" />
            <span>Refresh</span>
          </button>
        </div>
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
        <div className="px-5 py-3.5 border-b border-slate-800 flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2 text-sm font-semibold text-white">
            <Server className="h-4 w-4 text-cyan-400" />
            <span>Hosts ({filteredHosts.length})</span>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative">
              <Search className="h-3.5 w-3.5 text-slate-500 absolute left-2.5 top-2" />
              <input
                type="text"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Filter hostname or IP..."
                className="rounded-lg border border-slate-700 bg-slate-900 pl-8 pr-3 py-1 text-xs text-white placeholder-slate-500 focus:border-cyan-500 focus:outline-none"
              />
            </div>
            <select
              value={statusFilter}
              onChange={(e) => setStatusFilter(e.target.value as 'all' | 'online' | 'stale' | 'offline')}
              className="rounded-lg border border-slate-700 bg-slate-900 px-2.5 py-1 text-xs text-slate-200 focus:border-cyan-500 focus:outline-none"
            >
              <option value="all">All Statuses</option>
              <option value="online">Online</option>
              <option value="stale">Stale</option>
              <option value="offline">Offline</option>
            </select>
            <select
              value={osFilter}
              onChange={(e) => setOsFilter(e.target.value)}
              className="rounded-lg border border-slate-700 bg-slate-900 px-2.5 py-1 text-xs text-slate-200 focus:border-cyan-500 focus:outline-none"
            >
              <option value="all">All OS</option>
              {uniqueOS.map((os) => (
                <option key={os} value={os}>
                  {os}
                </option>
              ))}
            </select>
          </div>
        </div>

        {loading && hosts.length === 0 ? (
          <div className="p-8 text-center text-xs text-slate-400">Loading workspace hosts...</div>
        ) : filteredHosts.length === 0 ? (
          <div className="p-8 text-center text-xs text-slate-400">
            No matching hosts found. Generate an agent token below and start <code className="text-cyan-300">pulseops-agent</code> on your Windows or Linux machine.
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="bg-slate-900/70 text-slate-400 uppercase text-[10px] tracking-wider">
                <tr>
                  <th className="px-3 py-2.5 w-8">Cmp</th>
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
                {filteredHosts.map((h) => (
                  <tr
                    key={h.id}
                    onClick={() => setSelectedHostId(h.id)}
                    className={`cursor-pointer transition-colors ${
                      selectedHostId === h.id ? 'bg-cyan-500/10' : 'hover:bg-slate-800/40'
                    }`}
                  >
                    <td className="px-3 py-3" onClick={(e) => e.stopPropagation()}>
                      <input
                        type="checkbox"
                        checked={compareIds.includes(h.id)}
                        onChange={() => toggleCompare(h.id)}
                        aria-label={`Compare ${h.hostname}`}
                        className="rounded border-slate-600 bg-slate-900 text-cyan-500"
                      />
                    </td>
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

      {compareMode && compareIds.length >= 2 && (
        <div className="rounded-xl border border-cyan-500/30 bg-[#0d1322] p-5 space-y-4">
          <div className="flex items-center justify-between">
            <h2 className="text-sm font-semibold text-white">
              Host Comparison ({compareIds.length} hosts)
            </h2>
            <div className="flex items-center gap-1">
              {(['15m', '1h', '6h', '24h'] as TimeRange[]).map((r) => (
                <button
                  key={r}
                  type="button"
                  onClick={() => setTimeRange(r)}
                  className={`px-2.5 py-1 rounded text-[11px] font-medium ${
                    timeRange === r ? 'bg-cyan-500 text-slate-950' : 'bg-slate-900 text-slate-400 hover:text-white'
                  }`}
                >
                  {r}
                </button>
              ))}
            </div>
          </div>
          <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
            <div className="rounded-lg border border-slate-800 bg-slate-900/50 p-3">
              <MetricChart title="CPU Comparison" unit="%" yMax={100} series={compareCPUSeries} />
            </div>
            <div className="rounded-lg border border-slate-800 bg-slate-900/50 p-3">
              <MetricChart title="Memory Comparison" unit="%" yMax={100} series={compareMemSeries} />
            </div>
          </div>
        </div>
      )}

      {selectedHost && (
        <div className="rounded-xl border border-slate-800 bg-[#0d1322] p-5 space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <h2 className="text-sm font-semibold text-white">
                Host Details & Live Telemetry — {selectedHost.hostname}
              </h2>
              <span className="text-[11px] text-slate-400">
                {selectedHost.physical_cores || selectedHost.cpu_cores} physical / {selectedHost.cpu_cores} logical cores
                • Uptime {formatUptime(selectedHost.uptime_seconds)}
                • {selectedHost.process_count} processes
                {selectedHost.agent_version ? ` • Agent v${selectedHost.agent_version}` : ''}
                {` • Buffer ${selectedHost.buffer_depth}`}
              </span>
            </div>
            <div className="flex items-center gap-2">
              <div className="flex items-center gap-1 mr-2">
                {(['15m', '1h', '6h', '24h'] as TimeRange[]).map((r) => (
                  <button
                    key={r}
                    type="button"
                    onClick={() => setTimeRange(r)}
                    className={`px-2 py-1 rounded text-[11px] font-medium ${
                      timeRange === r ? 'bg-cyan-500 text-slate-950' : 'bg-slate-900 text-slate-400 hover:text-white'
                    }`}
                  >
                    {r}
                  </button>
                ))}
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
                <span>Memory / Swap / Disk</span>
              </div>
              <div className="mt-1 text-lg font-semibold text-white font-mono">
                {selectedHost.memory_used_pct.toFixed(1)}% / {(selectedHost.swap_used_pct ?? 0).toFixed(1)}% / {selectedHost.disk_used_pct.toFixed(1)}%
              </div>
            </div>
            <div className="rounded-lg border border-slate-800 bg-slate-900/60 p-3">
              <div className="flex items-center gap-2 text-xs text-slate-400">
                <Network className="h-3.5 w-3.5 text-cyan-400" />
                <span>Historical Points ({timeRange})</span>
              </div>
              <div className="mt-1 text-lg font-semibold text-white font-mono">
                {samples.length} samples
              </div>
            </div>
          </div>

          <div className="grid grid-cols-1 lg:grid-cols-3 gap-4">
            <div className="rounded-lg border border-slate-800 bg-slate-900/50 p-3">
              <MetricChart title="CPU & Memory" unit="%" yMax={100} series={cpuMemSeries} />
            </div>
            <div className="rounded-lg border border-slate-800 bg-slate-900/50 p-3">
              <MetricChart title="Network Throughput" unit=" KB/s" series={netSeries} />
            </div>
            <div className="rounded-lg border border-slate-800 bg-slate-900/50 p-3">
              <MetricChart title="Disk I/O" unit=" KB/s" series={diskSeries} />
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
