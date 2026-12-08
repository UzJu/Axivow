import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { RuntimeJudgment } from './judgments';
import { listSessionJudgments, normalizeSessionJudgments } from './judgments';

const requestMock = vi.hoisted(() => vi.fn());

vi.mock('@umijs/max', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@umijs/max')>();
  return { ...actual, request: requestMock };
});

function judgment(overrides: Partial<RuntimeJudgment> = {}): RuntimeJudgment {
  return {
    judgment_id: 'j-1',
    event_id: 'evt-1',
    status: 'succeeded',
    verdict: 'suspicious',
    risk_score: 62,
    confidence: 0.8,
    categories: [],
    evidence: [],
    trigger_kind: 'session_event',
    shadow: true,
    cache_hit: false,
    input_tokens: 0,
    output_tokens: 0,
    latency_ms: 100,
    created_at: '2026-11-01T00:10:00Z',
    updated_at: '2026-11-01T00:10:00Z',
    ...overrides,
  };
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe('listSessionJudgments', () => {
  it('只请求当前会话的一页，默认 limit=100', async () => {
    requestMock.mockResolvedValue({
      items: [judgment()],
      summary: { count: 1, max_risk_score: 62 },
    });

    const result = await listSessionJudgments('s/1');

    expect(requestMock).toHaveBeenCalledWith(
      '/api/v1/runtime/sessions/s%2F1/judgments',
      { method: 'GET', params: { limit: 100 } },
    );
    expect(result.items).toHaveLength(1);
    expect(result.summary).toEqual({
      count: 1,
      max_risk_score: 62,
      latest_verdict: undefined,
      latest_at: undefined,
    });
  });

  it('允许调用方指定更小的 limit', async () => {
    requestMock.mockResolvedValue({ items: [], summary: null });

    await listSessionJudgments('s-1', 20);

    expect(requestMock).toHaveBeenCalledWith(
      '/api/v1/runtime/sessions/s-1/judgments',
      { method: 'GET', params: { limit: 20 } },
    );
  });
});

describe('normalizeSessionJudgments', () => {
  it('摘要缺失时按条目推导，不伪造 0 次研判', () => {
    const result = normalizeSessionJudgments({
      items: [
        judgment({ judgment_id: 'j-a', risk_score: 88 }),
        judgment({ judgment_id: 'j-b', risk_score: 12 }),
      ],
    });
    expect(result.summary).toEqual({
      count: 2,
      max_risk_score: 88,
      latest_verdict: undefined,
      latest_at: undefined,
    });
  });

  it('非法响应按空结果处理', () => {
    expect(normalizeSessionJudgments(null)).toEqual({
      items: [],
      summary: {
        count: 0,
        max_risk_score: 0,
        latest_verdict: undefined,
        latest_at: undefined,
      },
    });
  });
});
