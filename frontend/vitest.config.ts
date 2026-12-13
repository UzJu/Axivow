import { join } from 'node:path';
import { playwright } from '@vitest/browser-playwright';
import { defineConfig } from 'vitest/config';

export default defineConfig({
  // 浏览器模式下首个用例会触发依赖预构建并重载页面，导致 setup 文件找不到
  // runner（"Vitest failed to find the runner"）。预先把这些依赖加入优化，
  // 避免测试运行中重载。
  optimizeDeps: {
    include: [
      'react',
      'react-dom',
      'react-dom/client',
      'react/jsx-dev-runtime',
      'react/jsx-runtime',
      'antd',
      '@ant-design/icons',
      'antd-style',
      'dayjs',
      'clsx',
      'vitest-browser-react',
    ],
  },
  plugins: [
    {
      name: 'vitest-less-as-module',
      // Umi 把普通 .less 当 CSS Modules 编译出 default 导出；裸 Vite 只把它
      // 当样式返回空模块，浏览器模式下 import styles from './style.less'
      // 会直接失败。测试里返回类名代理，行为与生产一致。
      // 使用虚拟模块 ID 避免 vite:css 的 transform 再次把代理代码当 Less 编译。
      enforce: 'pre' as const,
      resolveId(source: string) {
        const endpointStyles = /(?:components\/AIInventory\/style|pages\/endpoints\/(?:style|install-drawer))\.less$/;
        if (!source.endsWith('.less') || endpointStyles.test(source)) {
          return null;
        }
        return `\0less-mock:${source}.js`;
      },
      load(id: string) {
        if (!id.startsWith('\0less-mock:') || !id.endsWith('.js')) {
          return null;
        }
        return 'export default new Proxy({}, { get: (_target, key) => String(key) });';
      },
    },
    {
      name: 'vitest-md-raw-loader',
      transform(code, id) {
        if (!id.endsWith('.md')) {
          return null;
        }
        return {
          code: `export default ${JSON.stringify(String(code))};`,
          map: null,
        };
      },
    },
  ],
  resolve: {
    alias: {
      '@': join(__dirname, 'src'),
      '@root': join(__dirname),
      '@@': join(__dirname, 'src', '.umi'),
    },
  },
  test: {
    alias: {
      '@umijs/max': join(__dirname, 'tests/__mocks__/umi-max.tsx'),
    },
    browser: {
      enabled: true,
      // formatTime 按浏览器本地时区渲染（shared/format.ts）。CI runner 为 UTC，
      // 本地开发为 UTC+8，会把同一个 UTC fixture 渲染成不同时间。固定测试
      // 上下文时区，让时间断言与运行机器无关。
      provider: playwright({ contextOptions: { timezoneId: 'Asia/Shanghai' } }),
      headless: true,
      instances: [{ browser: 'chromium' }],
    },
    globals: true,
    setupFiles: ['./tests/setupTests.ts'],
    include: ['src/**/*.{test,spec}.{ts,tsx}'],
    exclude: ['node_modules', 'dist', '.umi'],
    coverage: {
      provider: 'v8',
      reporter: ['text', 'json', 'html'],
      include: ['src/**/*.{ts,tsx}'],
      exclude: [
        'src/.umi/**',
        'src/.umi-test/**',
        'src/.umi-production/**',
        'src/services/ant-design-pro/**',
        'src/**/*.d.ts',
        'src/**/index.style.ts',
      ],
    },
    passWithNoTests: true,
    testTimeout: 15000,
    // 浏览器模式下并行 iframe 会争抢 CPU/内存：整套并发时大量用例在 15s 内
    // 等不到可点击元素，单文件运行却全部通过。串行执行换取稳定结果。
    fileParallelism: false,
  },
});
