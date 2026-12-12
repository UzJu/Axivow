import { App } from 'antd';
import { beforeEach, expect, it, vi } from 'vitest';
import { page, userEvent } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import SensitiveEventsPage from './index';

const api = vi.hoisted(() => ({
  getSensitiveEventSummary: vi.fn(),
  listSensitiveEvents: vi.fn(),
  getCsrfToken: vi.fn(() => ''),
  setCsrfToken: vi.fn(),
}));

vi.mock('@/services/axivow/sensitive-events', () => api);
vi.mock('@/services/ant-design-pro/api', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/ant-design-pro/api')>();
  return { ...actual, ...api };
});

const endpoints = [
  {
    endpoint_id: 'ep1',
    hostname: 'shared-host',
    agent_products: ['claude-code'],
    event_count: 12,
    categories: [
      { value: 'pii.email', count: 8 },
      { value: 'secret.api_key', count: 4 },
    ],
    first_seen: '2026-11-01T09:00:00Z',
    last_seen: '2026-11-01T11:11:47Z',
  },
  {
    endpoint_id: 'ep2',
    hostname: 'shared-host',
    agent_products: ['claude-code', 'cursor'],
    event_count: 9,
    categories: [{ value: 'pii.email', count: 6 }],
    first_seen: '2026-11-01T08:00:00Z',
    last_seen: '2026-11-01T10:00:00Z',
  },
  ...Array.from({ length: 10 }, (_, index) => ({
    endpoint_id: `ep${index + 3}`,
    hostname: `host-${index + 3}`,
    agent_products: ['cursor'],
    event_count: 8 - index,
    categories: [{ value: 'pii.email', count: 1 }],
    first_seen: '2026-11-01T07:00:00Z',
    last_seen: '2026-11-01T09:00:00Z',
  })),
];

const summary = {
  total: 25,
  endpoint_count: endpoints.length,
  unassigned_count: 4,
  endpoint_limit: 10,
  endpoint_offset: 0,
  categories: [
    { value: 'pii.email', count: 18 },
    { value: 'secret.api_key', count: 11 },
    { value: 'credential.password', count: 2 },
  ],
  endpoints: endpoints.slice(0, 10),
};

type SummaryParams = {
  endpoint_id?: string;
  agent_product?: string;
  category?: string;
  event?: string;
  endpoint_page?: number;
  endpoint_page_size?: number;
};

function summaryFor(params: SummaryParams = {}) {
  const size = params.endpoint_page_size ?? 50;
  const pageNumber = params.endpoint_page ?? 1;
  return {
    ...summary,
    endpoints: endpoints.slice((pageNumber - 1) * size, pageNumber * size),
    endpoint_limit: size,
    endpoint_offset: (pageNumber - 1) * size,
  };
}

const events = [
  {
    event_id: 'e1',
    endpoint_id: 'ep1',
    hostname: 'shared-host',
    agent_product: 'claude-code',
    user_id: 'alice',
    session_id: 's1',
    native_event_name: 'ModsPromptSubmit',
    categories: ['pii.email', 'secret.api_key'],
    detections: [
      {
        category: 'pii.email',
        field: 'prompt',
        count: 2,
        spans: [
          { start: 12, end: 24 },
          { start: 30, end: 42 },
        ],
      },
      { category: 'secret.api_key', field: 'tool_input.command', count: 1 },
    ],
    excerpts: [{ field: 'prompt', text: '联系 [已脱敏:pii.email] 并检查密钥' }],
    scrubbed: true,
    applied: false,
    observed_at: '2026-11-01T11:11:47Z',
    asset_id: 'asset-1',
    tool_name: 'Bash',
    tool_input_skill: 'review',
  },
  {
    event_id: 'e2',
    endpoint_id: 'ep1',
    hostname: 'shared-host',
    agent_product: 'claude-code',
    user_id: '',
    session_id: 's1',
    native_event_name: 'ModsPromptAttachment',
    categories: ['pii.email'],
    detections: [
      { category: 'pii.email', field: 'prompt.attachment', count: 1 },
    ],
    excerpts: [],
    scrubbed: true,
    applied: true,
    observed_at: '2026-11-01T11:01:47Z',
  },
  {
    event_id: 'e3',
    endpoint_id: '',
    hostname: '',
    agent_product: 'gateway',
    user_id: '',
    session_id: '',
    native_event_name: 'UserPromptSubmit',
    categories: ['credential.password'],
    detections: [],
    excerpts: [],
    scrubbed: false,
    applied: false,
    observed_at: '2026-11-01T10:51:47Z',
  },
];

const eventPage = {
  items: events,
  total: 25,
  limit: 20,
  offset: 0,
  facets: {
    categories: [
      { value: 'pii.email', count: 18 },
      { value: 'secret.api_key', count: 11 },
      { value: 'credential.password', count: 2 },
    ],
    actions: [],
    events: [
      { value: 'ModsPromptSubmit', count: 10 },
      { value: 'ModsPromptAttachment', count: 6 },
      { value: 'UserPromptSubmit', count: 4 },
    ],
  },
};

beforeEach(() => {
  api.getSensitiveEventSummary.mockReset();
  api.listSensitiveEvents.mockReset();
  api.getSensitiveEventSummary.mockImplementation(
    async (params: SummaryParams = {}) => {
      if (params.endpoint_id) {
        const group = endpoints.find(
          (item) => item.endpoint_id === params.endpoint_id,
        );
        return {
          ...summaryFor(params),
          total: group?.event_count ?? 0,
          endpoint_count: group ? 1 : 0,
          unassigned_count: 0,
          categories: group?.categories ?? [],
          endpoints: group ? [group] : [],
        };
      }
      if (params.category) {
        return {
          ...summaryFor(params),
          total:
            summary.categories.find((item) => item.value === params.category)
              ?.count ?? 0,
          categories: summary.categories.filter(
            (item) => item.value === params.category,
          ),
        };
      }
      return summaryFor(params);
    },
  );
  api.listSensitiveEvents.mockImplementation(
    async (params: { event?: string } = {}) => {
      if (params.event) {
        // 模拟服务端按事件筛选后的 facets 可能不再包含选中值；
        // 选项来自不含 event 筛选的 scope 响应，因此仍应保持可见。
        return { ...eventPage, facets: { ...eventPage.facets, events: [] } };
      }
      return eventPage;
    },
  );
});

it('默认展示事件列表、脱敏摘要与未归属终端', async () => {
  await render(
    <App>
      <SensitiveEventsPage />
    </App>,
  );

  await expect.element(page.getByText('提示词提交（Mods）')).toBeVisible();
  await expect
    .element(page.getByText('ModsPromptSubmit', { exact: true }))
    .toBeVisible();
  await expect.element(page.getByText(/仅上报命中位置/)).toBeVisible();
  await expect.element(page.getByText(/未归属终端/)).toBeVisible();
  await expect.element(page.getByText(/共 25 条事件/).first()).toBeVisible();
});

it('按敏感分类快捷筛选，无需先选择终端', async () => {
  await render(
    <App>
      <SensitiveEventsPage />
    </App>,
  );

  await page.getByRole('checkbox', { name: /API 密钥/ }).click();

  await expect
    .poll(() => api.listSensitiveEvents.mock.calls.at(-1)?.[0]?.category)
    .toBe('secret.api_key');
  await expect
    .poll(() =>
      api.getSensitiveEventSummary.mock.calls.some(
        ([params]) => params?.category === 'secret.api_key',
      ),
    )
    .toBe(true);
  await expect.element(page.getByText(/分类：API 密钥/)).toBeVisible();
});

it('终端汇总区分同名终端，并可带着筛选跳到事件列表', async () => {
  await render(
    <App>
      <SensitiveEventsPage />
    </App>,
  );

  await page.getByRole('checkbox', { name: /API 密钥/ }).click();
  await expect
    .poll(() => api.listSensitiveEvents.mock.calls.at(-1)?.[0]?.category)
    .toBe('secret.api_key');

  await page.getByRole('tab', { name: '终端汇总' }).click();
  const endpointPanel = page.getByRole('tabpanel', { name: '终端汇总' });
  await expect.element(endpointPanel.getByText(/ID ep1/).first()).toBeVisible();
  await expect.element(endpointPanel.getByText(/ID ep2/).first()).toBeVisible();

  await endpointPanel.getByRole('button', { name: '查看事件' }).first().click();

  await expect
    .poll(() => {
      const params = api.listSensitiveEvents.mock.calls.at(-1)?.[0];
      return `${params?.category}/${params?.endpoint_id}`;
    })
    .toBe('secret.api_key/ep1');
  await expect.element(page.getByText(/终端：shared-host · ep1/)).toBeVisible();
  await expect.element(page.getByText(/分类：API 密钥/)).toBeVisible();
  await expect
    .element(page.getByRole('tab', { name: '事件列表' }))
    .toHaveAttribute('aria-selected', 'true');
});

it('事件列表翻页沿用当前筛选', async () => {
  await render(
    <App>
      <SensitiveEventsPage />
    </App>,
  );

  await page.getByTitle('2').click();

  await expect
    .poll(() => api.listSensitiveEvents.mock.calls.at(-1)?.[0]?.page)
    .toBe(2);
});

it('汇总查询失败时仍保留事件列表', async () => {
  api.getSensitiveEventSummary.mockRejectedValue(new Error('汇总服务不可用'));

  await render(
    <App>
      <SensitiveEventsPage />
    </App>,
  );

  await expect.element(page.getByText(/筛选汇总查询失败/)).toBeVisible();
  await expect.element(page.getByText('提示词提交（Mods）')).toBeVisible();
});

it('没有匹配结果时展示空状态', async () => {
  api.getSensitiveEventSummary.mockResolvedValue({
    total: 0,
    endpoint_count: 0,
    unassigned_count: 0,
    endpoint_limit: 10,
    endpoint_offset: 0,
    categories: [],
    endpoints: [],
  });
  api.listSensitiveEvents.mockResolvedValue({
    items: [],
    total: 0,
    limit: 20,
    offset: 0,
    facets: { categories: [], actions: [], events: [] },
  });

  await render(
    <App>
      <SensitiveEventsPage />
    </App>,
  );

  await expect
    .element(page.getByText('没有符合筛选条件的敏感事件'))
    .toBeVisible();
  await expect.element(page.getByText(/共 0 条事件/).first()).toBeVisible();
});

it('从事件列表打开证据抽屉，关闭后返回原列表', async () => {
  await render(
    <App>
      <SensitiveEventsPage />
    </App>,
  );

  await page.getByRole('button', { name: '查看证据' }).first().click();

  await expect.element(page.getByText('命中证据')).toBeVisible();
  await expect.element(page.getByText('采集来源')).toBeVisible();
  await expect
    .element(page.getByText('策略动作与执行结果', { exact: true }))
    .toBeVisible();
  await expect.element(page.getByText(/仅检测，未执行改写/)).toBeVisible();
  await expect
    .element(page.getByText('事件元数据', { exact: true }))
    .toBeVisible();
  await expect
    .element(page.getByText('原生事件', { exact: true }))
    .toBeVisible();
  await expect
    .element(page.getByText('事件 ID', { exact: true }))
    .toBeVisible();
  await expect
    .element(page.getByText('关联资产', { exact: true }))
    .toBeVisible();
  await expect.element(page.getByText('工具', { exact: true })).toBeVisible();
  await expect.element(page.getByText('Skill', { exact: true })).toBeVisible();
  await expect
    .element(page.getByRole('link', { name: /查看关联会话/ }))
    .toHaveAttribute('href', '/runtime/sessions/s1?event=e1');

  await page.getByRole('button', { name: /close/i }).click();
  await expect.element(page.getByText('提示词提交（Mods）')).toBeVisible();
});

it('按 Agent 产品筛选时携带 agent_product', async () => {
  await render(
    <App>
      <SensitiveEventsPage />
    </App>,
  );

  // 筛选区下拉顺序：终端、Agent、事件类型。
  await page.getByRole('combobox').nth(1).click();
  await userEvent.keyboard('claude');
  await userEvent.keyboard('{Enter}');

  await expect
    .poll(
      () => api.getSensitiveEventSummary.mock.calls.at(-1)?.[0]?.agent_product,
    )
    .toBe('claude-code');
  await expect
    .poll(() => api.listSensitiveEvents.mock.calls.at(-1)?.[0]?.agent_product)
    .toBe('claude-code');
  await expect.element(page.getByText('Agent：claude-code')).toBeVisible();
});

it('事件类型筛选发送 event，选中项在选择器中仍可见', async () => {
  await render(
    <App>
      <SensitiveEventsPage />
    </App>,
  );

  await page.getByRole('combobox').nth(2).click();
  await userEvent.keyboard('ModsPromptSubmit');
  await userEvent.keyboard('{Enter}');

  await expect
    .poll(() => api.listSensitiveEvents.mock.calls.at(-1)?.[0]?.event)
    .toBe('ModsPromptSubmit');
  await expect
    .element(page.getByText('事件类型：提示词提交（Mods）'))
    .toBeVisible();

  // 带 event 的列表响应不再包含该 facet；选项来自不含 event 的 scope，仍应保留。
  // antd 6 的可见下拉项不暴露 role=option，无障碍镜像列表随 options 同步渲染。
  await page.getByRole('combobox').nth(2).click();
  const retainedOption = page.getByRole('option', {
    name: '提示词提交（Mods）',
    exact: true,
  });
  await expect.poll(() => retainedOption.length).toBe(1);
  await expect.element(retainedOption).toHaveAttribute('aria-selected', 'true');
});

it('终端汇总服务端翻页发送 endpoint_page', async () => {
  await render(
    <App>
      <SensitiveEventsPage />
    </App>,
  );

  await page.getByRole('tab', { name: '终端汇总' }).click();
  const endpointPanel = page.getByRole('tabpanel', { name: '终端汇总' });
  await expect.element(endpointPanel.getByText(/ID ep1/).first()).toBeVisible();
  await expect.element(endpointPanel.getByText('共 12 个终端')).toBeVisible();

  await endpointPanel.getByTitle('2').click();

  await expect
    .poll(
      () => api.getSensitiveEventSummary.mock.calls.at(-1)?.[0]?.endpoint_page,
    )
    .toBe(2);
});

it('证据抽屉显示用户身份与命中字符偏移', async () => {
  await render(
    <App>
      <SensitiveEventsPage />
    </App>,
  );

  await page.getByRole('button', { name: '查看证据' }).first().click();

  await expect.element(page.getByText('用户')).toBeVisible();
  await expect.element(page.getByText('alice')).toBeVisible();
  await expect.element(page.getByText('字符 12–24、30–42')).toBeVisible();
  await expect
    .element(page.getByText('仅字段名', { exact: true }))
    .toBeVisible();

  await page.getByRole('button', { name: /close/i }).click();

  await page.getByRole('button', { name: '查看证据' }).nth(1).click();
  await expect.element(page.getByText('事件未上报用户身份')).toBeVisible();
});
