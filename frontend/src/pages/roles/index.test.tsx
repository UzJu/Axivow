import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { Role } from '@/services/ant-design-pro/api';

const api = vi.hoisted(() => ({
  listRoles: vi.fn(),
  createRole: vi.fn(),
  updateRole: vi.fn(),
  deleteRole: vi.fn(),
}));

vi.mock('@umijs/max', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useAccess: () => ({ canManageRoles: true }),
  useModel: () => ({
    initialState: {
      currentUser: {
        permissions: ['users:read', 'users:write', 'roles:write', 'audit:read'],
      },
    },
  }),
}));

vi.mock('@/services/ant-design-pro/api', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/ant-design-pro/api')>();
  return {
    ...actual,
    listRoles: api.listRoles,
    createRole: api.createRole,
    updateRole: api.updateRole,
    deleteRole: api.deleteRole,
  };
});

import RolesPage from './index';

const builtin: Role = {
  id: 'r-viewer',
  name: 'viewer',
  display_name: '只读查看者',
  is_builtin: true,
  user_count: 3,
  permissions: ['endpoints:read'],
};

const custom: Role = {
  id: 'r-audit',
  name: 'audit_reader',
  display_name: '审计只读',
  is_builtin: false,
  user_count: 0,
  permissions: ['audit:read'],
};

function renderPage() {
  return render(
    <AntApp>
      <RolesPage />
    </AntApp>,
  );
}

beforeEach(() => {
  vi.clearAllMocks();
  api.listRoles.mockResolvedValue({
    items: [builtin, custom],
    total: 2,
    page: 1,
    page_size: 20,
    available_permissions: ['audit:read', 'endpoints:read'],
  });
  api.createRole.mockResolvedValue({ ...custom, id: 'r-new' });
  api.updateRole.mockResolvedValue(custom);
  api.deleteRole.mockResolvedValue(undefined);
});

describe('RolesPage', () => {
  it('lists built-in and custom roles with member counts', async () => {
    renderPage();
    await expect.element(page.getByText('角色配置')).toBeVisible();
    await expect.element(page.getByText('只读查看者').first()).toBeVisible();
    await expect.element(page.getByText('审计只读').first()).toBeVisible();
    await expect.element(page.getByText('角色总数')).toBeVisible();
    expect(api.listRoles).toHaveBeenCalledWith({ page: 1, page_size: 20 });
    // 内置角色不可编辑，自定义角色提供编辑与删除。
    await expect
      .element(page.getByRole('button', { name: /编辑/ }))
      .toBeVisible();
  });

  it('pages the role list with the server total', async () => {
    api.listRoles.mockResolvedValue({
      items: [builtin, custom],
      total: 25,
      page: 1,
      page_size: 20,
      available_permissions: ['audit:read', 'endpoints:read'],
    });
    renderPage();
    await expect.element(page.getByText('共 25 条')).toBeVisible();
    const nextButton = await vi.waitFor(() => {
      const el = document.querySelector<HTMLElement>(
        'li.ant-pagination-item[title="2"]',
      );
      if (!el) throw new Error('page 2 button missing');
      return el.querySelector<HTMLElement>('a, button') ?? el;
    });
    nextButton.click();
    await vi.waitFor(() =>
      expect(api.listRoles).toHaveBeenLastCalledWith({
        page: 2,
        page_size: 20,
      }),
    );
  });

  it('creates a custom role with selected permissions', async () => {
    renderPage();
    await page.getByRole('button', { name: /新建角色/ }).click();
    await page.getByPlaceholder('audit_reader').fill('audit_reader');
    await page.getByPlaceholder('审计只读').fill('审计只读');
    await page.getByRole('checkbox', { name: '查看审计日志' }).click();
    await page.getByRole('button', { name: /保\s*存/ }).click();

    await vi.waitFor(() =>
      expect(api.createRole).toHaveBeenCalledWith({
        name: 'audit_reader',
        display_name: '审计只读',
        permissions: ['audit:read'],
      }),
    );
  });

  it('edits and deletes a custom role', async () => {
    renderPage();
    await page.getByRole('button', { name: /编辑/ }).click();
    const nameInput = page.getByPlaceholder('审计只读');
    await expect.element(nameInput).toHaveValue('审计只读');
    await nameInput.fill('审计员');
    await page.getByRole('button', { name: /保\s*存/ }).click();
    await vi.waitFor(() =>
      expect(api.updateRole).toHaveBeenCalledWith('r-audit', {
        display_name: '审计员',
        permissions: ['audit:read'],
      }),
    );

    await page.getByRole('button', { name: /删\s*除/ }).click();
    const confirm = await vi.waitFor(() => {
      const el = document.querySelector<HTMLElement>(
        '.ant-popconfirm .ant-btn-primary',
      );
      if (!el) throw new Error('confirm button missing');
      return el;
    });
    confirm.click();
    await vi.waitFor(() =>
      expect(api.deleteRole).toHaveBeenCalledWith('r-audit'),
    );
  });
});
