import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import SensitiveProtectionPage from './index';

const api = vi.hoisted(() => ({
  getSensitiveProtectionConfig: vi.fn(),
  saveSensitiveProtectionConfig: vi.fn(),
  publishSensitiveProtectionConfig: vi.fn(),
  validateSensitivePattern: vi.fn(),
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
        ],
      },
    },
  }),
}));

vi.mock('@/services/ant-design-pro/api', () => ({
  validateSensitivePattern: api.validateSensitivePattern,
}));
vi.mock('@/services/axivow/sensitive-protection', () => ({
  getSensitiveProtectionConfig: api.getSensitiveProtectionConfig,
  saveSensitiveProtectionConfig: api.saveSensitiveProtectionConfig,
  publishSensitiveProtectionConfig: api.publishSensitiveProtectionConfig,
}));

beforeEach(() => {
  vi.clearAllMocks();
  api.saveSensitiveProtectionConfig.mockResolvedValue({
    policy_id: 'pol-sensitive',
    revision: 8,
    hash: 'abcdef1234567890',
    yaml: 'kind: RuntimePolicy',
  });
  api.getSensitiveProtectionConfig.mockResolvedValue({
    policy_id: 'pol-sensitive',
    policy_name: '敏感信息防护',
    mode: 'block',
    status: 'block_published',
    current_revision: 7,
    capture_original: true,
    detectors: [
      {
        category: 'secret.api_key',
        name: 'API Key',
        description: '',
        pattern: 'sk-[a-z]+',
        validator: 'none',
        enabled: true,
        builtin: true,
      },
    ],
    rules: [
      {
        id: 'rule-1',
        priority: 100,
        event: 'PreToolUse',
        field: 'tool_input',
        detector: 'secret.api_key',
        action: 'deny',
      },
    ],
    // 过渡期后端仍可能返回运行时内置规则；敏感页必须忽略。
    builtin_rules: [
      {
        id: 'rt.command.download_exec',
        title: '远程代码执行 · 下载执行',
        category: 'command',
        description: '',
        control_points: [],
        default_mode: 'observe',
        severity: 'high',
        implemented: true,
        configurable: true,
        enabled: true,
        mode: '',
        source: 'default',
      },
    ],
  });
});

describe('SensitiveProtectionPage', () => {
  it('shows only detectors and runtime rules with an independent mode and revision', async () => {
    await render(
      <AntApp>
        <SensitiveProtectionPage />
      </AntApp>,
    );

    await expect.element(page.getByText('敏感信息防护')).toBeVisible();
    await expect.element(page.getByText('版本 7')).toBeVisible();
    await expect.element(page.getByText('识别规则 · 1')).toBeVisible();
    await expect.element(page.getByText('运行规则 · 1')).toBeVisible();
    await expect
      .element(page.getByText('Block', { exact: true }))
      .toBeVisible();

    // 敏感页不显示运行时内置规则，也没有运行时规则的产品能力入口。
    await expect
      .element(page.getByText('远程代码执行 · 下载执行'))
      .not.toBeInTheDocument();
    await expect.element(page.getByText(/内置规则/)).not.toBeInTheDocument();
    await expect
      .element(page.getByText(/查看 .* 个产品/))
      .not.toBeInTheDocument();
  });

  it('toggles capture_original and submits it with the draft', async () => {
    await render(
      <AntApp>
        <SensitiveProtectionPage />
      </AntApp>,
    );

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
  });

  it('adds a runtime rule when the field picker is in tags mode', async () => {
    await render(
      <AntApp>
        <SensitiveProtectionPage />
      </AntApp>,
    );

    await page.getByText('运行规则 · 1').click();
    await page.getByRole('button', { name: /新增运行规则/ }).click();
    await expect.element(page.getByRole('dialog')).toBeVisible();
    await page.getByRole('button', { name: '保存到草稿' }).click();

    await expect.element(page.getByText('运行规则 · 2')).toBeVisible();
    await expect
      .element(page.getByText('prompt', { exact: true }))
      .toBeVisible();
  });
});
