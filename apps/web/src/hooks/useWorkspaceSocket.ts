import { useEffect, useRef, useState } from 'react';
import { getAccessToken, HostMetricSample } from '../lib/api';

export interface WorkspaceEvent {
  type: 'auth_ok' | 'metric_sample' | 'host_heartbeat' | 'error';
  workspace_id?: string;
  host_id?: string;
  hostname?: string;
  timestamp?: string;
  payload?: HostMetricSample & { status?: string; buffer_depth?: number };
}

export function useWorkspaceSocket(
  orgId: string,
  workspaceId: string,
  onEvent: (ev: WorkspaceEvent) => void,
) {
  const [status, setStatus] = useState<'connecting' | 'live' | 'disconnected'>('disconnected');
  const onEventRef = useRef(onEvent);
  onEventRef.current = onEvent;

  useEffect(() => {
    if (!orgId || !workspaceId) return;
    const token = getAccessToken();
    if (!token) return;

    let closed = false;
    let reconnectTimer: ReturnType<typeof setTimeout> | null = null;
    let ws: WebSocket | null = null;

    const connect = () => {
      if (closed) return;
      setStatus('connecting');
      const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
      const url = `${proto}//${window.location.host}/api/v1/ws/organizations/${orgId}/workspaces/${workspaceId}`;
      ws = new WebSocket(url);

      ws.onopen = () => {
        const latestTok = getAccessToken();
        if (latestTok && ws?.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({ type: 'auth', token: latestTok }));
        }
      };

      ws.onmessage = (msg) => {
        try {
          const ev = JSON.parse(msg.data) as WorkspaceEvent;
          if (ev.type === 'auth_ok') {
            setStatus('live');
            return;
          }
          onEventRef.current(ev);
        } catch {
          // Ignore malformed frames
        }
      };

      ws.onclose = () => {
        if (closed) return;
        setStatus('disconnected');
        reconnectTimer = setTimeout(connect, 4000);
      };

      ws.onerror = () => {
        ws?.close();
      };
    };

    connect();

    return () => {
      closed = true;
      if (reconnectTimer) clearTimeout(reconnectTimer);
      ws?.close();
      setStatus('disconnected');
    };
  }, [orgId, workspaceId]);

  return status;
}
