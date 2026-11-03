import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import { getSessionConversation } from '@/services/axivow/runtime';
import type { ConversationPage } from '@/services/axivow/runtime';
import ConversationView from './index';

// Markdown 渲染器在浏览器测试中简化为纯文本，避免引入第三方解析器。
vi.mock('./AssistantMarkdown', () => ({
  default: ({ text }: { text: string }) => <div>{text}</div>,
}));

vi.mock('@/services/axivow/runtime', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/runtime')>();
  return { ...actual, getSessionConversation: vi.fn() };
});

beforeEach(() => {
  // 默认返回同一游标的空页：内容不足一屏时自动加载只触发一次，不改变按钮可见性。
  vi.mocked(getSessionConversation).mockResolvedValue({
    session_id: 's1',
    items: [],
    next_cursor: 'cursor-2',
  });
});

const pageWithStates: ConversationPage = {
  session_id: 's1',
  next_cursor: 'cursor-2',
  coverage: {
    prompt: 'permission_denied',
    assistant_text: 'partial',
    tool_io: 'observed',
  },
  items: [
    {
      id: 'user:e1',
      kind: 'user_message',
      observed_at: '2026-11-01T08:00:00Z',
      text_state: 'permission_denied',
      event_ids: ['e1'],
    },
    {
      id: 'user:e2',
      kind: 'user_message',
      observed_at: '2026-11-01T08:01:00Z',
      text: '脱敏后的用户消息',
      text_state: 'redacted',
      event_ids: ['e2'],
    },
    {
      id: 'user:e3',
      kind: 'user_message',
      observed_at: '2026-11-01T08:02:00Z',
      text_state: 'not_observed',
      event_ids: ['e3'],
    },
    {
      id: 'user:e4',
      kind: 'user_message',
      observed_at: '2026-11-01T08:03:00Z',
      text: '被截断的用户消息',
      text_state: 'truncated',
      event_ids: ['e4'],
    },
    {
      id: 'assistant:m1',
      kind: 'assistant_message',
      observed_at: '2026-11-01T08:04:00Z',
      text: '## 助手标题\n\n助手正文',
      text_state: 'observed',
      event_ids: ['e5'],
    },
    {
      id: 'tool:t1',
      kind: 'tool_call',
      observed_at: '2026-11-01T08:05:00Z',
      text_state: 'observed',
      event_ids: ['e6'],
      tool: {
        name: 'Bash',
        input_summary: 'ls -la',
        output_summary: 'ok',
        status: 'ok',
      },
    },
  ],
};

describe('ConversationView', () => {
  it('renders coverage, permission hints and every text state', async () => {
    await render(
      <ConversationView
        sessionId="s1"
        page={pageWithStates}
        graphEventIds={new Set(['e1', 'e2'])}
      />,
    );

    await expect.element(page.getByText('覆盖：')).toBeVisible();
    await expect.element(page.getByText('无权限')).toBeVisible();
    await expect.element(page.getByText('部分采集')).toBeVisible();
    await expect.element(page.getByText('结果可能不完整')).toBeVisible();
    await expect
      .element(page.getByText('部分正文已按权限隐藏'))
      .toBeVisible();
    await expect
      .element(page.getByText('已按权限隐藏').first())
      .toBeVisible();
    await expect.element(page.getByText('脱敏后的用户消息')).toBeVisible();
    await expect.element(page.getByText('已脱敏').first()).toBeVisible();
    await expect.element(page.getByText('未采集').first()).toBeVisible();
    await expect.element(page.getByText('被截断的用户消息')).toBeVisible();
    await expect.element(page.getByText('已截断').first()).toBeVisible();
    await expect.element(page.getByText(/## 助手标题/)).toBeVisible();
    await expect.element(page.getByText('Bash')).toBeVisible();
    await expect.element(page.getByText('成功')).toBeVisible();
    await expect
      .element(page.getByRole('button', { name: '加载更多' }))
      .toBeVisible();
  });

  it('shows product-not-collected empty state instead of a blank page', async () => {
    await render(
      <ConversationView
        sessionId="s1"
        page={{
          session_id: 's1',
          items: [],
          coverage: { prompt: 'not_observed' },
        }}
      />,
    );

    await expect
      .element(page.getByText('该产品未采集对话内容'))
      .toBeVisible();
    await expect
      .element(page.getByText('该产品可能未声明消息角色，或尚未采集到用户输入；可查看覆盖、时间线和事件页签。'))
      .toBeVisible();
  });

  it('auto-loads near the bottom without duplicating an in-flight request', async () => {
    const fetchPage = vi.mocked(getSessionConversation);
    fetchPage.mockReset();
    fetchPage.mockResolvedValue({
      session_id: 's1',
      items: [],
      next_cursor: null,
    });
    let resolveNext: (value: ConversationPage) => void = () => {};
    fetchPage.mockImplementationOnce(
      () =>
        new Promise<ConversationPage>((resolve) => {
          resolveNext = resolve;
        }),
    );

    await render(
      <ConversationView
        sessionId="s1"
        page={{
          session_id: 's1',
          next_cursor: 'cursor-2',
          items: [
            {
              id: 'user:e1',
              kind: 'user_message',
              observed_at: '2026-11-01T08:00:00Z',
              text: '第一条消息',
            },
          ],
        }}
      />,
    );

    await vi.waitFor(() => {
      if (fetchPage.mock.calls.length !== 1) {
        throw new Error('等待首次自动加载');
      }
    });
    expect(fetchPage.mock.calls[0][1]).toBe('cursor-2');

    // 在途期间重复触发滚动，不应产生第二次请求。
    const scroller = document.querySelector('.conversation__scroll');
    expect(scroller).toBeInstanceOf(HTMLElement);
    scroller?.dispatchEvent(new Event('scroll'));
    scroller?.dispatchEvent(new Event('scroll'));
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(fetchPage).toHaveBeenCalledTimes(1);

    resolveNext({
      session_id: 's1',
      items: [
        {
          id: 'assistant:m2',
          kind: 'assistant_message',
          observed_at: '2026-11-01T08:01:00Z',
          text: '后续消息',
        },
      ],
      next_cursor: null,
    });

    await expect.element(page.getByText('后续消息')).toBeVisible();
    await expect.element(page.getByText('没有更多对话')).toBeVisible();
  });
});
