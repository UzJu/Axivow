import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { EndpointRow } from '@/services/axivow/inventory';
import EndpointOwnershipCard from './ownership-card';

const api = vi.hoisted(() => ({
  listDepartments: vi.fn(),
  bulkAssignDepartments: vi.fn(),
  bulkAssignOwners: vi.fn(),
}));

vi.mock('@/services/axivow/departments', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/departments')>();
  return {
    ...actual,
    listDepartments: api.listDepartments,
    bulkAssignDepartments: api.bulkAssignDepartments,
    bulkAssignOwners: api.bulkAssignOwners,
  };
});

function endpoint(overrides: Partial<EndpointRow> = {}): EndpointRow {
  return {
    id: 'ep-1',
    hostname: 'mac-studio-1',
    os: 'darwin',
    architecture: 'arm64',
    group_id: 'd-2',
    status: 'online',
    installation_id: 'inst-1',
    agent_version: '0.5.0',
    policy_version: 'p1',
    last_heartbeat_at: '2026-12-04T02:00:00Z',
    last_seen_at: '2026-12-04T02:00:00Z',
    spool_depth: 0,
    capabilities: [],
    created_at: '2026-11-01T00:00:00Z',
    target_agent_version: null,
    department: {
      id: 'd-2',
      name: '平台组',
      path: [
        { id: 'd-1', name: '研发部' },
        { id: 'd-2', name: '平台组' },
      ],
    },
    owner: { name: '李晨', account: 'lichen' },
    ...overrides,
  };
}

function renderCard(value: EndpointRow, onChanged = vi.fn()) {
  return render(
    <AntApp>
      <EndpointOwnershipCard
        endpoint={value}
        departments={[]}
        onChanged={onChanged}
      />
    </AntApp>,
  );
}

beforeEach(async () => {
  await page.viewport(1000, 900);
  vi.clearAllMocks();
  api.listDepartments.mockResolvedValue({
    items: [],
    unassigned_endpoint_count: 0,
  });
  api.bulkAssignOwners.mockResolvedValue({ updated: 1, failed: [] });
  api.bulkAssignDepartments.mockResolvedValue({ updated: 1, failed: [] });
});

describe('EndpointOwnershipCard', () => {
  it('shows 未登记 for an endpoint without an owner', async () => {
    await renderCard(endpoint({ owner: null }));
    await expect.element(page.getByText('未登记')).toBeVisible();
  });

  it('renders the full department path', async () => {
    await renderCard(endpoint());
    await expect
      .element(page.getByText('研发部 / 平台组'))
      .toBeVisible();
  });

  it('opens the registration modal for an endpoint without an owner', async () => {
    await renderCard(endpoint({ owner: null }));

    await page.getByRole('button', { name: '登记用户名' }).click();
    await page
      .getByRole('textbox', { name: '用户名（员工姓名）' })
      .fill('王雪');
    await page.getByRole('button', { name: '保存用户名' }).click();

    expect(api.bulkAssignOwners).toHaveBeenCalledWith(['ep-1'], {
      name: '王雪',
      account: '',
    });
  });

  it('opens the owner modal and saves the employee name', async () => {
    const onChanged = vi.fn();
    await renderCard(endpoint(), onChanged);

    await page.getByRole('button', { name: '更改用户名' }).click();
    const nameInput = page.getByRole('textbox', {
      name: '用户名（员工姓名）',
    });
    await expect.element(nameInput).toHaveValue('李晨');
    await page.getByRole('button', { name: '保存用户名' }).click();

    expect(api.bulkAssignOwners).toHaveBeenCalledWith(['ep-1'], {
      name: '李晨',
      account: 'lichen',
    });
    expect(onChanged).toHaveBeenCalled();
  });
});
