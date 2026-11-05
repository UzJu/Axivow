import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import type { AlertConversationPage } from '@/services/axivow/runtime';
import { getAlertConversation } from '@/services/axivow/runtime';
import AlertConversation from './alert-conversation';

// Markdown 渲染器在浏览器测试中简化为纯文本，避免引入第三方解析器。
vi.mock('@/components/SessionTrace/Conversation/AssistantMarkdown', () => ({
  default: ({ text }: { text: string }) => <div>{text}</div>,
}));

vi.mock('@/services/axivow/runtime', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/runtime')>();
  return { ...actual, getAlertConversation: vi.fn() };
});

function alert(scope: RuntimeAlert['scope'] = {}): RuntimeAlert {
  return {
    alert_id: 'alert-1',
    protection_id: 'prot-1',
    rule_id: 'rule-1',
    severity: 'high',
    status: 'open',
    count: 1,
    first_seen: '2026-11-01T00:00:00Z',
    last_seen: '2026-11-01T00:10:00Z',
    evidence_event_ids: ['evt-a'],
    effect_status: 'enforced',
    scope: {
      endpoint_id: 'ep-1',
      runtime_session_id: 'runtime-s-1',
      ...scope,
    },
  };
}

function conversationPage(
  overrides: Partial<AlertConversationPage> = {},
): AlertConversationPage {
  return {
    alert_id: 'alert-1',
    session_id: 'runtime-s-1',
    next_cursor: '',
    has_more: false,
    coverage: {
      prompt: 'observed',
      assistant_text: 'observed',
      tool_io: 'observed',
    },
    body_access: 'full',
    items: [
      {
        id: 'user:e1',
        kind: 'user_message',
        observed_at: '2026-11-01T08:00:00Z',
        text: '请检查这个仓库',
        text_state: 'observed',
      },
      {
        id: 'assistant:e2',
        kind: 'assistant_message',
        observed_at: '2026-11-01T08:01:00Z',
        text: '我会先查看目录结构',
        text_state: 'observed',
      },
      {
        id: 'tool:e3',
        kind: 'tool_call',
        observed_at: '2026-11-01T08:02:00Z',
        text_state: 'observed',
        tool: {
          name: 'Bash',
          input_summary: 'ls -la',
          output_summary: 'ok',
          status: 'ok',
        },
      },
    ],
    ...overrides,
  };
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(getAlertConversation).mockResolvedValue(conversationPage());
});

describe('AlertConversation', () => {
  it('loads the conversation through the alert endpoint', async () => {
    await render(<AlertConversation alert={alert()} />);

    await expect.element(page.getByText('请检查这个仓库')).toBeVisible();
    await expect.element(page.getByText('我会先查看目录结构')).toBeVisible();
    await expect.element(page.getByText('工具调用').first()).toBeVisible();
    await expect.element(page.getByText('Bash')).toBeVisible();
    await expect.element(page.getByText('成功')).toBeVisible();
    expect(getAlertConversation).toHaveBeenCalledWith('alert-1', undefined);
  });

  it('reports merged internal session fragments', async () => {
    vi.mocked(getAlertConversation).mockResolvedValue(
      conversationPage({
        session_ids: ['runtime-s-1', 'runtime-s-2', 'runtime-s-3'],
        merged_fragments: 3,
      }),
    );

    await render(<AlertConversation alert={alert()} />);

    await expect
      .element(page.getByText('已合并 3 个内部会话片段'))
      .toBeVisible();
  });

  it('renders the backend empty state instead of implying safety', async () => {
    vi.mocked(getAlertConversation).mockResolvedValue(
      conversationPage({
        items: [],
        coverage: { prompt: 'not_observed' },
        empty_state: {
          state: 'no_events',
          message: '该告警关联的会话尚无可见事件',
        },
      }),
    );

    await render(<AlertConversation alert={alert()} />);

    await expect
      .element(page.getByText('该告警关联的会话尚无可见事件'))
      .toBeVisible();
    await expect.element(page.getByText('该产品未采集对话内容')).toBeVisible();
    expect(document.body.textContent).not.toContain('无风险');
  });

  it('explains restricted bodies when body_access is permission_denied', async () => {
    vi.mocked(getAlertConversation).mockResolvedValue(
      conversationPage({
        body_access: 'permission_denied',
        coverage: {
          prompt: 'permission_denied',
          assistant_text: 'permission_denied',
        },
        items: [
          {
            id: 'user:e1',
            kind: 'user_message',
            observed_at: '2026-11-01T08:00:00Z',
            text_state: 'permission_denied',
          },
        ],
      }),
    );

    await render(<AlertConversation alert={alert()} />);

    await expect.element(page.getByText(/会话正文受权限限制/)).toBeVisible();
    await expect.element(page.getByText('部分正文已按权限隐藏')).toBeVisible();
    await expect.element(page.getByText('已按权限隐藏').first()).toBeVisible();
  });

  it('warns when has_more is set without a resumable cursor', async () => {
    vi.mocked(getAlertConversation).mockResolvedValue(
      conversationPage({
        next_cursor: '',
        has_more: true,
        truncated: true,
        items: [
          {
            id: 'user:e1',
            kind: 'user_message',
            observed_at: '2026-11-01T08:00:00Z',
            text: '窗口内首个回合',
            text_state: 'observed',
          },
        ],
      }),
    );

    await render(<AlertConversation alert={alert()} />);

    await expect
      .element(page.getByText('当前事件窗口已截断，无法继续分页'))
      .toBeVisible();
  });

  it('loads the next cursor page and appends items', async () => {
    const fetchPage = vi.mocked(getAlertConversation);
    fetchPage.mockReset();
    fetchPage
      .mockResolvedValueOnce(
        conversationPage({
          next_cursor: 'cursor-2',
          has_more: true,
          items: [
            {
              id: 'user:e1',
              kind: 'user_message',
              observed_at: '2026-11-01T08:00:00Z',
              text: '第一页用户消息',
              text_state: 'observed',
            },
          ],
        }),
      )
      .mockResolvedValueOnce(
        conversationPage({
          next_cursor: '',
          has_more: false,
          items: [
            {
              id: 'assistant:e2',
              kind: 'assistant_message',
              observed_at: '2026-11-01T08:01:00Z',
              text: '第二页助手消息',
              text_state: 'observed',
            },
          ],
        }),
      );

    await render(<AlertConversation alert={alert()} />);

    await expect.element(page.getByText('第一页用户消息')).toBeVisible();
    // 内容不足一屏会自动续载；验证告警接口收到游标且结果追加。
    await vi.waitFor(() => {
      if (fetchPage.mock.calls.length < 2) {
        throw new Error('等待自动加载下一页');
      }
    });
    expect(fetchPage.mock.calls[0]).toEqual(['alert-1', undefined]);
    expect(fetchPage.mock.calls[1]).toEqual(['alert-1', 'cursor-2']);
    await expect.element(page.getByText('第二页助手消息')).toBeVisible();
    await expect.element(page.getByText('没有更多对话')).toBeVisible();
  });

  it('does not request a conversation when the alert has no internal session id', async () => {
    await render(
      <AlertConversation alert={alert({ runtime_session_id: undefined })} />,
    );

    await expect
      .element(page.getByText('未关联内部会话 ID，无法加载对话'))
      .toBeVisible();
    await expect
      .element(
        page.getByText(
          '告警作用域只有产品原生会话 ID 时，后端无法定位会话事件。未采集到对话正文不代表没有风险，可结合证据事件与会话 trace 继续调查。',
        ),
      )
      .toBeVisible();
    expect(getAlertConversation).not.toHaveBeenCalled();
  });
});
