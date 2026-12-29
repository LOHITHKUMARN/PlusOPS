import { test, expect } from '@playwright/test';

test.describe('PulseOps Phase 1.5 E2E', () => {
  test('register, create workspace, assign role, refresh session, and logout', async ({ page, request }) => {
    const uniq = Date.now();
    const adminEmail = `e2e-admin-${uniq}@pulseops.io`;
    const memberEmail = `e2e-member-${uniq}@pulseops.io`;

    // 1. Register Member user via isolated request context so they exist for role assignment
    const regMemberRes = await request.post('/api/v1/auth/register', {
      data: {
        email: memberEmail,
        full_name: 'E2E Engineer',
        password: 'StrongPassword123!',
        organization_name: 'Member Org',
      },
    });
    expect(regMemberRes.status()).toBe(201);

    // 2. Visit UI and register Admin user
    await page.goto('/');
    await expect(page.getByRole('heading', { name: 'PulseOps' })).toBeVisible();
    await page.getByRole('button', { name: 'Create account' }).click();

    await page.getByPlaceholder('Alex Rivera').fill('E2E Admin');
    await page.getByPlaceholder('Acme Infrastructure').fill(`E2E Org ${uniq}`);
    await page.getByPlaceholder('sre@company.com').fill(adminEmail);
    await page.getByPlaceholder('At least 8 characters').fill('StrongPassword123!');
    await page.getByRole('button', { name: 'Create PulseOps Account' }).click();

    // 3. Verify dashboard loads with in-memory access token (localStorage must have no tokens)
    await expect(page.getByText('PulseOps Overview')).toBeVisible();
    const lsKeys = await page.evaluate(() => Object.keys(localStorage));
    expect(lsKeys.some((k) => k.includes('token'))).toBe(false);

    // 4. Reload page -> silent refresh via HttpOnly cookie keeps user logged in!
    await page.reload();
    await expect(page.getByText('PulseOps Overview')).toBeVisible();

    // 5. Create Workspace and switch active workspace in header
    await page.getByPlaceholder('New workspace name').fill('QA Staging');
    await page.getByRole('button', { name: 'Add' }).click();
    await expect(page.getByText('QA Staging', { exact: true })).toBeVisible();
    await page.getByLabel('Active workspace').selectOption({ label: 'QA Staging (staging)' });

    // 6. Assign role to existing user
    await page.getByPlaceholder('Existing user email').fill(memberEmail);
    await page.getByRole('button', { name: 'Assign' }).click();
    await expect(page.getByText(memberEmail)).toBeVisible();

    // 6b. Navigate to Live Monitoring and Hosts, generate an Agent Token, and revoke it
    await page.getByRole('button', { name: /Live Monitoring/i }).click();
    await expect(page.getByRole('heading', { name: 'Live Monitoring' })).toBeVisible();
    await page.getByRole('button', { name: /Hosts/i }).click();
    await expect(page.getByText('Monitored Hosts')).toBeVisible();
    await page.getByPlaceholder('Token name (e.g. windows-laptop)').fill('e2e-win-host');
    await page.getByRole('button', { name: 'Generate Token' }).click();
    await expect(page.getByText(/Agent token created/i)).toBeVisible();
    await page.getByRole('button', { name: 'Revoke' }).first().click();
    await expect(page.getByText('(revoked)')).toBeVisible();

    // 7. Logout -> returns to Sign in screen and clears session
    await page.getByRole('button', { name: 'Logout' }).click();
    await expect(page.getByRole('button', { name: 'Sign in to PulseOps' })).toBeVisible();

    // 8. Invalid login shows error
    await page.getByPlaceholder('sre@company.com').fill(adminEmail);
    await page.getByPlaceholder('At least 8 characters').fill('WrongPass123!');
    await page.getByRole('button', { name: 'Sign in to PulseOps' }).click();
    await expect(page.getByText('invalid email or password')).toBeVisible();

    // 9. Valid login succeeds
    await page.getByPlaceholder('At least 8 characters').fill('StrongPassword123!');
    await page.getByRole('button', { name: 'Sign in to PulseOps' }).click();
    await expect(page.getByText('PulseOps Overview')).toBeVisible();
  });
});
