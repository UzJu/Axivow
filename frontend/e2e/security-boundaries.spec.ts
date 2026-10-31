import { expect, test } from '@playwright/test';

// Read-only checks against the actual development backend, without resetting
// its database or invoking any native Agent lifecycle operation.
test('本地控制台登录入口与未认证 API 边界', async ({ page, request }) => {
  await page.goto('/user/login');
  await expect(page.getByRole('button', { name: /登\s*录/ })).toBeVisible();
  for (const path of ['users', 'assets', 'sessions', 'policies', 'audit']) {
    const response = await request.get(`/api/v1/${path}`);
    expect(response.status(), `${path} 必须要求认证`).toBe(401);
  }
});
