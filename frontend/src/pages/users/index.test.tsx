import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { ManagedUser } from '@/services/axivow/identity';

const api = vi.hoisted(() => ({
  listUsersPage: vi.fn(),
  updateUser: vi.fn(),
  listRoles: vi.fn(),
}));

vi.mock('@/services/axivow/identity', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/identity')>();
  return {
    ...actual,
    listUsersPage: api.listUsersPage,
    updateUser: api.updateUser,
  };
});

vi.mock('@/services/ant-design-pro/api', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/ant-design-pro/api')>();
  return { ...actual, listRoles: api.listRoles };
});

import UsersPage from './index';

const PAGE_SIZE = 20;

function user(n: number, overrides: Partial<ManagedUser> = {}): ManagedUser {
  return {
    id: `u-${n}`,
    username: `pagetest${String(n).padStart(2, '0')}`,
    display_name: `分页测试${String(n).padStart(2, '0')}`,
    role: 'viewer',
    disabled: false,
    must_change_password: false,
    last_login_at: null,
    created_at: '2026-12-05T10:00:00Z',
    ...overrides,
  };
}

function pageResult(
  items: ManagedUser[],
  total: number,
  pageNo: number,
  summary = { total: 21, enabled: 21, pending_password: 0 },
) {
  return { items, total, page: pageNo, page_size: PAGE_SIZE, summary };
}

const firstTwenty = Array.from({ length: 20 }, (_, i) => user(i + 1));

function renderPage() {
  return render(
    <AntApp>
      <UsersPage />
    </AntApp>,
  );
}

async function goToPage(n: number) {
  const item = await vi.waitFor(() => {
    const el = document.querySelector<HTMLElement>(
      `li.ant-pagination-item[title="${n}"]`,
    );
    if (!el) throw new Error(`page ${n} button missing`);
    return el;
  });
  (item.querySelector<HTMLElement>('a, button') ?? item).click();
}

async function clickSegment(label: string) {
  const item = await vi.waitFor(() => {
    const el = Array.from(
      document.querySelectorAll<HTMLElement>('.ant-segmented-item'),
    ).find((entry) => entry.textContent?.trim() === label);
    if (!el) throw new Error(`segment ${label} missing`);
    return el;
  });
  item.click();
}

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.listRoles.mockResolvedValue({
    items: [
      {
        name: 'viewer',
        display_name: '只读查看者',
        permissions: ['assets:read'],
      },
      {
        name: 'security_analyst',
        display_name: '安全分析员',
        permissions: ['findings:read'],
      },
    ],
    next_cursor: null,
  });
});

describe('UsersPage pagination', () => {
  it('requests the default page and shows total plus page size', async () => {
    api.listUsersPage.mockImplementation(async ({ page: pageNo }) =>
      pageNo === 1
        ? pageResult(firstTwenty, 21, 1)
        : pageResult([user(21)], 21, 2),
    );

    await renderPage();

    await expect.element(page.getByText('共 21 条')).toBeVisible();
    // antd 测试环境默认英文 locale，只校验页容量控件显示的是 20。
    await expect
      .poll(() => document.querySelector('.ant-pagination-options')?.textContent)
      .toContain('20');
    expect(api.listUsersPage.mock.calls[0]?.[0]).toMatchObject({
      page: 1,
      pageSize: 20,
    });
    expect(
      Array.from(document.querySelectorAll('tbody tr')).filter((row) =>
        row.querySelector('.access-identity-text'),
      ),
    ).toHaveLength(20);
    await expect.element(page.getByText('账号总数')).toBeVisible();
    await expect.element(page.getByText('21', { exact: true }).first()).toBeVisible();
  });

  it('keeps total and page size visible when there is only one user', async () => {
    api.listUsersPage.mockResolvedValue(
      pageResult([user(1)], 1, 1, {
        total: 1,
        enabled: 1,
        pending_password: 0,
      }),
    );

    await renderPage();

    await expect.element(page.getByText('共 1 条')).toBeVisible();
    await expect
      .poll(() => document.querySelector('.ant-pagination-options')?.textContent)
      .toContain('20');
    expect(
      Array.from(document.querySelectorAll('tbody tr')).filter((row) =>
        row.querySelector('.access-identity-text'),
      ),
    ).toHaveLength(1);
  });

  it('loads page 2 without repeating page 1 rows', async () => {
    api.listUsersPage.mockImplementation(async ({ page: pageNo }) =>
      pageNo === 1
        ? pageResult(firstTwenty, 21, 1)
        : pageResult([user(21)], 21, 2),
    );

    await renderPage();
    await expect.element(page.getByText('共 21 条')).toBeVisible();

    await goToPage(2);

    await expect.poll(() => api.listUsersPage.mock.calls.at(-1)?.[0]).toMatchObject({
      page: 2,
      pageSize: 20,
    });
    await expect.element(page.getByText('@pagetest21')).toBeVisible();
    expect(document.querySelector('tbody')?.textContent).not.toContain(
      '@pagetest01',
    );
  });

  it('returns to page 1 when the status filter changes and shows the filtered empty state', async () => {
    api.listUsersPage.mockImplementation(async ({ page: pageNo, status }) => {
      if (status === 'disabled') {
        return pageResult([], 0, 1);
      }
      return pageNo === 1
        ? pageResult(firstTwenty, 21, 1)
        : pageResult([user(21)], 21, 2);
    });

    await renderPage();
    await expect.element(page.getByText('共 21 条')).toBeVisible();
    await goToPage(2);
    await expect.poll(() => api.listUsersPage.mock.calls.at(-1)?.[0]).toMatchObject({
      page: 2,
    });

    await clickSegment('已停用');

    await expect.poll(() => api.listUsersPage.mock.calls.at(-1)?.[0]).toMatchObject({
      page: 1,
      status: 'disabled',
    });
    await expect.element(page.getByText('没有符合筛选条件的用户')).toBeVisible();
  });

  it('falls back to the last valid page when the current page becomes empty', async () => {
    let shrunk = false;
    api.listUsersPage.mockImplementation(async ({ page: pageNo }) => {
      if (pageNo === 2) {
        shrunk = true;
        return pageResult([], 20, 2);
      }
      return shrunk
        ? pageResult(firstTwenty.slice(0, 19), 20, 1)
        : pageResult(firstTwenty, 21, 1);
    });

    await renderPage();
    await expect.element(page.getByText('共 21 条')).toBeVisible();

    await goToPage(2);

    await expect
      .poll(() => document.querySelector('.ant-pagination-item-active')?.textContent)
      .toBe('1');
    await expect.element(page.getByText('共 20 条')).toBeVisible();
    expect(api.listUsersPage.mock.calls.at(-1)?.[0]).toMatchObject({ page: 1 });
  });

  it('searches on the server and resets to page 1 after the debounce', async () => {
    api.listUsersPage.mockImplementation(async ({ page: pageNo, query }) => {
      if (query) return pageResult([user(1)], 1, 1);
      return pageNo === 1
        ? pageResult(firstTwenty, 21, 1)
        : pageResult([user(21)], 21, 2);
    });

    await renderPage();
    await expect.element(page.getByText('共 21 条')).toBeVisible();
    await goToPage(2);
    await expect.poll(() => api.listUsersPage.mock.calls.at(-1)?.[0]).toMatchObject({
      page: 2,
    });

    await page.getByRole('textbox', { name: '搜索用户' }).fill('pagetest01');

    await expect
      .poll(() => api.listUsersPage.mock.calls.at(-1)?.[0], { timeout: 3000 })
      .toMatchObject({ page: 1, query: 'pagetest01' });
    await expect.element(page.getByText('共 1 条')).toBeVisible();
  });
});
