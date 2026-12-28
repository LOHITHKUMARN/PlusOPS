import React from 'react';
import {
  Activity,
  AlertTriangle,
  Bell,
  Box,
  Cpu,
  Database,
  FileBarChart,
  FileText,
  Gauge,
  GitBranch,
  Globe,
  LayoutDashboard,
  Network,
  Radio,
  Server,
  Settings,
  ShieldCheck,
  Sparkles,
  Users,
  Workflow,
} from 'lucide-react';

export interface NavSection {
  title: string;
  items: Array<{
    id: string;
    label: string;
    icon: React.ComponentType<{ className?: string }>;
    phase?: string;
  }>;
}

export const NAV_SECTIONS: NavSection[] = [
  {
    title: 'OVERVIEW',
    items: [
      { id: 'overview', label: 'Overview', icon: LayoutDashboard },
      { id: 'live', label: 'Live Monitoring', icon: Radio, phase: 'Phase 3' },
    ],
  },
  {
    title: 'INFRASTRUCTURE',
    items: [
      { id: 'hosts', label: 'Hosts', icon: Server, phase: 'Phase 2' },
      { id: 'containers', label: 'Containers', icon: Box, phase: 'Phase 9' },
      { id: 'databases', label: 'Databases', icon: Database, phase: 'Phase 9' },
      { id: 'uptime', label: 'Uptime', icon: Globe, phase: 'Phase 4' },
    ],
  },
  {
    title: 'OBSERVABILITY',
    items: [
      { id: 'apm', label: 'APM', icon: Cpu, phase: 'Phase 6' },
      { id: 'logs', label: 'Logs Explorer', icon: FileText, phase: 'Phase 5' },
      { id: 'traces', label: 'Distributed Traces', icon: GitBranch, phase: 'Phase 6' },
      { id: 'service-map', label: 'Service Map', icon: Network, phase: 'Phase 6' },
    ],
  },
  {
    title: 'INTELLIGENCE',
    items: [
      { id: 'anomalies', label: 'Anomaly Detection', icon: Sparkles, phase: 'Phase 10' },
      { id: 'alerts', label: 'Alerts', icon: Bell, phase: 'Phase 7' },
      { id: 'incidents', label: 'Incidents', icon: AlertTriangle, phase: 'Phase 8' },
      { id: 'slo', label: 'SLO & SLA', icon: Gauge, phase: 'Phase 10' },
    ],
  },
  {
    title: 'WORKSPACE',
    items: [
      { id: 'dashboards', label: 'Dashboards', icon: LayoutDashboard, phase: 'Phase 11' },
      { id: 'reports', label: 'Reports', icon: FileBarChart, phase: 'Phase 11' },
      { id: 'automations', label: 'Automations', icon: Workflow, phase: 'Phase 11' },
      { id: 'integrations', label: 'Integrations', icon: ShieldCheck, phase: 'Phase 11' },
      { id: 'team', label: 'Team Management', icon: Users },
      { id: 'settings', label: 'Settings', icon: Settings },
    ],
  },
];

interface SidebarProps {
  activePage: string;
  onSelect: (id: string) => void;
}

export function Sidebar({ activePage, onSelect }: SidebarProps) {
  return (
    <aside className="w-64 shrink-0 border-r border-slate-800/80 bg-[#080d1a] flex flex-col">
      <div className="h-14 px-4 flex items-center gap-2.5 border-b border-slate-800/80">
        <div className="h-8 w-8 rounded-lg bg-cyan-500/15 border border-cyan-500/30 flex items-center justify-center">
          <Activity className="h-4 w-4 text-cyan-400" />
        </div>
        <div>
          <div className="text-sm font-semibold tracking-tight text-white">PulseOps</div>
          <div className="text-[10px] text-slate-400 tracking-wide">Observe. Detect. Respond.</div>
        </div>
      </div>

      <nav className="flex-1 overflow-y-auto px-3 py-4 space-y-5">
        {NAV_SECTIONS.map((section) => (
          <div key={section.title}>
            <div className="px-2 mb-1.5 text-[10px] font-semibold tracking-wider text-slate-500 uppercase">
              {section.title}
            </div>
            <div className="space-y-0.5">
              {section.items.map((item) => {
                const Icon = item.icon;
                const isActive = activePage === item.id;
                return (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => onSelect(item.id)}
                    className={`w-full flex items-center justify-between px-2.5 py-1.5 rounded-md text-xs font-medium transition-colors ${
                      isActive
                        ? 'bg-cyan-500/15 text-cyan-300 border border-cyan-500/30'
                        : 'text-slate-400 hover:text-slate-100 hover:bg-slate-800/50 border border-transparent'
                    }`}
                  >
                    <span className="flex items-center gap-2.5">
                      <Icon className="h-3.5 w-3.5 shrink-0" />
                      <span>{item.label}</span>
                    </span>
                    {item.phase && (
                      <span className="text-[9px] px-1.5 py-0.5 rounded bg-slate-800 text-slate-400">
                        {item.phase}
                      </span>
                    )}
                  </button>
                );
              })}
            </div>
          </div>
        ))}
      </nav>
    </aside>
  );
}
