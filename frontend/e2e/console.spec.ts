import { test, expect, type Page } from '@playwright/test';

const INITIAL = '123456';
const NEW_PASSWORD = 'AdminPass123!';

async function attemptLogin(page: Page, username: string, password: string): Promise<boolean> {
  await page.goto('/user/login');
  if (username !== 'admin') {
    await page.getByRole('textbox', { name: '用户名' }).fill(username);
  }
  await page.getByRole('textbox', { name: '密码' }).fill(password);
  await page.getByRole('button', { name: /登\s*录/ }).click();
  await page.waitForTimeout(1200);
  return !page.url().includes('/user/login');
}

async function login(page: Page, username = 'admin', password = INITIAL) {
  // 首个用例会改掉默认密码，后续用例用新密码重试。
  let ok = await attemptLogin(page, username, password);
  if (!ok && password === INITIAL) {
    ok = await attemptLogin(page, username, NEW_PASSWORD);
  }
  if (!ok) throw new Error(`登录失败：${username}`);

  const meResp = await page.request.get('/api/v1/auth/me');
  if (!meResp.ok()) throw new Error(`登录后 /auth/me ${meResp.status()}`);
  const me = (await meResp.json()) as { must_change_password?: boolean };
  if (me.must_change_password) {
    await page.goto('/user/force-change-password');
    const submit = page.getByRole('button', { name: '修改密码' });
    await submit.waitFor({ state: 'visible' });
    await page.getByRole('textbox', { name: '当前密码' }).fill(ok && password === INITIAL ? INITIAL : password);
    await page.getByRole('textbox', { name: '新密码', exact: true }).fill(NEW_PASSWORD);
    await page.getByRole('textbox', { name: '确认新密码' }).fill(NEW_PASSWORD);
    await submit.click();
    await page.waitForURL((url) => !url.pathname.includes('force-change-password'), { timeout: 15000 });
  }
  await page.goto('/overview');
  await page.getByRole('menuitem').first().waitFor({ state: 'visible' });
}

test.describe.configure({ mode: 'serial' });

test('登录并强制改密进入总览', async ({ page }) => {
  await login(page);
  await expect(page).toHaveURL(/\/overview$/);
  await expect(page.getByRole('menuitem').filter({ hasText: '资产与端点' })).toBeVisible();
  await expect(page.getByRole('menuitem').filter({ hasText: '风险与评估' })).toBeVisible();
  await expect(page.getByRole('menuitem').filter({ hasText: '策略与治理' })).toBeVisible();
});

test('管理员可访问全部页面', async ({ page }) => {
  await login(page);
  const pages: [string, string][] = [
    ['/overview', '端点'],
    ['/inventory/endpoints', '端点'],
    ['/inventory/assets', 'AI Agent 资产'],
    ['/risk/findings', '检测发现'],
    ['/risk/assessments', '评估任务'],
    ['/runtime/sessions', 'Runtime Session'],
    ['/governance/policies', '策略 Observe/Block'],
    ['/governance/users', '用户与 RBAC'],
    ['/governance/audit', '审计'],
    ['/response/actions', '响应操作'],
  ];
  for (const [path, header] of pages) {
    await page.goto(path);
    await expect(page.getByText(header).first()).toBeVisible();
  }
});

test('端点：生成一次性注册码', async ({ page }) => {
  await login(page);
  await page.goto('/inventory/endpoints');
  await page.getByRole('button', { name: '生成注册码' }).click();
  await expect(page.locator('.ant-modal textarea')).toHaveValue(/.+/);
});

test('端点：安装向导弹出已发布制品、下载与注册命令', async ({ page }) => {
  await login(page);
  await page.goto('/inventory/endpoints');
  await page.getByRole('button', { name: '注册并安装 Agent' }).click();
  await expect(page.locator('.ant-drawer-title')).toHaveText('注册并安装 Agent');
  // 默认 darwin/arm64 已在隔离环境打包发布。
  await expect(page.getByText(/已发布 Agent 0\.1\.0/)).toBeVisible();
  const download = page.getByRole('link', { name: '下载 Agent' });
  await expect(download).toHaveAttribute('href', /\/api\/v1\/agent-releases\/0\.1\.0\/darwin\/arm64/);
  // 认证改为每 Agent 随机令牌，不再提供 CA 证书下载。
  await expect(page.getByRole('link', { name: '下载部署 CA 证书' })).toHaveCount(0);
  await page.getByRole('button', { name: '生成一次性注册码' }).click();
  await expect(page.locator('.ant-alert').filter({ hasText: '一次性注册码' }).first()).toBeVisible({ timeout: 10000 });
  await expect(page.getByText(/仅保存在端点本机（0600），控制台不回显/).first()).toBeVisible();
  await expect(page.getByText(/\/api\/v1\/install\/agent\.sh/).first()).toBeVisible();
  // 手动步骤折叠后仍可展开查看分步命令；命令不再传 --ca-file。
  await page.getByText('手动安装（下载制品与分步命令）').click();
  const manual = page.locator('.install-commands').first();
  await expect(manual).toContainText('axivow-agent enroll');
  await expect(manual).not.toContainText('--ca-file');
});

test('资产与端点生命周期数据可加载（空态或真实数据）', async ({ page }) => {
  await login(page);
  await page.goto('/inventory/assets');
  await expect(page.getByText('AI Agent 资产').first()).toBeVisible();
  await page.goto('/risk/assessments');
  await expect(page.getByText('评估任务').first()).toBeVisible();
});

test('用户管理：创建查看者并验证 RBAC 菜单受限', async ({ page }) => {
  await login(page);
  const username = `viewer${Date.now().toString().slice(-6)}`;
  await page.goto('/governance/users');
  await page.getByRole('button', { name: '新建用户' }).click();
  await page.getByRole('textbox', { name: '用户名' }).fill(username);
  await page.getByRole('combobox', { name: '角色' }).click();
  await page.getByRole('option', { name: '只读查看者' }).click();
  await page.getByRole('button', { name: /确\s*定/ }).click();
  const modal = page.locator('.ant-modal-confirm-content');
  await expect(modal).toBeVisible();
  const text = (await modal.textContent()) ?? '';
  const match = text.match(/（仅显示一次）：(.+)$/);
  const viewerPassword = match ? match[1].trim() : NEW_PASSWORD;
  await page.getByRole('button', { name: /确\s*定/ }).click();
  await expect(page.getByText(username)).toBeVisible();

  await page.context().clearCookies();
  await login(page, username, viewerPassword);
  // viewer 无用户管理/响应操作/审计权限：对应菜单项不可见。
  await expect(page.getByRole('menuitem').filter({ hasText: '策略与治理' })).toHaveCount(0);
  await expect(page.getByRole('menuitem').filter({ hasText: '应急响应' })).toHaveCount(0);
  await expect(page.getByRole('menuitem').filter({ hasText: '资产与端点' })).toBeVisible();
});

test('策略：创建策略并可进入详情', async ({ page }) => {
  await login(page);
  await page.goto('/governance/policies');
  await page.getByRole('button', { name: '新建策略' }).click();
  const name = `e2e-policy-${Date.now().toString().slice(-6)}`;
  await page.getByRole('textbox', { name: '策略名称' }).fill(name);
  await page.getByRole('button', { name: /确\s*定/ }).click();
  await page.getByRole('link', { name }).click();
  await expect(page).toHaveURL(/\/governance\/policies\/.+/);
});

test('响应操作：发起 Kill Switch 显示 pending', async ({ page }) => {
  await login(page);
  await page.goto('/response/actions');
  await page.getByRole('button', { name: '发起 Kill Switch' }).click();
  await page.getByRole('textbox', { name: '目标 ID' }).fill('test-endpoint');
  await page.getByRole('textbox', { name: '原因' }).fill('e2e 验证');
  await page.getByRole('button', { name: /确\s*定/ }).click();
  await expect(page.getByText('kill_switch')).toBeVisible();
});
