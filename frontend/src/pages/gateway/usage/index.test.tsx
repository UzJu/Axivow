import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import GatewayUsagePage from './index';

vi.mock('antd-style', () => ({
  createStyles: () => () => ({
    styles: new Proxy({}, { get: () => '' }),
    cx: (...args: unknown[]) => args.filter(Boolean).join(' '),
    theme: {},
  }),
}));

const api = vi.hoisted(() => ({
  getUsage: vi.fn(),
  getUsageSeries: vi.fn(),
  getUsageModels: vi.fn(),
  getUsageHealth: vi.fn(),
}));

vi.mock('@/services/axivow/gateway', () => ({
  getUsage: api.getUsage,
  getUsageSeries: api.getUsageSeries,
  getUsageModels: api.getUsageModels,
  getUsageHealth: api.getUsageHealth,
}));

function health(overrides: Record<string, unknown> = {}) {
  return {
    requests: 1000,
    success_rate: 0.997,
    p50_ms: 320,
    p95_ms: 980,
    p99_ms: 1500,
    latency: {
      inspect_avg_ms: 4,
      upstream_avg_ms: 620,
      stream_avg_ms: 900,
    },
    coverage: {
      inspected: 960,
      unchecked: 40,
      parse_failed: 25,
      skipped_large: 15,
    },
    pipeline: {
      blocked: 7,
      errors: 3,
    },
    ...overrides,
  };
}

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.getUsage.mockResolvedValue({
    requests: 1000,
    tokens: 2000,
    ttft_ms: 400,
    blocked: 7,
  });
  api.getUsageSeries.mockResolvedValue({ items: [] });
  api.getUsageModels.mockResolvedValue({
    items: [{ model: 'deepseek-v4-flash', requests: 1000, tokens: 2000 }],
  });
  api.getUsageHealth.mockResolvedValue(health());
});

describe('GatewayUsagePage health tab', () => {
  it('renders latency percentiles, coverage and pipeline from usage health', async () => {
    await render(
      <AntApp>
        <GatewayUsagePage />
      </AntApp>,
    );

    await page.getByRole('tab', { name: '健康与覆盖' }).click();

    await expect.element(page.getByText('99.70%')).toBeVisible();
    await expect.element(page.getByText('320ms')).toBeVisible();
    await expect.element(page.getByText('980ms')).toBeVisible();
    await expect.element(page.getByText('1.50s')).toBeVisible();
    await expect.element(page.getByText('4ms')).toBeVisible();
    await expect.element(page.getByText('620ms')).toBeVisible();
    await expect.element(page.getByText('900ms')).toBeVisible();

    await expect.element(page.getByText('已检查（inspected）')).toBeVisible();
    await expect.element(page.getByText('未检查（unchecked）')).toBeVisible();
    await expect
      .element(page.getByText('解析失败事件（parse_failed）'))
      .toBeVisible();
    await expect
      .element(page.getByText('超限跳过事件（skipped_large）'))
      .toBeVisible();
    await expect.element(page.getByText('策略阻断（blocked）')).toBeVisible();
    await expect.element(page.getByText('上游 5xx（errors）')).toBeVisible();

    await expect
      .element(page.getByText('非精确分解', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('以是否包含 inspect span 推导'))
      .toBeVisible();
    await expect
      .element(page.getByText('暂无成本与风险评分数据'))
      .toBeVisible();
    await expect
      .element(page.getByText('未提供健康检查接口'))
      .not.toBeInTheDocument();
  });

  it('shows an error with retry when any endpoint fails, not an empty state', async () => {
    api.getUsageHealth.mockRejectedValue({
      response: { data: { error: 'health_unavailable' } },
    });

    await render(
      <AntApp>
        <GatewayUsagePage />
      </AntApp>,
    );

    await expect
      .element(page.getByText('用量数据加载失败'))
      .toBeVisible();
    await expect
      .element(page.getByText('health_unavailable', { exact: false }))
      .toBeVisible();
    await expect.element(page.getByText('暂无健康数据')).not.toBeInTheDocument();
    await expect
      .element(page.getByText('所选时间范围内没有请求数据'))
      .not.toBeInTheDocument();
    await expect
      .element(page.getByText('Gateway 未接入，暂无数据'))
      .not.toBeInTheDocument();
    await expect.element(page.getByRole('button', { name: /重\s*试/ })).toBeVisible();
  });

  it('scopes the top summary to the selected range with from', async () => {
    await render(
      <AntApp>
        <GatewayUsagePage />
      </AntApp>,
    );

    await vi.waitFor(() => expect(api.getUsage).toHaveBeenCalled());
    expect(api.getUsage.mock.calls[0][0]).toMatchObject({
      from: expect.any(String),
    });
    await expect
      .element(page.getByText('请求数（最近 24 小时）'))
      .toBeVisible();
    await expect
      .element(page.getByText('仅统计 ttft_ms > 0 的流式请求'))
      .toBeVisible();
  });
});
