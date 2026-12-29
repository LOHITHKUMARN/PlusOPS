export interface User {
  id: string;
  email: string;
  full_name: string;
  is_super_admin: boolean;
  created_at: string;
}

export interface Organization {
  id: string;
  name: string;
  slug: string;
  role: string;
  created_at: string;
}

export interface Workspace {
  id: string;
  organization_id: string;
  name: string;
  slug: string;
  environment: string;
  created_at: string;
}

export interface Member {
  user_id: string;
  email: string;
  full_name: string;
  role: string;
  joined_at: string;
}

export interface AuthResponse {
  access_token: string;
  expires_at: string;
  csrf_token: string;
  user: User;
}

export interface AgentToken {
  id: string;
  name: string;
  token_prefix: string;
  last_used_at: string | null;
  revoked_at: string | null;
  created_at: string;
}

export interface HostSummary {
  id: string;
  hostname: string;
  os: string;
  platform: string;
  arch: string;
  ip_address: string;
  cpu_cores: number;
  physical_cores: number;
  total_memory_bytes: number;
  swap_total_bytes: number;
  status: 'online' | 'stale' | 'offline';
  last_seen_at: string;
  agent_version: string;
  buffer_depth: number;
  dropped_samples: number;
  cpu_usage_pct: number;
  memory_used_pct: number;
  swap_used_pct: number;
  disk_used_pct: number;
  net_rx_bytes_sec: number;
  net_tx_bytes_sec: number;
  uptime_seconds: number;
  process_count: number;
}

export interface HostMetricSample {
  collected_at: string;
  cpu_usage_pct: number;
  memory_used_pct: number;
  memory_used_bytes: number;
  swap_used_pct?: number;
  swap_used_bytes?: number;
  disk_used_pct: number;
  disk_read_bytes_sec: number;
  disk_write_bytes_sec: number;
  net_rx_bytes_sec: number;
  net_tx_bytes_sec: number;
  uptime_seconds: number;
  process_count: number;
}

// In-memory access token only (never persisted to localStorage or sessionStorage).
let inMemoryAccessToken: string | null = null;
let inMemoryCSRFToken: string | null = null;

export function getAccessToken(): string | null {
  return inMemoryAccessToken;
}

export function setAuthSession(accessToken: string, csrfToken?: string) {
  inMemoryAccessToken = accessToken;
  if (csrfToken) {
    inMemoryCSRFToken = csrfToken;
  }
}

export function clearAuthSession() {
  inMemoryAccessToken = null;
  inMemoryCSRFToken = null;
}

function readCSRFCookie(): string | null {
  if (inMemoryCSRFToken) {
    return inMemoryCSRFToken;
  }
  if (typeof document === 'undefined') {
    return null;
  }
  const match = document.cookie
    .split('; ')
    .find((row) => row.startsWith('pulseops_csrf_token='));
  return match ? decodeURIComponent(match.split('=')[1] ?? '') : null;
}

async function request<T>(path: string, options: RequestInit = {}, retryOn401 = true): Promise<T> {
  const headers = new Headers(options.headers);
  if (!headers.has('Content-Type') && options.body) {
    headers.set('Content-Type', 'application/json');
  }
  if (inMemoryAccessToken) {
    headers.set('Authorization', `Bearer ${inMemoryAccessToken}`);
  }

  const res = await fetch(path, {
    ...options,
    headers,
    credentials: 'include',
  });

  if (res.status === 401 && retryOn401 && !path.startsWith('/api/v1/auth/')) {
    const refreshed = await tryRefreshToken();
    if (refreshed) {
      return request<T>(path, options, false);
    }
  }

  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data.error || `Request failed with status ${res.status}`);
  }
  return data as T;
}

let refreshInFlight: Promise<AuthResponse | null> | null = null;

export async function tryRefreshToken(): Promise<AuthResponse | null> {
  if (refreshInFlight) {
    return refreshInFlight;
  }
  const csrf = readCSRFCookie();
  if (!csrf) {
    return null;
  }
  refreshInFlight = (async () => {
    try {
      const res = await fetch('/api/v1/auth/refresh', {
        method: 'POST',
        credentials: 'include',
        headers: {
          'X-CSRF-Token': csrf,
        },
      });
      if (!res.ok) {
        clearAuthSession();
        return null;
      }
      const data = (await res.json()) as AuthResponse;
      setAuthSession(data.access_token, data.csrf_token);
      return data;
    } catch {
      clearAuthSession();
      return null;
    } finally {
      refreshInFlight = null;
    }
  })();
  return refreshInFlight;
}

export const api = {
  health: () => request<{ status: string; service: string; version: string }>('/health', {}, false),

  register: (payload: {
    email: string;
    full_name: string;
    password: string;
    organization_name?: string;
  }) =>
    request<AuthResponse>(
      '/api/v1/auth/register',
      {
        method: 'POST',
        body: JSON.stringify(payload),
      },
      false,
    ),

  login: (payload: { email: string; password: string }) =>
    request<AuthResponse>(
      '/api/v1/auth/login',
      {
        method: 'POST',
        body: JSON.stringify(payload),
      },
      false,
    ),

  logout: () => {
    const csrf = readCSRFCookie();
    return request<{ message: string }>(
      '/api/v1/auth/logout',
      {
        method: 'POST',
        headers: csrf ? { 'X-CSRF-Token': csrf } : {},
      },
      false,
    );
  },

  me: () =>
    request<{
      user: User;
      memberships: Array<{
        organization_id: string;
        organization_name: string;
        organization_slug: string;
        role: string;
      }>;
    }>('/api/v1/auth/me'),

  listOrganizations: () => request<{ organizations: Organization[] }>('/api/v1/organizations'),

  createOrganization: (name: string) =>
    request<{ organization: Organization }>('/api/v1/organizations', {
      method: 'POST',
      body: JSON.stringify({ name }),
    }),

  listWorkspaces: (orgId: string) =>
    request<{ workspaces: Workspace[] }>(`/api/v1/organizations/${orgId}/workspaces`),

  createWorkspace: (orgId: string, name: string, environment: string) =>
    request<{ workspace: Workspace }>(`/api/v1/organizations/${orgId}/workspaces`, {
      method: 'POST',
      body: JSON.stringify({ name, environment }),
    }),

  listMembers: (orgId: string) =>
    request<{ members: Member[] }>(`/api/v1/organizations/${orgId}/members`),

  addMember: (orgId: string, email: string, role: string) =>
    request<{ message: string }>(`/api/v1/organizations/${orgId}/members`, {
      method: 'POST',
      body: JSON.stringify({ email, role }),
    }),

  listAgentTokens: (orgId: string, wsId: string) =>
    request<{ agent_tokens: AgentToken[] }>(`/api/v1/organizations/${orgId}/workspaces/${wsId}/agent-tokens`),

  createAgentToken: (orgId: string, wsId: string, name: string) =>
    request<{ agent_token: AgentToken; raw_token: string }>(
      `/api/v1/organizations/${orgId}/workspaces/${wsId}/agent-tokens`,
      {
        method: 'POST',
        body: JSON.stringify({ name }),
      },
    ),

  revokeAgentToken: (orgId: string, wsId: string, tokenId: string) =>
    request<{ message: string }>(
      `/api/v1/organizations/${orgId}/workspaces/${wsId}/agent-tokens/${tokenId}`,
      { method: 'DELETE' },
    ),

  listHosts: (orgId: string, wsId: string) =>
    request<{ hosts: HostSummary[] }>(`/api/v1/organizations/${orgId}/workspaces/${wsId}/hosts`),

  getHostMetrics: (orgId: string, wsId: string, hostId: string, fromISO?: string, toISO?: string, limit = 120) => {
    const params = new URLSearchParams({ limit: String(limit) });
    if (fromISO) params.set('from', fromISO);
    if (toISO) params.set('to', toISO);
    return request<{ samples: HostMetricSample[] }>(
      `/api/v1/organizations/${orgId}/workspaces/${wsId}/hosts/${hostId}/metrics?${params.toString()}`,
    );
  },

  revokeHostCredential: (orgId: string, wsId: string, hostId: string) =>
    request<{ message: string }>(
      `/api/v1/organizations/${orgId}/workspaces/${wsId}/hosts/${hostId}/revoke-credential`,
      { method: 'POST' },
    ),
};
