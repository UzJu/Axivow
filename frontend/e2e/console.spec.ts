import { test, expect, type Page } from '@playwright/test';

const INITIAL = '123456';
const NEW_PASSWORD = 'AdminPass123!';

async function login(page: Page, password = INITIAL) {
  await page.goto('/user/login');
  await page.getByRole('textbox', { name: '密码' }).fill(password);
  await page.getByRole('button', { name: /登\s*录/ }).click();
  // 等待跳转稳定（控制台或强制改密页）。
  await page.waitForURL(/force-change-password|\/(users|endpoints)/, { timeout: 10000 });
  if (page.url().includes('force-change-password')) {
    await page.getByRole('textbox', { name: '当前密码' }).fill(password);
    await page.getByRole('textbox', { name: '新密码', exact: true }).fill(NEW_PASSWORD);
    await page.getByRole('textbox', { name: '确认新密码' }).fill(NEW_PASSWORD);
    await page.getByRole('button', { name: '修改密码' }).click();
    await page.waitForURL(/\/(users|endpoints)/, { timeout: 10000 });
  }
}

test.describe.configure({ mode: 'serial' });

test('登录并强制改密', async ({ page }) => {
  await login(page);
  await expect(page).toHaveURL(/\/users$/);
});

test('管理员菜单与页面覆盖', async ({ page }) => {
  await login(page);
  // 管理员拥有全部权限，侧栏应含 8 项导航。
  for (const name of ['用户', '端点', '资产', '运行时活动', '策略', '响应操作', '审计']) {
    await expect(page.getByRole('menuitem').filter({ hasText: name }).first()).toBeVisible();
  }
  // 逐页渲染（空态或数据均正常）。
  const pages = [
    ['/users', '用户与 RBAC'],
    ['/endpoints', '端点'],
    ['/assets', 'AI Agent 资产'],
    ['/runtime/sessions', 'Runtime Session'],
    ['/policies', '策略 Observe/Block'],
    ['/actions', '响应操作'],
    ['/audit', '审计'],
  ];
  for (const [path, header] of pages) {
    await page.goto(path);
    await expect(page.getByText(header).first()).toBeVisible();
  }
});

test('用户管理：创建只读查看者', async ({ page }) => {
  await login(page);
  await page.goto('/users');
  await page.getByRole('button', { name: '新建用户' }).click();
  await page.getByRole('textbox', { name: '用户名' }).fill('viewer1');
  await page.getByRole('combobox', { name: '角色' }).click();
  await page.getByRole('option', { name: '只读查看者' }).click();
  await page.getByRole('button', { name: /确\s*定/ }).click();
  // 捕获一次性初始密码（仅显示一次）。
  const modal = page.locator('.ant-modal-confirm-content');
  await expect(modal).toBeVisible();
  const text = (await modal.textContent()) ?? '';
  const match = text.match(/（仅显示一次）：(.+)$/);
  const viewerPassword = match ? match[1].trim() : NEW_PASSWORD;
  await page.getByRole('button', { name: /确\s*定/ }).click();
  // 新用户出现在列表中。
  await expect(page.getByText('viewer1')).toBeVisible();

  // 退出后以 viewer 登录，验证 RBAC 菜单受限。
  await page.context().clearCookies();
  await page.goto('/user/login');
  await page.getByRole('textbox', { name: '用户名' }).fill('viewer1');
  await page.getByRole('textbox', { name: '密码' }).fill(viewerPassword);
  await page.getByRole('button', { name: /登\s*录/ }).click();
  if (page.url().includes('force-change-password')) {
    await page.getByRole('textbox', { name: '当前密码' }).fill(viewerPassword);
    await page.getByRole('textbox', { name: '新密码', exact: true }).fill('ViewerPass123!');
    await page.getByRole('textbox', { name: '确认新密码' }).fill('ViewerPass123!');
    await page.getByRole('button', { name: '修改密码' }).click();
    await page.waitForURL('**/endpoints');
  }
  // viewer 无 users:read / actions:issue / audit:read，菜单应受限。
  await expect(page.getByRole('menuitem').filter({ hasText: '用户' })).toHaveCount(0);
  await expect(page.getByRole('menuitem').filter({ hasText: '响应操作' })).toHaveCount(0);
  await expect(page.getByRole('menuitem').filter({ hasText: '审计' })).toHaveCount(0);
  await expect(page.getByRole('menuitem').filter({ hasText: '端点' }).first()).toBeVisible();
});

test('端点：生成一次性注册码', async ({ page }) => {
  await login(page);
  await page.goto('/endpoints');
  await page.getByRole('button', { name: '生成注册码' }).click();
  const modal = page.locator('.ant-modal');
  await expect(modal).toBeVisible();
  const code = page.locator('.ant-modal textarea');
  await expect(code).toHaveValue(/.+/);
});

test('策略：创建策略', async ({ page }) => {
  await login(page);
  await page.goto('/policies');
  await page.getByRole('button', { name: '新建策略' }).click();
  await page.getByRole('textbox', { name: '策略名称' }).fill('redact-outbound-secrets');
  await page.getByRole('button', { name: /确\s*定/ }).click();
  await expect(page.getByText('redact-outbound-secrets')).toBeVisible();
});

test('响应操作：发起 Kill Switch', async ({ page }) => {
  await login(page);
  await page.goto('/actions');
  await page.getByRole('button', { name: '发起 Kill Switch' }).click();
  await page.getByRole('textbox', { name: '目标 ID' }).fill('test-endpoint');
  await page.getByRole('textbox', { name: '原因' }).fill('e2e 验证');
  await page.getByRole('button', { name: /确\s*定/ }).click();
  await expect(page.getByText('kill_switch')).toBeVisible();
});
