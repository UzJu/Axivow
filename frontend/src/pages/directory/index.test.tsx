import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { Department } from '@/services/axivow/departments';

const api = vi.hoisted(() => ({
  listDepartments: vi.fn(),
  createDepartment: vi.fn(),
  updateDepartment: vi.fn(),
  deleteDepartment: vi.fn(),
  listEndpointsPage: vi.fn(),
  updateEndpointOwnership: vi.fn(),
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
    updateEndpointOwnership: api.updateEndpointOwnership,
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

    const deleteButton = page.getByRole('button', { name: /删\s*除/ });
    await expect.element(deleteButton.first()).toBeVisible();
    await deleteButton.first().click();

    await expect
      .element(page.getByText(/该部门还有 1 个子部门/))
      .toBeVisible();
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

    await expect
      .element(page.getByText('新部门').first())
      .toBeVisible();
    expect(api.createDepartment).toHaveBeenCalledWith({
      name: '新部门',
      parent_id: null,
    });
  });
});
