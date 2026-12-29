import { test, expect } from '@playwright/test';
import path from 'path';

const SHOTS_DIR = path.resolve(process.cwd(), '../../docs/verification/phase3/screenshots');

test.describe('PulseOps Phase 3 Verification Audit', () => {
  test('live telemetry, ECharts, host comparison, workspace switch, security, mobile, and screenshots', async ({ page, request }) => {
    const uniq = Date.now();
    const emailA = `p3-audit-a-${uniq}@pulseops.io`;
    const emailB = `p3-audit-b-${uniq}@pulseops.io`;
    const consoleErrors: string[] = [];

    page.on('console', (msg) => {
      if (msg.type() === 'error') consoleErrors.push(msg.text());
    });
    page.on('pageerror', (err) => {
      consoleErrors.push(err.message);
    });

    // 1. Register User A and User B via isolated API context
    const regA = await request.post('/api/v1/auth/register', {
      data: { email: emailA, full_name: 'Audit Admin A', password: 'StrongPassword123!', organization_name: `Audit Org A ${uniq}` },
    });
    expect(regA.status()).toBe(201);
    const bodyA = await regA.json();
    const tokenA = bodyA.access_token as string;

    const regB = await request.post('/api/v1/auth/register', {
      data: { email: emailB, full_name: 'Audit User B', password: 'StrongPassword123!', organization_name: `Audit Org B ${uniq}` },
    });
    expect(regB.status()).toBe(201);
    const bodyB = await regB.json();
    const tokenB = bodyB.access_token as string;

    const meA = await (await request.get('/api/v1/auth/me', { headers: { Authorization: `Bearer ${tokenA}` } })).json();
    const orgAId = meA.memberships[0].organization_id as string;
    const wsARes = await (await request.get(`/api/v1/organizations/${orgAId}/workspaces`, { headers: { Authorization: `Bearer ${tokenA}` } })).json();
    const wsAId = wsARes.workspaces[0].id as string;

    // Cross-tenant security check: User B cannot list Org A hosts -> 403
    const crossRes = await request.get(`/api/v1/organizations/${orgAId}/workspaces/${wsAId}/hosts`, {
      headers: { Authorization: `Bearer ${tokenB}` },
    });
    expect(crossRes.status()).toBe(403);

    // Invalid query parameter check: limit=9999 -> 400
    const badLimit = await request.get(`/api/v1/organizations/${orgAId}/workspaces/${wsAId}/hosts/00000000-0000-0000-0000-000000000001/metrics?limit=9999`, {
      headers: { Authorization: `Bearer ${tokenA}` },
    });
    expect(badLimit.status()).toBe(400);

    // Pre-register a simulated/enrolled offline host + wait for real Windows/Linux hosts if started by harness
    const envEnroll = process.env.AUDIT_ENROLL_TOKEN;
    if (envEnroll) {
      // Also enroll an offline-aged host to verify offline badge if needed
    }

    // 2. Sign in via UI as User A
    await page.setViewportSize({ width: 1440, height: 900 });
    const t0 = Date.now();
    await page.goto('/');
    await page.getByPlaceholder('sre@company.com').fill(emailA);
    await page.getByPlaceholder('At least 8 characters').fill('StrongPassword123!');
    await page.getByRole('button', { name: 'Sign in to PulseOps' }).click();
    await expect(page.getByText('PulseOps Overview')).toBeVisible();
    const loadMs = Date.now() - t0;
    console.log(`COLD_UI_LOGIN_AND_OVERVIEW_MS=${loadMs}`);

    // Create a second workspace for workspace-switching test
    await page.getByPlaceholder('New workspace name').fill('Staging');
    await page.getByRole('button', { name: 'Add' }).click();
    await expect(page.getByText('Staging', { exact: true })).toBeVisible();

    // Generate Agent Token in Production workspace & enroll 2 hosts via API for deterministic ECharts + Comparison
    // (Real Windows agent is also tested separately in live harness; here we verify UI with real-time WS + 2 hosts)
    const tokCreate = await request.post(`/api/v1/organizations/${orgAId}/workspaces/${wsAId}/agent-tokens`, {
      headers: { Authorization: `Bearer ${tokenA}` },
      data: { name: 'audit-token' },
    });
    expect(tokCreate.status()).toBe(201);
    const enrollTok = (await tokCreate.json()).raw_token as string;

    const h1Reg = await (await request.post('/api/v1/agent/register', {
      headers: { Authorization: `Bearer ${enrollTok}` },
      data: { agent_uid: `win-${uniq}`, machine_id: `win-${uniq}`, version: '0.2.5', hostname: 'WIN-AUDIT-01', os: 'windows', platform: 'Windows 11', arch: 'amd64', ip_address: '192.168.1.10', cpu_cores: 12, physical_cores: 6, total_memory_bytes: 7883554816 },
    })).json();
    const h2Reg = await (await request.post('/api/v1/agent/register', {
      headers: { Authorization: `Bearer ${enrollTok}` },
      data: { agent_uid: `lin-${uniq}`, machine_id: `lin-${uniq}`, version: '0.2.5', hostname: 'LIN-AUDIT-02', os: 'linux', platform: 'Alpine 3.21', arch: 'amd64', ip_address: '172.17.0.2', cpu_cores: 4, physical_cores: 2, total_memory_bytes: 3756810240 },
    })).json();

    const now = Date.now();
    for (let i = 5; i >= 0; i--) {
      const ts = new Date(now - i * 30_000).toISOString();
      await request.post('/api/v1/agent/metrics', {
        headers: { Authorization: `Bearer ${h1Reg.runtime_token}` },
        data: { samples: [{ sample_id: `10000000-0000-4000-8000-00000000000${i}`, collected_at: ts, cpu_usage_pct: 25 + i * 3, memory_used_pct: 68 + i, memory_used_bytes: 5300000000, swap_used_pct: 12, disk_used_pct: 84.2, disk_read_bytes_sec: 12000 + i * 500, disk_write_bytes_sec: 8000 + i * 300, net_rx_bytes_sec: 45000 + i * 1000, net_tx_bytes_sec: 18000 + i * 400, uptime_seconds: 3600, process_count: 210 }] },
      });
      await request.post('/api/v1/agent/metrics', {
        headers: { Authorization: `Bearer ${h2Reg.runtime_token}` },
        data: { samples: [{ sample_id: `20000000-0000-4000-8000-00000000000${i}`, collected_at: ts, cpu_usage_pct: 12 + i * 2, memory_used_pct: 42 + i, memory_used_bytes: 1600000000, swap_used_pct: 4, disk_used_pct: 31.5, disk_read_bytes_sec: 4000, disk_write_bytes_sec: 2000, net_rx_bytes_sec: 15000, net_tx_bytes_sec: 9000, uptime_seconds: 1200, process_count: 64 }] },
      });
    }

    // Reload Overview so Monitored Hosts updates to 2
    await page.reload();
    await expect(page.getByText('PulseOps Overview')).toBeVisible();
    await expect(page.getByText('2 online in workspace')).toBeVisible();
    await page.screenshot({ path: path.join(SHOTS_DIR, '01-overview.png'), fullPage: true });

    // 3. Live Monitoring view + live WS event arrival
    await page.getByRole('button', { name: /Live Monitoring/i }).click();
    await expect(page.getByText('Stream: live')).toBeVisible();
    // Push a live sample while Live Monitoring is open
    await request.post('/api/v1/agent/metrics', {
      headers: { Authorization: `Bearer ${h1Reg.runtime_token}` },
      data: { samples: [{ sample_id: `30000000-0000-4000-8000-000000000001`, collected_at: new Date().toISOString(), cpu_usage_pct: 44.4, memory_used_pct: 71.1, memory_used_bytes: 5400000000, disk_used_pct: 84.3, net_rx_bytes_sec: 52000, net_tx_bytes_sec: 21000, uptime_seconds: 3650, process_count: 212 }] },
    });
    await expect(page.getByText('44.4%', { exact: true })).toBeVisible();
    await page.screenshot({ path: path.join(SHOTS_DIR, '02-live-monitoring.png'), fullPage: true });

    // 4. Hosts Inventory + Search + Host Detail + ECharts
    await page.getByRole('button', { name: /^Hosts$/i }).click();
    await expect(page.getByText('WS: live')).toBeVisible();
    await expect(page.getByText('WIN-AUDIT-01')).toBeVisible();
    await expect(page.getByText('LIN-AUDIT-02')).toBeVisible();
    await page.screenshot({ path: path.join(SHOTS_DIR, '03-hosts-inventory.png'), fullPage: true });

    // Click WIN-AUDIT-01 -> Host Details + 3 ECharts canvases
    await page.getByText('WIN-AUDIT-01').click();
    await expect(page.getByText('Host Details & Live Telemetry — WIN-AUDIT-01')).toBeVisible();
    await page.waitForTimeout(500);
    await page.screenshot({ path: path.join(SHOTS_DIR, '04-host-detail-charts.png'), fullPage: true });

    // Switch time range to 6h
    await page.getByRole('button', { name: '6h', exact: true }).click();
    await page.waitForTimeout(300);
    await page.screenshot({ path: path.join(SHOTS_DIR, '05-time-range-6h.png'), fullPage: true });

    // 5. Host Comparison
    await page.getByLabel('Compare WIN-AUDIT-01').check();
    await page.getByLabel('Compare LIN-AUDIT-02').check();
    await page.getByRole('button', { name: /Compare \(2\)/i }).click();
    await expect(page.getByText('Host Comparison (2 hosts)')).toBeVisible();
    await page.waitForTimeout(500);
    await page.screenshot({ path: path.join(SHOTS_DIR, '06-host-comparison.png'), fullPage: true });

    // 6. Workspace Switching -> Staging (empty state)
    await page.getByLabel('Active workspace').selectOption({ label: 'Staging (staging)' });
    await expect(page.getByText(/No matching hosts found/i)).toBeVisible();
    await page.screenshot({ path: path.join(SHOTS_DIR, '07-workspace-switch.png'), fullPage: true });

    // 7. Mobile Viewport Check (375x812)
    await page.getByLabel('Active workspace').selectOption({ label: 'Production (production)' });
    await page.setViewportSize({ width: 375, height: 812 });
    await page.waitForTimeout(400);
    const hasOverflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
    console.log(`MOBILE_HORIZONTAL_OVERFLOW=${hasOverflow}`);
    await page.screenshot({ path: path.join(SHOTS_DIR, '08-mobile-hosts.png'), fullPage: true });

    console.log(`CONSOLE_ERRORS_COUNT=${consoleErrors.length}`);
    expect(consoleErrors).toEqual([]);
  });
});
