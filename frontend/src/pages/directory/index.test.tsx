import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { Department } from '@/services/axivow/departments';
import type { EndpointRow } from '@/services/axivow/inventory';

const api = vi.hoisted(() => ({
  listDepartments: vi.fn(),
  createDepartment: vi.fn(),
  updateDepartment: vi.fn(),
  deleteDepartment: vi.fn(),
  listEndpointsPage: vi.fn(),
}));

vi.mock('@/services/axivow/departments', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/departments')>();
  return {
    ...actual,
    listDepartments: api.listDepartments,
    createDepartment: api.createDepartment,
    updateDepartment: api.updateDepartment,
    deleteDepartment: api.deleteDepartment,
  };
});

vi.mock('@/services/axivow/inventory', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/inventory')>();
  return {
    ...actual,
    listEndpointsPage: api.listEndpointsPage,
  };
});

import DirectoryPage from './index';

function dept(overrides: Partial<Department>): Department {
  return {
    id: 'd-1',
    parent_id: null,
    name: '研发部',
    labels: {},
    path: [{ id: 'd-1', name: '研发部' }],
    direct_endpoint_count: 0,
    total_endpoint_count: 0,
    created_at: '2026-12-04T00:00:00Z',
    updated_at: '2026-12-04T00:00:00Z',
    ...overrides,
  };
}

function endpoint(overrides: Partial<EndpointRow> = {}): EndpointRow {
  return {
    id: 'ep-1',
    hostname: 'mac-01',
    os: 'darwin',
    architecture: 'arm64',
    status: 'online',
    agent_version: '1.0.0',
    department: null,
    owner: { name: '张三', account: 'zhangsan' },
    ...overrides,
  } as EndpointRow;
}

function renderPage() {
  return render(
    <AntApp>
      <DirectoryPage />
    </AntApp>,
  );
}

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.listEndpointsPage.mockResolvedValue({
    items: [],
    next_cursor: null,
    total: 0,
  });
  api.createDepartment.mockResolvedValue(dept({}));
  api.updateDepartment.mockResolvedValue(dept({}));
  api.deleteDepartment.mockResolvedValue(undefined);
});

describe('DirectoryPage', () => {
  it('shows the department empty state instead of an empty table', async () => {
    api.listDepartments.mockResolvedValue({
      items: [],
      unassigned_endpoint_count: 0,
    });

    await renderPage();

    await expect.element(page.getByText('还没有部门').first()).toBeVisible();
    expect(document.querySelector('table')).toBeNull();
  });

  it('renders an error with retry when the department tree fails to load', async () => {
    api.listDepartments.mockRejectedValue(new Error('backend unavailable'));

    await renderPage();

    await expect.element(page.getByText('部门树加载失败')).toBeVisible();
    await expect
      .element(page.getByText(/backend unavailable/).first())
      .toBeVisible();
    const retry = page.getByRole('button', { name: /重\s*试/ });
    await expect.element(retry.first()).toBeVisible();
    expect(document.body.textContent).not.toContain('还没有部门');
  });

  it('loads descendants by default and switches to this department only', async () => {
    api.listDepartments.mockResolvedValue({
      items: [
        dept({
          id: 'd-root',
          name: '研发部',
          direct_endpoint_count: 0,
          total_endpoint_count: 3,
        }),
      ],
      unassigned_endpoint_count: 0,
    });

    await renderPage();

    await expect.element(page.getByText('含下级 3 台')).toBeVisible();
    await expect.element(page.getByText('仅本部门 0')).toBeVisible();
    await expect
      .poll(() => api.listEndpointsPage.mock.calls.at(-1)?.[0])
      .toMatchObject({
        department_id: 'd-root',
        include_descendants: true,
      });

    await page.getByText('仅本部门 0').click();

    await expect
      .poll(() => api.listEndpointsPage.mock.calls.at(-1)?.[0])
      .toMatchObject({
        department_id: 'd-root',
        include_descendants: false,
      });
  });

  it('shows each endpoint department and locates it in the tree', async () => {
    api.listDepartments.mockResolvedValue({
      items: [
        dept({ id: 'd-root', name: '研发部', total_endpoint_count: 1 }),
        dept({
          id: 'd-child',
          parent_id: 'd-root',
          name: '平台组',
          path: [
            { id: 'd-root', name: '研发部' },
            { id: 'd-child', name: '平台组' },
          ],
          direct_endpoint_count: 1,
          total_endpoint_count: 1,
        }),
      ],
      unassigned_endpoint_count: 0,
    });
    api.listEndpointsPage.mockResolvedValue({
      items: [
        endpoint({
          department: {
            id: 'd-child',
            name: '平台组',
            path: [
              { id: 'd-root', name: '研发部' },
              { id: 'd-child', name: '平台组' },
            ],
          },
        }),
      ],
      next_cursor: null,
      total: 1,
    });

    await renderPage();

    const link = page.getByRole('button', { name: '研发部 / 平台组' });
    await expect.element(link).toBeVisible();
    await link.click();

    await expect
      .element(page.getByRole('heading', { name: '平台组' }))
      .toBeVisible();
  });

  it('shows the selected count and a batch adjust entry after picking rows', async () => {
    api.listDepartments.mockResolvedValue({
      items: [dept({ id: 'd-root', name: '研发部', total_endpoint_count: 1 })],
      unassigned_endpoint_count: 0,
    });
    api.listEndpointsPage.mockResolvedValue({
      items: [endpoint()],
      next_cursor: null,
      total: 1,
    });

    await renderPage();

    await expect.element(page.getByText('mac-01')).toBeVisible();
    await page.getByRole('checkbox').nth(1).click();

    await expect.element(page.getByText('已选 1 台')).toBeVisible();
    await expect
      .element(page.getByRole('button', { name: '调整归属' }).first())
      .toBeVisible();
  });

  it('shows the current and target department in the adjust modal', async () => {
    api.listDepartments.mockResolvedValue({
      items: [dept({ id: 'd-root', name: '研发部', total_endpoint_count: 1 })],
      unassigned_endpoint_count: 0,
    });
    api.listEndpointsPage.mockResolvedValue({
      items: [
        endpoint({
          department: {
            id: 'd-root',
            name: '研发部',
            path: [{ id: 'd-root', name: '研发部' }],
          },
        }),
      ],
      next_cursor: null,
      total: 1,
    });

    await renderPage();

    await page.getByRole('button', { name: '调整归属' }).click();

    await expect.element(page.getByText('当前归属')).toBeVisible();
    await expect.element(page.getByText('目标部门').first()).toBeVisible();
    await expect
      .element(page.getByRole('dialog').getByText('研发部'))
      .toBeVisible();
  });

  it('disables the delete confirmation when the department has children', async () => {
    api.listDepartments.mockResolvedValue({
      items: [
        dept({ id: 'd-root', name: '研发部' }),
        dept({
          id: 'd-child',
          parent_id: 'd-root',
          name: '平台组',
          path: [
            { id: 'd-root', name: '研发部' },
            { id: 'd-child', name: '平台组' },
          ],
        }),
      ],
      unassigned_endpoint_count: 0,
    });

    await renderPage();

    await page.getByRole('button', { name: '更多操作' }).click();
    await page.getByRole('menuitem', { name: '删除' }).click();

    await expect.element(page.getByText(/该部门还有 1 个子部门/)).toBeVisible();
    await expect
      .element(page.getByRole('button', { name: '无法删除' }))
      .toBeDisabled();
  });

  it('adds a created department to the tree', async () => {
    api.listDepartments
      .mockResolvedValueOnce({ items: [], unassigned_endpoint_count: 0 })
      .mockResolvedValue({
        items: [dept({ id: 'd-new', name: '新部门' })],
        unassigned_endpoint_count: 0,
      });
    api.createDepartment.mockResolvedValue(
      dept({ id: 'd-new', name: '新部门' }),
    );

    await renderPage();
    await expect.element(page.getByText('还没有部门').first()).toBeVisible();

    await page.getByRole('button', { name: /新建一级部门/ }).click();
    await page.getByRole('textbox', { name: '部门名称' }).fill('新部门');
    await page.getByRole('button', { name: '创建部门' }).click();

    await expect.element(page.getByText('新部门').first()).toBeVisible();
    expect(api.createDepartment).toHaveBeenCalledWith({
      name: '新部门',
      parent_id: null,
    });
  });
});
