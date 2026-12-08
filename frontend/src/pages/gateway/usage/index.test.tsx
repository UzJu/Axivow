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

type TrendPointStub = { bucket: string; requests: number };

vi.mock('@ant-design/plots', () => ({
  Bar: () => null,
  Line: () => null,
  Pie: () => null,
  Column: (props: {
    data?: TrendPointStub[];
    onReady?: (args: {
      chart: {
        on: (event: string, handler: (payload: unknown) => void) => void;
      };
    }) => void;
  }) => (
    <button
      type="button"
      data-testid="trend-bucket"
      onClick={() => {
        const point = props.data?.find((item) => item.requests > 0);
        props.onReady?.({
          chart: {
            on: (_event, handler) => handler({ data: { data: point } }),
          },
        });
      }}
    >
      trend
    </button>
  ),
}));

const navigateSpy = vi.hoisted(() => vi.fn());

vi.mock('@umijs/max', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@umijs/max')>();
  return { ...actual, useNavigate: () => navigateSpy };
});

const api = vi.hoisted(() => ({
  getUsage: vi.fn(),
  getUsageSeries: vi.fn(),
  getUsageModels: vi.fn(),
  getUsageHealth: vi.fn(),
  getPolicyStatus: vi.fn(),
  listKeys: vi.fn(),
  listProviders: vi.fn(),
}));

vi.mock('@/services/axivow/gateway', () => ({
  getUsage: api.getUsage,
  getUsageSeries: api.getUsageSeries,
  getUsageModels: api.getUsageModels,
  getUsageHealth: api.getUsageHealth,
  getPolicyStatus: api.getPolicyStatus,
  listKeys: api.listKeys,
  listProviders: api.listProviders,
}));

function health(overrides: Record<string, unknown> = {}) {
  return {
    requests: 1000,
    success_rate: 0.997,
    p50_ms: 320,
    p95_ms: 980,
    p99_ms: 1500,
    ttft_ms: 400,
    ttft_samples: 12,
    latency: {
      inspect_avg_ms: 4,
      upstream_avg_ms: 620,
      stream_avg_ms: 900,
    },
    coverage: {
      inspected: 960,
      unchecked: 40,
      hit: 12,
      no_hit: 948,
      parse_failed: 25,
      skipped_large: 15,
    },
    pipeline: {
      blocked: 7,
      errors: 3,
    },
    heartbeat: {
      instances: 1,
      last_reported_at: '2026-12-05T10:00:00Z',
    },
    ...overrides,
  };
}

function currentBucket(): string {
  return new Date(Math.floor(Date.now() / 3_600_000) * 3_600_000).toISOString();
}

beforeEach(async () => {
  await page.viewport(1440, 1200);
  vi.clearAllMocks();
  api.getUsage.mockResolvedValue({
    requests: 1000,
    tokens: 2000,
    input_tokens: 1200,
    output_tokens: 800,
    ttft_ms: 400,
    ttft_samples: 3,
    blocked: 7,
  });
  api.getUsageSeries.mockResolvedValue({
    items: [
      {
        bucket: currentBucket(),
        requests: 6,
        blocked: 1,
        tokens: 827,
        input_tokens: 500,
        output_tokens: 327,
        ttft_ms: 1390,
      },
    ],
  });
  api.getUsageModels.mockResolvedValue({
    items: [
      {
        model: 'deepseek-v4-flash',
        requests: 1000,
        tokens: 2000,
        input_tokens: 1200,
        output_tokens: 800,
      },
    ],
  });
  api.getUsageHealth.mockResolvedValue(health());
  api.getPolicyStatus.mockResolvedValue({
    version: 'v3',
    published_at: '2026-12-05T10:00:00Z',
    dirty: true,
  });
  api.listKeys.mockResolvedValue({
    items: [
      { key_id: 'k1', app_id: 'app-a', name: 'App A' },
      { key_id: 'k2', app_id: 'app-a', name: 'App A key 2' },
    ],
  });
  api.listProviders.mockResolvedValue({
    items: [{ id: 'openai', base_url: 'https://api.openai.com' }],
  });
});

describe('GatewayUsagePage', () => {
  it('renders shared-range totals and a single-bucket trend', async () => {
    await render(
      <AntApp>
        <GatewayUsagePage />
      </AntApp>,
    );

    await expect
      .element(page.getByText('请求数（最近 24 小时）'))
      .toBeVisible();
    await expect
      .element(page.getByText('Token 用量（最近 24 小时）'))
      .toBeVisible();
    await expect.element(page.getByText('请求趋势')).toBeVisible();
    await expect.element(page.getByText('按模型分布')).toBeVisible();
    await expect.element(page.getByText('deepseek-v4-flash')).toBeVisible();
    await expect.element(page.getByText('100.00%')).toBeVisible();
    await expect.element(page.getByText(/峰值 .* 次 \/ 小时/)).toBeVisible();

    await page.getByText('deepseek-v4-flash').click();
    await vi.waitFor(() => expect(navigateSpy).toHaveBeenCalled());
    const url = navigateSpy.mock.calls[0][0] as string;
    expect(url).toContain('/gateway/requests?');
    expect(url).toContain('q=deepseek-v4-flash');
    expect(url).toContain('from=');
    expect(url).toContain('to=');
  });

  it('drills a trend bucket into the same time window', async () => {
    await render(
      <AntApp>
        <GatewayUsagePage />
      </AntApp>,
    );

    await page.getByTestId('trend-bucket').click();
    await vi.waitFor(() => expect(navigateSpy).toHaveBeenCalled());
    const url = navigateSpy.mock.calls[0][0] as string;
    expect(url).toContain('/gateway/requests?');
    expect(url).toContain('from=');
    expect(url).toContain('to=');
    expect(url).not.toContain('q=');
  });

  it('renders request results, latency, coverage and pipeline from usage health', async () => {
    await render(
      <AntApp>
        <GatewayUsagePage />
      </AntApp>,
    );

    await page.getByRole('tab', { name: '健康与覆盖' }).click();

    await expect.element(page.getByText('请求结果')).toBeVisible();
    await expect.element(page.getByText('HTTP 错误（5xx）')).toBeVisible();
    await expect.element(page.getByText('策略阻断').first()).toBeVisible();

    await expect.element(page.getByText('99.70%')).toBeVisible();
    await expect.element(page.getByText('320ms')).toBeVisible();
    await expect.element(page.getByText('980ms')).toBeVisible();
    await expect.element(page.getByText('1.50s')).toBeVisible();
    await expect.element(page.getByText('4ms')).toBeVisible();
    await expect.element(page.getByText('620ms')).toBeVisible();
    await expect.element(page.getByText('900ms')).toBeVisible();

    await expect
      .element(page.getByText('已检测（含 inspect span）'))
      .toBeVisible();
    await expect.element(page.getByText('未检测（覆盖缺失）')).toBeVisible();
    await expect.element(page.getByText('解析失败事件')).toBeVisible();
    await expect.element(page.getByText('超限跳过事件')).toBeVisible();
    await expect.element(page.getByText('审计事件口径').first()).toBeVisible();
    await expect
      .element(page.getByText('以是否包含 inspect span 推导'))
      .toBeVisible();

    await expect.element(page.getByText('流水线状态')).toBeVisible();
    await expect.element(page.getByText('已上报')).toBeVisible();
    await expect.element(page.getByText('v3')).toBeVisible();
    await expect.element(page.getByText('有未发布变更')).toBeVisible();

    await expect
      .element(page.getByText('非精确分解', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('在线 1 个实例', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('最近上报', { exact: false }))
      .toBeVisible();
  });

  it('drills HTTP errors and policy blocks into filtered request records', async () => {
    await render(
      <AntApp>
        <GatewayUsagePage />
      </AntApp>,
    );

    await page.getByRole('tab', { name: '健康与覆盖' }).click();
    await page.getByText('查看错误请求').first().click();
    await vi.waitFor(() => expect(navigateSpy).toHaveBeenCalledTimes(1));
    expect(navigateSpy.mock.calls[0][0]).toContain('status=5xx');

    await page.getByText('查看阻断请求').first().click();
    await vi.waitFor(() => expect(navigateSpy).toHaveBeenCalledTimes(2));
    expect(navigateSpy.mock.calls[1][0]).toContain('decision=block');
  });

  it('marks TTFT as having no valid samples when usage has none', async () => {
    api.getUsage.mockResolvedValue({
      requests: 1000,
      tokens: 2000,
      input_tokens: 1200,
      output_tokens: 800,
      ttft_ms: 0,
      ttft_samples: 0,
      blocked: 7,
    });
    api.getUsageHealth.mockResolvedValue({
      ...health(),
      ttft_ms: 0,
      ttft_samples: 0,
    });

    await render(
      <AntApp>
        <GatewayUsagePage />
      </AntApp>,
    );

    await page.getByRole('tab', { name: '健康与覆盖' }).click();
    await expect.element(page.getByText('无有效样本')).toBeVisible();
    await expect
      .element(page.getByText('所选时间范围内没有 ttft_ms > 0 的流式请求'))
      .toBeVisible();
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

    await expect.element(page.getByText('用量数据加载失败')).toBeVisible();
    await expect
      .element(page.getByText('health_unavailable', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('所选时间范围内没有请求数据'))
      .not.toBeInTheDocument();
    await expect
      .element(page.getByRole('button', { name: /重\s*试/ }))
      .toBeVisible();
  });

  it('shows a single empty state when the whole range has no traffic', async () => {
    api.getUsage.mockResolvedValue({
      requests: 0,
      tokens: 0,
      input_tokens: 0,
      output_tokens: 0,
      ttft_ms: 0,
      ttft_samples: 0,
      blocked: 0,
    });
    api.getUsageSeries.mockResolvedValue({ items: [] });
    api.getUsageModels.mockResolvedValue({ items: [] });
    api.getUsageHealth.mockResolvedValue({
      ...health(),
      requests: 0,
      coverage: {
        inspected: 0,
        unchecked: 0,
        hit: 0,
        no_hit: 0,
        parse_failed: 0,
        skipped_large: 0,
      },
      pipeline: { blocked: 0, errors: 0 },
    });

    await render(
      <AntApp>
        <GatewayUsagePage />
      </AntApp>,
    );

    await expect
      .element(page.getByText('所选时间范围内没有请求数据'))
      .toBeVisible();
    await expect
      .element(page.getByRole('tab', { name: '用量' }))
      .not.toBeInTheDocument();
  });

  it('scopes every usage request to the selected range with from', async () => {
    await render(
      <AntApp>
        <GatewayUsagePage />
      </AntApp>,
    );

    await vi.waitFor(() => expect(api.getUsage).toHaveBeenCalled());
    expect(api.getUsage.mock.calls[0][0]).toMatchObject({
      from: expect.any(String),
    });
    expect(api.getUsageSeries.mock.calls[0][0]).toMatchObject({
      from: expect.any(String),
    });
    expect(api.getUsageModels.mock.calls[0][0]).toMatchObject({
      from: expect.any(String),
    });
    expect(api.getUsageHealth.mock.calls[0][0]).toMatchObject({
      from: expect.any(String),
    });
  });
});
