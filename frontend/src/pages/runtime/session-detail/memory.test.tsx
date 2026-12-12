import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { SessionMemory } from '@/services/axivow/session-memory';
import {
  getSessionMemory,
  normalizeSessionMemory,
} from '@/services/axivow/session-memory';
import SessionTracePage from './index';
import SessionMemoryCard, {
  coverageListText,
  coverageRatioLabel,
  eventsPurgedLabel,
  memoryKeyKindLabel,
  memorySeverityMeta,
  memoryStatusLabel,
  summarySourceLabel,
} from './memory';

const state = vi.hoisted(() => ({
  permissions: ['runtime:read'] as string[],
  sessionId: 's-1',
}));

const http = vi.hoisted(() => ({
  request: vi.fn(),
}));

const runtimeApi = vi.hoisted(() => ({
  getSessionEvent: vi.fn(),
}));

const judgmentsApi = vi.hoisted(() => ({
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
    request: http.request,
  };
});

vi.mock('@/services/axivow/runtime', () => ({
  getSessionEvent: runtimeApi.getSessionEvent,
}));

vi.mock('@/services/axivow/judgments', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/judgments')>();
  return { ...actual, listSessionJudgments: judgmentsApi.listSessionJudgments };
});

vi.mock('@/components/SessionTrace/SessionObservability', () => ({
  default: () => <div>会话观测占位</div>,
}));

function memory(overrides: Partial<SessionMemory> = {}): SessionMemory {
  return {
    session_id: 's-1',
    status: 'partial',
    coverage: {
      events_total: 42,
      events_selected: 12,
      summary_available: false,
      summary_source: 'none',
      missing_fields: ['tool_input'],
      truncated_sections: ['recent'],
      events_purged: false,
    },
    keys: [
      {
        event_id: 'evt-deny',
        kind: 'deny',
        severity: 'high',
        observed_at: '2026-11-01T00:10:00Z',
        excerpt: '拒绝访问 /etc/shadow',
      },
      {
        event_id: 'evt-goal',
        kind: 'user_goal',
        severity: 'low',
        observed_at: '2026-11-01T00:01:00Z',
        excerpt: '目标：整理日志',
      },
    ],
    digest: { tool_calls: 7, urls: ['https://example.test'] },
    recent: [
      {
        event_id: 'evt-r1',
        event_kind: 'PreToolUse',
        tool_name: 'Bash',
        observed_at: '2026-11-01T00:05:00Z',
        excerpt: 'cat /etc/hosts',
      },
    ],
    ...overrides,
  };
}

function emptyMemory(): SessionMemory {
  return memory({
    coverage: {
      events_total: 0,
      events_selected: 0,
      summary_available: false,
      summary_source: 'none',
      missing_fields: [],
      truncated_sections: [],
      events_purged: false,
    },
    keys: [],
    digest: {},
    recent: [],
  });
}

function memoryWithSummary(): SessionMemory {
  return memory({
    coverage: {
      ...memory().coverage,
      summary_available: true,
      summary_source: 'model',
    },
    summary: {
      available: true,
      version_id: 's-1#v3',
      version: 3,
      kind: 'segment',
      summary: '模型摘要正文：会话只读取了 /repo 中的文件。',
      claims: [
        {
          claim_id: 'c1',
          text: '会话只读取了 /repo 中的文件。',
          evidence_event_ids: ['evt-claim-1'],
        },
      ],
      from_sequence: 1,
      to_sequence: 12,
      source_hash: 'sha256:claim',
      model_profile: 'model-1',
      model_name: 'deepseek-v4-flash',
      prompt_version: 'session-summary-001',
      degraded_reasons: [],
      created_at: '2026-11-04T00:48:38Z',
    },
  });
}

async function renderMemory(canRead = true) {
  await render(
    <AntApp>
      <SessionMemoryCard sessionId="s-1" canRead={canRead} />
    </AntApp>,
  );
}

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  state.permissions = ['runtime:read'];
  http.request.mockResolvedValue(memory());
  judgmentsApi.listSessionJudgments.mockResolvedValue({
    items: [],
    summary: { count: 0, max_risk_score: 0 },
  });
  runtimeApi.getSessionEvent.mockResolvedValue({
    event_id: 'evt-deny',
    sequence: 1,
    agent_product: 'claude-code',
    surface: 'tool',
    native_event_name: 'PreToolUse',
    normalized_fields: { tool_name: 'Bash' },
    observed_at: '2026-11-01T00:10:00Z',
  });
});

describe('会话记忆服务', () => {
  it('只请求一次固定端点，不带分页参数', async () => {
    const result = await getSessionMemory('s/1');

    expect(http.request).toHaveBeenCalledTimes(1);
    expect(http.request).toHaveBeenCalledWith(
      '/api/v1/runtime/sessions/s%2F1/memory',
      { method: 'GET' },
    );
    expect(result.coverage.events_total).toBe(42);
    expect(result.keys).toHaveLength(2);
  });

  it('缺失或非法字段标记为未上报，不补造 0 或 false', () => {
    const parsed = normalizeSessionMemory({
      session_id: 's-1',
      status: 'ready',
      coverage: {
        events_total: '5',
        events_selected: -1,
        summary_available: 'yes',
        summary_source: 'other',
        missing_fields: [' tool_input ', 'tool_input', '', 7],
        truncated_sections: 'recent',
        events_purged: 1,
      },
      keys: [null, { event_id: 'evt-1', kind: 'custom' }],
      digest: ['not-an-object'],
      recent: [{}],
    });

    expect(parsed.coverage).toEqual({
      events_total: null,
      events_selected: null,
      summary_available: null,
      summary_source: null,
      missing_fields: ['tool_input'],
      truncated_sections: [],
      events_purged: null,
    });
    expect(parsed.keys).toEqual([
      {
        event_id: 'evt-1',
        kind: 'custom',
        severity: undefined,
        observed_at: undefined,
        excerpt: undefined,
      },
    ]);
    expect(parsed.digest).toEqual({});
    expect(parsed.recent[0]?.event_id).toBe('');
  });

  it('顶层不是对象时抛错，不返回伪造的空记忆', () => {
    expect(() => normalizeSessionMemory(null)).toThrow('会话记忆响应格式无效');
    expect(() => normalizeSessionMemory([])).toThrow('会话记忆响应格式无效');
  });
});

describe('会话记忆纯函数', () => {
  it('覆盖计数缺失时只展示已知部分', () => {
    expect(coverageRatioLabel({ events_total: 10, events_selected: 4 })).toBe(
      '4 / 10',
    );
    expect(
      coverageRatioLabel({ events_total: 10, events_selected: null }),
    ).toBe('总数 10，覆盖未上报');
    expect(coverageRatioLabel({ events_total: null, events_selected: 4 })).toBe(
      '已覆盖 4，总数未上报',
    );
    expect(
      coverageRatioLabel({ events_total: null, events_selected: null }),
    ).toBe('未上报');
  });

  it('空数组表示未上报，不写成无缺失', () => {
    expect(coverageListText([])).toBe('未上报');
    expect(coverageListText(['tool_input', 'url'])).toBe('tool_input、url');
  });

  it('清理状态与摘要来源明确区分未上报', () => {
    expect(eventsPurgedLabel(true)).toEqual({ color: 'red', label: '已清理' });
    expect(eventsPurgedLabel(false)).toEqual({
      color: 'default',
      label: '未清理',
    });
    expect(eventsPurgedLabel(null).label).toBe('未上报');
    expect(summarySourceLabel('none')).toBe('无摘要');
    expect(summarySourceLabel('digest')).toBe('确定性摘要');
    expect(summarySourceLabel('model')).toBe('模型摘要');
    expect(summarySourceLabel(null)).toBe('未上报');
  });

  it('未知类型和严重度原样展示，不推断含义', () => {
    expect(memoryKeyKindLabel('deny')).toBe('拒绝/阻断');
    expect(memoryKeyKindLabel('custom_kind')).toBe('custom_kind');
    expect(memoryKeyKindLabel('')).toBe('未上报');
    expect(memorySeverityMeta('high')).toEqual({ color: 'red', label: '高' });
    expect(memorySeverityMeta('custom')).toEqual({
      color: 'default',
      label: 'custom',
    });
    expect(memorySeverityMeta(undefined)).toBeNull();
    expect(memoryStatusLabel('partial')).toBe('部分覆盖');
    expect(memoryStatusLabel('degraded')).toBe('降级');
    expect(memoryStatusLabel('future_status')).toBe('future_status');
  });
});

describe('SessionMemoryCard', () => {
  it('展示覆盖摘要、关键事件、摘要与最近窗口，并明确不是原始证据', async () => {
    await renderMemory();

    await expect.element(page.getByText('会话记忆')).toBeVisible();
    await expect
      .element(page.getByText(/会话记忆与摘要不是原始证据/))
      .toBeVisible();
    await expect.element(page.getByText('部分覆盖')).toBeVisible();
    await expect.element(page.getByText('12 / 42')).toBeVisible();
    await expect.element(page.getByText('无摘要')).toBeVisible();
    await expect.element(page.getByText('tool_input')).toBeVisible();
    await expect.element(page.getByText('recent')).toBeVisible();
    await expect.element(page.getByText('未清理')).toBeVisible();

    await expect.element(page.getByText('拒绝/阻断')).toBeVisible();
    await expect.element(page.getByText('拒绝访问 /etc/shadow')).toBeVisible();
    await expect.element(page.getByText('用户目标')).toBeVisible();
    await expect.element(page.getByText('tool_calls')).toBeVisible();
    await expect.element(page.getByText('7')).toBeVisible();
    await expect.element(page.getByText('PreToolUse')).toBeVisible();
    await expect.element(page.getByText('Bash')).toBeVisible();

    expect(http.request).toHaveBeenCalledWith(
      '/api/v1/runtime/sessions/s-1/memory',
      { method: 'GET' },
    );
    // 会话详情同时加载家族级检测结论；记忆接口仍然只调用一次。
    expect(
      http.request.mock.calls.filter(
        ([url]) => url === '/api/v1/runtime/sessions/s-1/memory',
      ),
    ).toHaveLength(1);
  });

  it('展示模型摘要、claim 和事件证据，不把摘要当原始证据', async () => {
    const summary = memoryWithSummary();
    http.request.mockImplementation(async (url: string) => {
      if (url.includes('/memory/versions')) {
        return {
          items: summary.summary ? [summary.summary] : [],
          next_before: 0,
        };
      }
      return summary;
    });

    await renderMemory();

    await expect.element(page.getByText(/语义摘要/)).toBeVisible();
    await expect.element(page.getByText('模型生成 · 不是原文')).toBeVisible();
    await expect
      .element(page.getByText('模型摘要正文：会话只读取了 /repo 中的文件。'))
      .toBeVisible();
    await expect.element(page.getByText('c1')).toBeVisible();
    await expect.element(page.getByText('evt-claim-1')).toBeVisible();
    await expect
      .element(page.getByText(/结论需回查引用事件和策略执行结果/))
      .toBeVisible();
    await expect.element(page.getByText('摘要版本历史（1）')).toBeVisible();
    expect(http.request).toHaveBeenCalledTimes(2);
  });

  it('在点击加载更早版本时携带 next_before 游标翻页', async () => {
    const base = memoryWithSummary().summary;
    if (!base) throw new Error('summary fixture missing');
    http.request.mockImplementation(async (url: string) => {
      if (url.includes('/memory/versions')) {
        if (url.includes('before_version=2')) {
          return {
            items: [
              {
                ...base,
                version_id: 's-1#v2',
                version: 2,
                summary: '更早版本正文',
              },
            ],
            next_before: 0,
          };
        }
        return {
          items: [{ ...base, version_id: 's-1#v3', version: 3 }],
          next_before: 2,
        };
      }
      return memoryWithSummary();
    });

    await renderMemory();

    await expect.element(page.getByText('摘要版本历史（1+）')).toBeVisible();
    expect(http.request).toHaveBeenCalledWith(
      '/api/v1/runtime/sessions/s-1/memory/versions?limit=20&before_version=0',
      { method: 'GET' },
    );

    await page.getByRole('button', { name: '加载更早版本' }).click();

    await expect
      .poll(
        () =>
          http.request.mock.calls.filter(([url]) =>
            String(url).includes('before_version=2'),
          ).length,
      )
      .toBe(1);
    expect(http.request).toHaveBeenCalledWith(
      '/api/v1/runtime/sessions/s-1/memory/versions?limit=20&before_version=2',
      { method: 'GET' },
    );
    await expect.element(page.getByText('摘要版本历史（2）')).toBeVisible();
    expect(page.getByText('加载更早版本').elements()).toHaveLength(0);
  });

  it('后端声明摘要可用但未返回摘要时明确显示状态不一致', async () => {
    http.request.mockResolvedValue(
      memory({
        coverage: {
          ...memory().coverage,
          summary_available: true,
          summary_source: 'model',
        },
      }),
    );

    await renderMemory();

    await expect.element(page.getByText('摘要状态不一致')).toBeVisible();
    await expect
      .element(page.getByText(/不能当作已完成语义研判/))
      .toBeVisible();
  });

  it('来源事件已清理时明确警示不能作为处置依据', async () => {
    http.request.mockResolvedValue(
      memory({
        coverage: {
          ...memory().coverage,
          events_purged: true,
        },
      }),
    );

    await renderMemory();

    await expect
      .element(page.getByText(/原始事件已被保留策略清理/))
      .toBeVisible();
    expect(page.getByText('已清理').elements().length).toBeGreaterThan(0);
    await expect.element(page.getByText(/不能作为处置依据/)).toBeVisible();
  });

  it('空快照显示尚无会话记忆，仍保留覆盖信息', async () => {
    http.request.mockResolvedValue(emptyMemory());

    await renderMemory();

    await expect
      .element(page.getByText('尚无会话记忆；未记录不代表没有风险。'))
      .toBeVisible();
    await expect.element(page.getByText('0 / 0')).toBeVisible();
  });

  it('加载失败展示错误并允许重试', async () => {
    http.request.mockRejectedValue(new Error('backend down'));

    await renderMemory();

    await expect.element(page.getByText('backend down')).toBeVisible();
    await page.getByRole('button', { name: /重\s*试/ }).click();
    await expect.poll(() => http.request.mock.calls.length).toBe(2);
  });

  it('403 区分为无权限，而不是普通失败', async () => {
    http.request.mockRejectedValue({
      response: { status: 403, data: { message: 'forbidden' } },
    });

    await renderMemory();

    await expect
      .element(page.getByText('无权限查看会话记忆（runtime:judgment_read）。'))
      .toBeVisible();
  });

  it('503 显示服务不可用并允许重试', async () => {
    http.request.mockRejectedValue({
      response: {
        status: 503,
        data: { code: 'session_memory_unavailable', message: 'store down' },
      },
    });

    await renderMemory();

    await expect
      .element(page.getByText('会话记忆暂不可用（503）。请稍后重试。'))
      .toBeVisible();
    await page.getByRole('button', { name: /重\s*试/ }).click();
    await expect.poll(() => http.request.mock.calls.length).toBe(2);
  });

  it('关键事件按需读取原始事件，不预取', async () => {
    await renderMemory();

    expect(runtimeApi.getSessionEvent).not.toHaveBeenCalled();
    const links = page.getByRole('button', { name: '查看事件' }).elements();
    expect(links.length).toBeGreaterThan(0);
    (links[0] as HTMLElement).click();

    await expect
      .poll(() => runtimeApi.getSessionEvent.mock.calls.length)
      .toBe(1);
    expect(runtimeApi.getSessionEvent).toHaveBeenCalledWith('s-1', 'evt-deny');
    await expect.element(page.getByText('事件 ID')).toBeVisible();
  });

  it('缺少 runtime:judgment_read 时页面不渲染记忆区域也不发起请求', async () => {
    state.permissions = ['runtime:read'];
    await render(
      <AntApp>
        <SessionTracePage />
      </AntApp>,
    );

    await expect.element(page.getByText('会话观测占位')).toBeVisible();
    expect(page.getByText('会话记忆').elements()).toHaveLength(0);
    expect(http.request).not.toHaveBeenCalled();
  });

  it('有 runtime:judgment_read 时在会话详情渲染会话记忆并只请求一次', async () => {
    state.permissions = ['runtime:read', 'runtime:judgment_read'];
    await render(
      <AntApp>
        <SessionTracePage />
      </AntApp>,
    );

    await expect.element(page.getByText('会话记忆')).toBeVisible();
    await expect.element(page.getByText('12 / 42')).toBeVisible();
    expect(http.request).toHaveBeenCalledWith(
      '/api/v1/runtime/sessions/s-1/memory',
      { method: 'GET' },
    );
    // 会话详情同时加载家族级检测结论；记忆接口仍然只调用一次。
    expect(
      http.request.mock.calls.filter(
        ([url]) => url === '/api/v1/runtime/sessions/s-1/memory',
      ),
    ).toHaveLength(1);
  });
});
