import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { EndpointRow } from '@/services/axivow/inventory';

const api = vi.hoisted(() => ({
  listEndpointsPage: vi.fn(),
  getInventoryStats: vi.fn(),
  listEndpointInventorySummaries: vi.fn(),
  listAgentReleases: vi.fn(),
  listDepartments: vi.fn(),
}));

vi.mock('@/services/axivow/inventory', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/inventory')>();
  return {
    ...actual,
    listEndpointsPage: api.listEndpointsPage,
    getInventoryStats: api.getInventoryStats,
    listEndpointInventorySummaries: api.listEndpointInventorySummaries,
  };
});

vi.mock('@/services/axivow/departments', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/departments')>();
  return { ...actual, listDepartments: api.listDepartments };
});

vi.mock('@/services/ant-design-pro/api', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/ant-design-pro/api')>();
  return { ...actual, listAgentReleases: api.listAgentReleases };
});

import EndpointsPage from './index';

function endpoint(overrides: Partial<EndpointRow>) {
  return {
    id: 'ep-1',
    hostname: 'mac-studio-1',
    os: 'darwin',
    architecture: 'arm64',
    group_id: null,
    status: 'online',
    installation_id: 'inst-1',
    agent_version: '0.4.6',
    policy_version: 'p1',
    last_heartbeat_at: '2026-11-22T02:00:00Z',
    last_seen_at: '2026-11-22T02:00:00Z',
    spool_depth: 0,
    capabilities: [],
    created_at: '2026-11-01T00:00:00Z',
    target_agent_version: null,
    ...overrides,
  };
}

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.getInventoryStats.mockResolvedValue({
    endpoints: 3,
    status_counts: {},
    agent_products: [],
    unattributed: 0,
    components: {},
    component_total: 0,
    model_total: 0,
    model_relay: 0,
    model_classes: {},
  });
  api.listEndpointInventorySummaries.mockResolvedValue([]);
  api.listAgentReleases.mockResolvedValue({ items: [] });
  api.listDepartments.mockResolvedValue({
    items: [
      {
        id: 'dept-1',
        parent_id: null,
        name: '研发部',
        labels: {},
        path: [{ id: 'dept-1', name: '研发部' }],
        direct_endpoint_count: 3,
        total_endpoint_count: 3,
        created_at: '2026-12-04T00:00:00Z',
        updated_at: '2026-12-04T00:00:00Z',
      },
    ],
    unassigned_endpoint_count: 0,
  });
  api.listEndpointsPage.mockResolvedValue({
    items: [
      endpoint({
        id: 'ep-1',
        hostname: 'mac-studio-1',
        agent_version: '0.4.6',
        target_agent_version: '0.5.0',
      }),
      endpoint({
        id: 'ep-2',
        hostname: 'win-box',
        os: 'windows',
        architecture: 'amd64',
        agent_version: '0.6.0',
        target_agent_version: '0.6.0',
      }),
      endpoint({
        id: 'ep-3',
        hostname: 'linux-box',
        os: 'linux',
        architecture: 'amd64',
        agent_version: '0.4.6',
        target_agent_version: null,
      }),
    ],
    next_cursor: null,
    total: 3,
  });
});

describe('EndpointsPage target version column', () => {
  it('shows the rollout target version per endpoint and a dash when absent', async () => {
    await render(
      <AntApp>
        <EndpointsPage />
      </AntApp>,
    );

    await expect
      .element(page.getByRole('columnheader', { name: '目标版本' }))
      .toBeVisible();

    await expect
      .element(
        page.getByRole('row', { name: /mac-studio-1/ }).getByText('下发中'),
      )
      .toBeVisible();
    await expect
      .element(page.getByRole('row', { name: /win-box/ }).getByText('已确认'))
      .toBeVisible();
    // 没有进行中计划时显示占位，不推断“已是最新”。
    // 新增用户名/部门列与多选列后，目标版本是第 13 个单元格（含选择列）。
    await expect
      .element(
        page
          .getByRole('row', { name: /linux-box/ })
          .getByRole('cell')
          .nth(12),
      )
      .toHaveTextContent('—');
  });

  it('passes the department filter and descendant flag to the list request', async () => {
    await render(
      <AntApp>
        <EndpointsPage />
      </AntApp>,
    );

    await expect
      .element(page.getByRole('columnheader', { name: '部门' }))
      .toBeVisible();
    await page.getByRole('combobox', { name: '按部门筛选' }).click();
    await page.getByText('研发部', { exact: true }).click();

    await expect
      .poll(() =>
        api.listEndpointsPage.mock.calls.some(([params]) =>
          params?.department_id === 'dept-1' &&
          params?.include_descendants === true,
        ),
      )
      .toBe(true);
  });

  it('localizes upgrade_failed and rollback endpoint states', async () => {
    api.listEndpointsPage.mockResolvedValue({
      items: [
        endpoint({ id: 'ep-f', hostname: 'failed-box', status: 'upgrade_failed' }),
        endpoint({ id: 'ep-r', hostname: 'rollback-box', status: 'rollback' }),
      ],
      next_cursor: null,
      total: 2,
    });
    await render(
      <AntApp>
        <EndpointsPage />
      </AntApp>,
    );

    await expect
      .element(
        page
          .getByRole('row', { name: /failed-box/ })
          .getByText('升级失败'),
      )
      .toBeVisible();
    await expect
      .element(
        page
          .getByRole('row', { name: /rollback-box/ })
          .getByText('回滚中'),
      )
      .toBeVisible();
  });
});

describe('EndpointsPage coverage column', () => {
  function summaryWith(scopes: unknown[]) {
    return [
      { endpoint_id: 'ep-1', assets: [], coverage: [], scopes },
    ];
  }

  it('shows limitations without marking the endpoint partial', async () => {
    api.listEndpointInventorySummaries.mockResolvedValue(
      summaryWith([
        {
          agent_product: 'cline', scope_key: 'cline-desktop', kind: 'install',
          path: '', complete: false, asset_count: 0, reason: 'platform',
          observed_at: '2026-12-06T00:00:00Z', outcome: 'unsupported',
        },
      ]),
    );
    await render(
      <AntApp>
        <EndpointsPage />
      </AntApp>,
    );
    const row = page.getByRole('row', { name: /mac-studio-1/ });
    await expect.element(row.getByText(/覆盖完成/)).toBeVisible();
    await expect
      .element(row.getByText(/项平台限制/))
      .not.toBeInTheDocument();
  });

  it('shows partial when a real gap is reported', async () => {
    api.listEndpointInventorySummaries.mockResolvedValue(
      summaryWith([
        {
          agent_product: 'cline', scope_key: 'cline-documents', kind: 'activity',
          path: '', complete: false, asset_count: 0, reason: 'documents unknown',
          observed_at: '2026-12-06T00:00:00Z', outcome: 'partial',
        },
      ]),
    );
    await render(
      <AntApp>
        <EndpointsPage />
      </AntApp>,
    );
    const row = page.getByRole('row', { name: /mac-studio-1/ });
    await expect.element(row.getByText('部分')).toBeVisible();
  });

  it('keeps old agent data without outcome as partial', async () => {
    // 旧 Agent 不上报 outcome；complete=false 仍按保守语义判为缺口。
    api.listEndpointInventorySummaries.mockResolvedValue(
      summaryWith([
        {
          agent_product: 'cline', scope_key: 'home:/Users/me', kind: 'home',
          path: '/Users/me', complete: false, asset_count: 0,
          reason: 'read failed', observed_at: '2026-12-06T00:00:00Z',
        },
      ]),
    );
    await render(
      <AntApp>
        <EndpointsPage />
      </AntApp>,
    );
    const row = page.getByRole('row', { name: /mac-studio-1/ });
    await expect.element(row.getByText('部分')).toBeVisible();
  });
});
