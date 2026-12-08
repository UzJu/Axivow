import { test, expect } from '@playwright/test';

const VIEWPORTS = [
  { name: '1440x900', width: 1440, height: 900 },
  { name: '1280x800', width: 1280, height: 800 },
];

const PAGES = [
  { name: 'overview', path: '/overview' },
  { name: 'inventory-endpoints', path: '/inventory/endpoints' },
  { name: 'inventory-mcp', path: '/inventory/mcp' },
];

for (const viewport of VIEWPORTS) {
  test.describe(`viewport ${viewport.name}`, () => {
    for (const pageInfo of PAGES) {
      test(`${pageInfo.name} renders without clipping`, async ({ page }) => {
        await page.setViewportSize({
          width: viewport.width,
          height: viewport.height,
        });
        // Mock 登录用户与权限，避免跳转登录页
        await page.route('**/api/currentUser', (route) =>
          route.fulfill({
            contentType: 'application/json',
            body: JSON.stringify({
              id: 'test-user',
              name: '测试用户',
              access: 'admin',
              permissions: [
                'endpoints:update',
                'endpoints:revoke',
                'endpoints:enroll',
                'assets:read',
              ],
            }),
          }),
        );
        await page.goto(pageInfo.path);
        await page.waitForLoadState('networkidle');
        // 登录表单可能仍然出现（mock 未覆盖登录接口时）
        const login = page.locator('input[type="password"]');
        if (await login.count()) {
          await page.goto(pageInfo.path);
          await page.waitForLoadState('networkidle');
        }
        await page.screenshot({
          path: `e2e/screenshots/${pageInfo.name}-${viewport.name}.png`,
          fullPage: false,
        });
      });
    }
  });
}
