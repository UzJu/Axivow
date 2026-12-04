import { expect, test } from '@playwright/test';

const endpointStates = {
  uninstalling: '端点已收件，等待核验',
  uninstall_unconfirmed: '卸载待核验',
  uninstall_partial: '卸载清理未完成',
  uninstall_failed: '卸载失败',
  uninstall_lost: '卸载期间失联',
};

for (const canRevoke of [true, false]) {
  test(`uninstall lifecycle with revoke permission ${canRevoke}`, async ({
    page,
  }) => {
    let requests = 0;
    await page.route('**/*', async (route) => {
      const url = new URL(route.request().url());
      if (url.origin !== 'http://127.0.0.1:8000') return route.abort();
      if (!url.pathname.startsWith('/api/')) return route.continue();
      if (url.pathname === '/api/v1/auth/me') {
        return route.fulfill({
          json: {
            user: {
              id: 'fixture-user',
              username: 'fixture',
              role: canRevoke ? 'endpoint_admin' : 'viewer',
            },
            permissions: [
              'endpoints:read',
              ...(canRevoke ? ['endpoints:revoke'] : []),
            ],
            csrf_token: 'fixture-csrf',
          },
        });
      }
      if (url.pathname === '/api/v1/inventory/stats') {
        return route.fulfill({
          json: {
            endpoints: 6,
            status_counts: {},
            agent_products: [],
            components: {},
            component_total: 0,
            model_total: 0,
            model_relay: 0,
            unattributed: 0,
            model_classes: {},
          },
        });
      }
      if (url.pathname === '/api/v1/endpoints') {
        const items = ['online', ...Object.keys(endpointStates)].map(
          (status) => ({
            id: `fixture-${status}`,
            hostname: `fixture-${status}`,
            status,
            os: 'linux',
            architecture: 'amd64',
            agent_version: '1.0.0',
            capabilities: [],
            spool_depth: 0,
          }),
        );
        return route.fulfill({
          json: { items, total: items.length, next_cursor: null },
        });
      }
      if (url.pathname === '/api/v1/endpoints/fixture-online/uninstall-jobs') {
        requests++;
        expect(route.request().method()).toBe('POST');
        expect(route.request().postDataJSON().reason).toBe('isolated test');
        return route.fulfill({
          status: 202,
          json: { status: 'pending_approval' },
        });
      }
      return route.fulfill({ json: { items: [] } });
    });
    await page.goto('/inventory/endpoints/');
    for (const [status, text] of Object.entries(endpointStates)) {
      await expect(
        page.getByRole('row').filter({ hasText: `fixture-${status}` }),
      ).toContainText(text);
    }
    await expect(page.getByText('已卸载', { exact: true })).toHaveCount(0);
    const action = page
      .getByRole('row')
      .filter({ hasText: 'fixture-online' })
      .getByRole('button', { name: '卸载', exact: true });
    if (canRevoke) {
      await action.click();
      await page.getByLabel('原因').fill('isolated test');
      await page.getByRole('button', { name: '提交审批' }).click();
      await expect(page.getByText('卸载请求已提交，等待审批')).toBeVisible();
      expect(requests).toBe(1);
    } else {
      await expect(action).toHaveCount(0);
      expect(requests).toBe(0);
    }
  });
}
