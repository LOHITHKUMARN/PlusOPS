import { useCallback, useEffect, useState } from 'react';
import { Activity, Cpu, HardDrive, Radio, Server } from 'lucide-react';
import { api, HostSummary } from '../lib/api';
import { useWorkspaceSocket, WorkspaceEvent } from '../hooks/useWorkspaceSocket';

interface LiveMonitoringViewProps {
  orgId: string;
  workspaceId: string;
}

export function LiveMonitoringView({ orgId, workspaceId }: LiveMonitoringViewProps) {
  const [hosts, setHosts] = useState<HostSummary[]>([]);
  const [events, setEvents] = useState<WorkspaceEvent[]>([]);
  const [error, setError] = useState<string | null>(null);

  const loadHosts = useCallback(async () => {
    if (!orgId || !workspaceId) return;
    try {
      const res = await api.listHosts(orgId, workspaceId);
      setHosts(res.hosts);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load live hosts');
    }
  }, [orgId, workspaceId]);

  useEffect(() => {
    void loadHosts();
  }, [loadHosts]);

  const handleEvent = useCallback((ev: WorkspaceEvent) => {
    setEvents((prev) => [ev, ...prev].slice(0, 15));
    if (ev.type === 'metric_sample' && ev.host_id && ev.payload) {
      const s = ev.payload;
      setHosts((prev) =>
        prev.map((h) =>
          h.id === ev.host_id
            ? {
                ...h,
                status: 'online',
                cpu_usage_pct: s.cpu_usage_pct ?? h.cpu_usage_pct,
                memory_used_pct: s.memory_used_pct ?? h.memory_used_pct,
                disk_used_pct: s.disk_used_pct ?? h.disk_used_pct,
              }
            : h,
        ),
      );
    }
  }, []);

  const wsStatus = useWorkspaceSocket(orgId, workspaceId, handleEvent);

  const onlineCount = hosts.filter((h) => h.status === 'online').length;
  const staleCount = hosts.filter((h) => h.status === 'stale').length;
  const offlineCount = hosts.filter((h) => h.status === 'offline').length;
  const avgCPU =
    hosts.length > 0 ? hosts.reduce((acc, h) => acc + h.cpu_usage_pct, 0) / hosts.length : 0;
  const avgMem =
    hosts.length > 0 ? hosts.reduce((acc, h) => acc + h.memory_used_pct, 0) / hosts.length : 0;

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-xl font-semibold text-white">Live Monitoring</h1>
          <p className="text-xs text-slate-400">
            Real-time WebSocket infrastructure telemetry across the active workspace
          </p>
        </div>
        <span
          className={`inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs ${
            wsStatus === 'live'
              ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-300'
              : 'border-slate-700 bg-slate-900 text-slate-400'
          }`}
        >
          <Radio className="h-3.5 w-3.5" />
          <span>Stream: {wsStatus}</span>
        </span>
      </div>

      {error && (
        <div className="rounded-lg border border-rose-500/40 bg-rose-500/10 px-4 py-2 text-xs text-rose-300">
          {error}
        </div>
      )}

      <div className="grid grid-cols-1 sm:grid-cols-4 gap-4">
        <div className="rounded-xl border border-slate-800 bg-[#0d1322] p-4">
          <div className="text-xs text-slate-400">Total Hosts</div>
          <div className="mt-1 text-lg font-semibold text-white">{hosts.length}</div>
          <div className="mt-1 text-[11px] text-emerald-400">
            {onlineCount} online • {staleCount} stale • {offlineCount} offline
          </div>
        </div>
        <div className="rounded-xl border border-slate-800 bg-[#0d1322] p-4">
          <div className="flex items-center gap-1.5 text-xs text-slate-400">
            <Cpu className="h-3.5 w-3.5 text-cyan-400" />
            <span>Fleet Avg CPU</span>
          </div>
          <div className="mt-1 text-lg font-semibold text-white font-mono">{avgCPU.toFixed(1)}%</div>
        </div>
        <div className="rounded-xl border border-slate-800 bg-[#0d1322] p-4">
          <div className="flex items-center gap-1.5 text-xs text-slate-400">
            <HardDrive className="h-3.5 w-3.5 text-cyan-400" />
            <span>Fleet Avg Memory</span>
          </div>
          <div className="mt-1 text-lg font-semibold text-white font-mono">{avgMem.toFixed(1)}%</div>
        </div>
        <div className="rounded-xl border border-slate-800 bg-[#0d1322] p-4">
          <div className="flex items-center gap-1.5 text-xs text-slate-400">
            <Activity className="h-3.5 w-3.5 text-cyan-400" />
            <span>Live Events Received</span>
          </div>
          <div className="mt-1 text-lg font-semibold text-white font-mono">{events.length}</div>
        </div>
      </div>

      <div className="grid grid-cols-1 lg:grid-cols-2 gap-6">
        <div className="rounded-xl border border-slate-800 bg-[#0d1322] p-5 space-y-3">
          <div className="flex items-center gap-2 text-sm font-semibold text-white">
            <Server className="h-4 w-4 text-cyan-400" />
            <span>Live Host Utilization</span>
          </div>
          {hosts.length === 0 ? (
            <div className="text-xs text-slate-400 py-6 text-center">No hosts registered in this workspace.</div>
          ) : (
            <div className="space-y-3">
              {hosts.map((h) => (
                <div key={h.id} className="rounded-lg border border-slate-800 bg-slate-900/50 p-3 space-y-2">
                  <div className="flex items-center justify-between text-xs">
                    <span className="font-medium text-white">{h.hostname}</span>
                    <span className="text-slate-400">{h.status}</span>
                  </div>
                  <div className="space-y-1">
                    <div className="flex justify-between text-[11px] text-slate-400">
                      <span>CPU</span>
                      <span className="font-mono text-cyan-300">{h.cpu_usage_pct.toFixed(1)}%</span>
                    </div>
                    <div className="h-1.5 rounded-full bg-slate-800 overflow-hidden">
                      <div
                        className="h-full bg-cyan-500 transition-all"
                        style={{ width: `${Math.min(100, h.cpu_usage_pct)}%` }}
                      />
                    </div>
                    <div className="flex justify-between text-[11px] text-slate-400 pt-1">
                      <span>Memory</span>
                      <span className="font-mono text-purple-300">{h.memory_used_pct.toFixed(1)}%</span>
                    </div>
                    <div className="h-1.5 rounded-full bg-slate-800 overflow-hidden">
                      <div
                        className="h-full bg-purple-500 transition-all"
                        style={{ width: `${Math.min(100, h.memory_used_pct)}%` }}
                      />
                    </div>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>

        <div className="rounded-xl border border-slate-800 bg-[#0d1322] p-5 space-y-3">
          <div className="flex items-center gap-2 text-sm font-semibold text-white">
            <Radio className="h-4 w-4 text-cyan-400" />
            <span>Real-Time Telemetry Stream</span>
          </div>
          {events.length === 0 ? (
            <div className="text-xs text-slate-400 py-6 text-center">
              Waiting for incoming WebSocket telemetry events...
            </div>
          ) : (
            <div className="divide-y divide-slate-800/80 max-h-80 overflow-y-auto">
              {events.map((ev, i) => (
                <div key={i} className="py-2 flex items-center justify-between text-xs">
                  <div>
                    <span className="font-medium text-cyan-300">{ev.hostname || ev.host_id?.slice(0, 8)}</span>
                    <span className="ml-2 text-slate-400">{ev.type}</span>
                  </div>
                  <div className="font-mono text-[11px] text-slate-300">
                    {ev.payload?.cpu_usage_pct !== undefined
                      ? `CPU ${ev.payload.cpu_usage_pct.toFixed(1)}% • MEM ${ev.payload.memory_used_pct?.toFixed(1) ?? '0'}%`
                      : ev.timestamp?.slice(11, 19)}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
