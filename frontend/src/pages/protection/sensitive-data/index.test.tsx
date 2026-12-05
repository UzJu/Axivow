import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type {
  SensitiveDetector,
  SensitiveProtectionConfig,
  SensitiveProtectionSnapshot,
  SensitiveRule,
} from '@/services/axivow/sensitive-protection';

const api = vi.hoisted(() => ({
  getSensitiveProtectionConfig: vi.fn(),
  saveSensitiveProtectionConfig: vi.fn(),
  publishSensitiveProtectionConfig: vi.fn(),
  validateSensitivePattern: vi.fn(),
  listEndpointsPage: vi.fn(),
  getPolicyStatus: vi.fn(),
}));

vi.mock('@umijs/max', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useModel: () => ({
    initialState: {
      currentUser: {
        permissions: [
          'policies:read',
          'policies:draft',
          'policies:publish_observe',
          'policies:publish_block',
          'endpoints:read',
        ],
      },
    },
  }),
}));

vi.mock('@/services/axivow/sensitive-protection', () => ({
  getSensitiveProtectionConfig: api.getSensitiveProtectionConfig,
  saveSensitiveProtectionConfig: api.saveSensitiveProtectionConfig,
  publishSensitiveProtectionConfig: api.publishSensitiveProtectionConfig,
}));

vi.mock('@/services/axivow/gateway', () => ({
  getPolicyStatus: api.getPolicyStatus,
}));

vi.mock('@/services/ant-design-pro/api', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/ant-design-pro/api')>();
  return { ...actual, validateSensitivePattern: api.validateSensitivePattern };
});

vi.mock('@/services/axivow/inventory', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/inventory')>();
  return { ...actual, listEndpointsPage: api.listEndpointsPage };
});

import SensitiveProtectionPage from './index';

const CATEGORIES = [
  'secret.private_key',
  'secret.jwt',
  'secret.connection_string',
  'secret.basic_auth',
  'secret.bearer_token',
  'secret.api_key',
  'cloud.aws_access_key',
  'cloud.aws_secret_key',
  'cloud.gcp_api_key',
  'cloud.gcp_oauth_secret',
  'cloud.azure_storage_key',
  'cloud.aliyun_access_key',
  'cloud.tencent_secret_id',
  'cloud.volcengine_access_key',
  'cloud.github_token',
  'cloud.gitlab_token',
  'cloud.slack_token',
  'cloud.stripe_key',
  'cloud.digitalocean_token',
  'cloud.huggingface_token',
  'cloud.npm_token',
  'cloud.sendgrid_key',
  'cloud.shopify_token',
  'credential.password',
  'finance.iban',
  'finance.swift_bic',
  'finance.crypto_wallet',
  'pii.cn_id',
  'pii.phone',
  'pii.credit_card',
  'pii.us_ssn',
  'pii.passport',
  'pii.email',
];

function buildDetectors(): SensitiveDetector[] {
  return CATEGORIES.map((category) => ({
    category,
    name: category,
    description: `${category} 的识别说明`,
    pattern: '[a-z]+',
    validator: 'none',
    enabled: true,
    builtin: true,
    sample: '',
    counter_example: '',
  }));
}

function buildConfig(
  overrides: Partial<SensitiveProtectionConfig> = {},
): SensitiveProtectionConfig {
  const detectors = buildDetectors();
  const published: SensitiveProtectionSnapshot = {
    revision: 7,
    mode: 'observe',
    status: 'observe_published',
    detectors,
    rules: [],
    capture_original: true,
  };
  return {
    policy_id: 'pol-1',
    policy_name: '敏感信息防护',
    mode: 'observe',
    status: 'observe_published',
    current_revision: 7,
    detectors,
    rules: [],
    capture_original: true,
    published,
    ...overrides,
  };
}

async function renderPage() {
  await render(
    <AntApp>
      <SensitiveProtectionPage />
    </AntApp>,
  );
  await expect.element(page.getByText('敏感信息防护')).toBeVisible();
}

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.getSensitiveProtectionConfig.mockResolvedValue(buildConfig());
  api.saveSensitiveProtectionConfig.mockResolvedValue({
    policy_id: 'pol-1',
    revision: 8,
    hash: 'abcdef1234567890',
    yaml: 'kind: RuntimePolicy',
  });
  api.publishSensitiveProtectionConfig.mockResolvedValue({
    status: 'observe_published',
  });
  api.getPolicyStatus.mockResolvedValue({
    version: '7',
    published_at: null,
    dirty: false,
  });
  api.validateSensitivePattern.mockResolvedValue({
    valid: true,
    sample_matches: true,
    counter_matches: false,
  });
  api.listEndpointsPage.mockResolvedValue({
    items: [
      { policy_version: 'bundle-none-7-abcd1234' },
      { policy_version: 'bundle-none-7-efgh5678' },
    ],
    next_cursor: null,
    total: 2,
  });
});

async function addDefaultRule() {
  await page.getByRole('button', { name: /新增运行规则/ }).click();
  await expect.element(page.getByRole('dialog')).toBeVisible();
  await page.getByRole('button', { name: '保存到草稿' }).click();
}

describe('SensitiveProtectionPage', () => {
  it('shows 33 built-in detectors, zero rules and the published Observe behavior', async () => {
    await renderPage();

    await expect.element(page.getByText('已发布观察')).toBeVisible();
    await expect.element(page.getByText('版本 7')).toBeVisible();
    await expect
      .element(page.getByRole('tab', { name: '识别分类 33' }))
      .toBeVisible();
    await expect
      .element(page.getByRole('tab', { name: '运行规则 0' }))
      .toBeVisible();
    await expect.element(page.getByText('暂无运行规则')).toBeVisible();
    await page.getByRole('img', { name: '空规则说明' }).hover();
    await expect.element(page.getByText(/不会拦截/)).toBeVisible();
    await expect.element(page.getByText('Agent 已同步 2/2')).toBeVisible();
    await expect.element(page.getByText('与已发布版本一致')).toBeVisible();

    await page.getByRole('button', { name: '查看识别分类' }).click();
    await expect
      .element(page.getByText('secret.private_key').first())
      .toBeVisible();
    await expect
      .element(page.getByRole('tab', { name: '识别分类 33' }))
      .toHaveAttribute('aria-selected', 'true');
  });

  it('shows a deny rule as configured block but currently record-only under Observe', async () => {
    await renderPage();
    await addDefaultRule();

    await expect.element(page.getByText('rule-1')).toBeVisible();
    await expect.element(page.getByText('阻断', { exact: true })).toBeVisible();
    await expect
      .element(page.getByText('仅记录', { exact: true }))
      .toBeVisible();
    await expect.element(page.getByText('有未保存改动')).toBeVisible();
  });

  it('previews Block execution conditions while keeping the endpoint boundary explicit', async () => {
    await renderPage();
    await addDefaultRule();

    await page.getByText('拦截 · 执行动作').click();
    await page.getByRole('button', { name: '检查并发布' }).click();

    await expect.element(page.getByRole('dialog')).toBeVisible();
    await expect
      .element(page.getByText('检查并发布 · 拦截 · 执行动作'))
      .toBeVisible();
    await expect.element(page.getByText('AI Gateway 拦截')).toBeVisible();
    await expect
      .element(
        page.getByRole('dialog').getByText('同步控制点', { exact: true }),
      )
      .toBeVisible();
    await expect
      .element(
        page
          .getByRole('dialog')
          .getByText(/端点.*脱敏上报/)
          .first(),
      )
      .toBeVisible();
  });

  it('blocks publishing a non-synchronous deny rule in Block mode', async () => {
    const rule: SensitiveRule = {
      id: 'post-response-deny',
      priority: 100,
      event: 'PostToolUse',
      field: 'tool_response',
      detector: 'pii.email',
      action: 'deny',
    };
    api.getSensitiveProtectionConfig.mockResolvedValue(
      buildConfig({ rules: [rule] }),
    );

    await renderPage();
    await page.getByText('拦截 · 执行动作').click();
    await page.getByRole('button', { name: '检查并发布' }).click();

    await expect
      .element(page.getByText('1 条规则在拦截模式下不满足同步控制条件'))
      .toBeVisible();
    await expect
      .element(page.getByText('拦截模式下不可执行', { exact: true }))
      .toBeVisible();
    await expect
      .element(page.getByRole('button', { name: '保存并发布为拦截' }))
      .toBeDisabled();
  });

  it('keeps the published capture setting visible after saving a draft change', async () => {
    await renderPage();
    await page.getByRole('tab', { name: '采集设置' }).click();

    const capture = page.getByRole('switch', {
      name: '采集命中原文样本',
    });
    await expect.element(capture).toBeChecked();
    await capture.click();
    await page.getByRole('button', { name: '保存草稿' }).click();

    await expect
      .poll(() => api.saveSensitiveProtectionConfig.mock.calls.length)
      .toBe(1);
    expect(api.saveSensitiveProtectionConfig).toHaveBeenCalledWith(
      expect.objectContaining({ capture_original: false }),
    );
    await expect
      .element(page.getByText('当前已发布版本仍为「开启」'))
      .toBeVisible();
    await expect.element(page.getByText('草稿变更，待发布')).toBeVisible();
    await expect.element(page.getByText('草稿已保存，待发布')).toBeVisible();
    await expect.element(page.getByText('草稿 v8')).toBeVisible();
  });

  it('keeps unsaved input when saving the draft fails', async () => {
    api.saveSensitiveProtectionConfig.mockRejectedValueOnce(
      new Error('保存失败：网络不可用'),
    );
    await renderPage();
    await addDefaultRule();

    await page.getByRole('button', { name: '保存草稿' }).click();
    await expect
      .poll(() => api.saveSensitiveProtectionConfig.mock.calls.length)
      .toBe(1);

    await expect.element(page.getByText('rule-1')).toBeVisible();
    await expect.element(page.getByText('有未保存改动')).toBeVisible();
  });

  it('warns that the gateway bundle still needs publishing after a policy publish', async () => {
    api.getPolicyStatus.mockResolvedValue({
      version: '7',
      published_at: null,
      dirty: true,
    });
    await renderPage();
    await addDefaultRule();

    await page.getByRole('button', { name: '检查并发布' }).click();
    await page.getByRole('button', { name: '保存并发布为观察' }).click();

    await expect
      .element(
        page.getByText(
          'AI Gateway 检测规则已更新但尚未发布，请在「AI Gateway → 模型与路由」发布后生效',
        ),
      )
      .toBeVisible();
  });

  it('keeps the draft and previous published revision when publishing fails', async () => {
    api.publishSensitiveProtectionConfig.mockRejectedValueOnce(
      new Error('发布失败：网关不可用'),
    );
    await renderPage();
    await addDefaultRule();

    await page.getByRole('button', { name: '检查并发布' }).click();
    await page.getByRole('button', { name: '保存并发布为观察' }).click();

    await expect
      .poll(() => api.publishSensitiveProtectionConfig.mock.calls.length)
      .toBe(1);
    await expect.element(page.getByRole('dialog')).toBeVisible();
    await expect
      .element(page.getByText('发布失败', { exact: true }))
      .toBeVisible();
    await expect.element(page.getByText('发布失败：网关不可用')).toBeVisible();
    await expect
      .element(page.getByText('草稿已保留；已发布版本与终端当前配置未被修改。'))
      .toBeVisible();

    await page.getByRole('button', { name: /取\s*消/ }).click();
    await expect.element(page.getByText('已发布观察')).toBeVisible();
    await expect.element(page.getByText('版本 7')).toBeVisible();
    await expect.element(page.getByText('rule-1')).toBeVisible();
    await expect.element(page.getByText('草稿 v8')).toBeVisible();
  });
});
