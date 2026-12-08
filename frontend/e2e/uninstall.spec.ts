import { expect, test } from '@playwright/test';

const endpointStates = {
  uninstalling: '端点已收件，等待核验',
  uninstall_unconfirmed: '卸载待核验',
  uninstall_partial: '卸载清理未完成',
  uninstall_failed: '卸载失败',
  uninstall_lost: '卸载期间失联',
};

const BASE_URL = process.env.PLAYWRIGHT_BASE_URL || 'http://127.0.0.1:8000';
const BASE_ORIGIN = new URL(BASE_URL).origin;

test.use({ locale: 'zh-CN' });

for (const canRevoke of [true, false]) {
  test(`uninstall lifecycle with revoke permission ${canRevoke}`, async ({
    page,
  }) => {
    let requests = 0;
    await page.route('**/*', async (route) => {
      const url = new URL(route.request().url());
      if (url.origin !== BASE_ORIGIN) return route.abort();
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

test('uninstall report and credential revocation preserve machine state', async ({
  page,
}) => {
  const action = {
    id: 'fixture-uninstall',
    action: 'uninstall',
    state: 'partial',
    target_type: 'endpoint',
    target_id: 'fixture-target',
    created_at: '2026-12-04T00:00:00Z',
  };
  const target = {
    action_id: action.id,
    endpoint_id: action.target_id,
    installation_id: 'fixture-installation',
    os: 'windows',
    delivered_at: action.created_at,
    state_version: 3,
  };
  const report = {
    ...target,
    source: 'operator_os_postcheck',
    observed_at: '2026-12-04T00:01:00Z',
    service: 'running',
    processes: 'query_failed',
    files: 'pending_reboot',
  };
  let reported = false;
  let revoked = false;
  await page.route('**/*', async (route) => {
    const url = new URL(route.request().url());
    if (url.origin !== BASE_ORIGIN) return route.abort();
    if (!url.pathname.startsWith('/api/')) return route.continue();
    if (url.pathname === '/api/v1/auth/me') {
      return route.fulfill({
        json: {
          user: {
            id: 'fixture-user',
            username: 'fixture',
            role: 'endpoint_admin',
          },
          permissions: ['actions:read', 'endpoints:read', 'endpoints:revoke'],
          csrf_token: 'fixture-csrf',
        },
      });
    }
    if (url.pathname === '/api/v1/actions')
      return route.fulfill({ json: { items: [action] } });
    if (url.pathname === '/api/v1/actions/fixture-uninstall') {
      return route.fulfill({
        json: {
          ...action,
          uninstall_target: {
            ...target,
            credential_state: revoked ? 'revoked' : 'active',
            last_heartbeat_at: '2026-12-04T00:02:00Z',
          },
          events: reported
            ? [
                {
                  id: '1',
                  action_id: action.id,
                  seq: 1,
                  state: 'partial',
                  occurred_at: '2026-12-04T00:01:30Z',
                  actor_id: 'fixture-user',
                  outcome: 'uninstall_operator_report',
                  uninstall_evidence: { report },
                },
              ]
            : [],
        },
      });
    }
    if (
      url.pathname.endsWith('/uninstall-jobs/fixture-uninstall/verification')
    ) {
      expect(route.request().method()).toBe('POST');
      expect(route.request().postDataJSON()).toEqual(report);
      reported = true;
      return route.fulfill({ json: action });
    }
    if (url.pathname.endsWith('/uninstall-jobs/fixture-uninstall/revoke')) {
      expect(route.request().method()).toBe('POST');
      expect(route.request().postDataJSON()).toEqual({
        installation_id: target.installation_id,
      });
      revoked = true;
      return route.fulfill({ json: { credential_state: 'revoked' } });
    }
    return route.fulfill({ json: { items: [] } });
  });
  await page.goto('/runtime/actions/');
  await page
    .getByRole('button', { name: '查看响应动作 fixture-uninstall 的详情' })
    .click();
  const panel = page.getByRole('region', { name: '卸载证据与凭据' });
  await expect(panel).toContainText('派发凭据：有效');
  await expect(panel.getByRole('link', { name: '下载采集目标' })).toBeVisible();
  await panel.getByRole('button', { name: '提交人工报告' }).click();
  await page.getByLabel('报告 JSON').fill(JSON.stringify(report));
  await page.getByRole('button', { name: '记录报告' }).click();
  await expect(
    page.getByText('服务：仍在运行 · 进程：查询失败 · 文件：等待重启'),
  ).toBeVisible();
  await expect(page.getByText('该安装在人工观察后仍有心跳')).toBeVisible();
  await expect(panel).toContainText('派发凭据：有效');
  expect(revoked).toBe(false);
  await panel.getByRole('button', { name: '撤销派发凭据' }).click();
  await page.getByRole('button', { name: '确认撤销凭据' }).click();
  await expect(panel).toContainText('派发凭据：已撤销');
  await expect(
    page.getByText('清理未完成或待核验', { exact: true }).first(),
  ).toBeVisible();
  await expect(page.getByText('已卸载', { exact: true })).toHaveCount(0);
});
