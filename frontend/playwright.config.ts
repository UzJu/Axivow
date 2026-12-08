import { defineConfig } from '@playwright/test';

// The console currently keeps its unit tests under src/ (Vitest). Without an
// explicit testDir Playwright would pick those up and fail to import Vitest.
// Add real specs under e2e/ as they become available.
export default defineConfig({
  testDir: './e2e',
  timeout: 30_000,
  use: {
    baseURL: process.env.PLAYWRIGHT_BASE_URL || 'http://127.0.0.1:8000',
  },
});
