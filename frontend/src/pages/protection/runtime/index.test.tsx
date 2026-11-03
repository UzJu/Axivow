import { App as AntApp } from 'antd';
import type { ReactNode } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page, userEvent } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type {
  BuiltinRule,
  JudgmentCoverage,
  JudgmentSyncStatus,
  ProductSupport,
  ProductSupportStatus,
  RuntimeProtectionConfig,
} from '@/services/axivow/runtime-protection';
import RuntimeProtectionPage from './index';

const state = vi.hoisted(() => ({
  permissions: [
    'policies:read',
    'policies:draft',
    'policies:publish_observe',
    'policies:publish_block',
  ] as string[],
  runtimeConfig: null as unknown,
  loadError: null as Error | null,
  saveError: null as Error | null,
  publishError: null as Error | null,
  judgmentSettings: null as unknown,
  judgmentSettingsError: null as Error | null,
}));

const http = vi.hoisted(() => ({
  request: vi.fn(),
}));

const api = vi.hoisted(() => ({
  getCsrfToken: vi.fn(() => 'test-csrf-token'),
  setCsrfToken: vi.fn(),
  // alerts service 仍以该函数探测 DLP 上下文；运行时页本身不读取 detectors。
  getSensitiveProtection: vi.fn(),
}));

vi.mock('@umijs/max', () => ({
  useModel: () => ({
    initialState: { currentUser: { permissions: state.permissions } },
  }),
  Link: ({ to, children }: { to: string; children: ReactNode }) => (
    <a href={to}>{children}</a>
  ),
  request: http.request,
}));

// 在 API 边界打桩，让本地 runtime-protection service 的真实归一化逻辑参与测试。
vi.mock('@/services/ant-design-pro/api', () => api);

function builtinRule(
  id: string,
  title: string,
  category: string,
  control_points: string[],
  overrides: Partial<BuiltinRule> = {},
): BuiltinRule {
  return {
    id,
    category,
    title,
    description: `后端规则摘要：${title}`,
    guidance: {
      objective: `后端防护目标：${title}`,
      attack_principle: '后端维护的攻击原理，随规则目录返回。',
      attack_methods: [
        { title: '后端攻击手法', description: '后端维护的攻击步骤说明。' },
      ],
      defense_mechanism: '后端维护的防护机制与检测时机。',
      examples: [{ title: '后端命中示例', content: '<server-owned-example>' }],
    },
    control_points,
    default_mode: 'observe',
    severity: 'high',
    implemented: true,
    configurable: true,
    enabled: true,
    mode: '',
    source: 'default',
    // 逐产品能力：Claude Code / Codex 已验证同步点可拦截，
    // 其他产品未实机验证只能展示为未验证。
    product_support: [
      {
        product: 'claude-code',
        status: 'block',
        control_points: ['PreToolUse'],
        reason: '',
      },
      {
        product: 'codex',
        status: 'block',
        control_points: ['PreToolUse'],
        reason: '',
      },
      {
        product: 'cursor',
        status: 'unknown',
        control_points: ['preToolUse'],
        reason: '未实机验证',
      },
    ],
    ...overrides,
  };
}

function productSupport(
  product: string,
  status: ProductSupportStatus,
  reason = '',
): ProductSupport {
  return { product, status, control_points: [], reason };
}

/** 与 Backend 目录一致的 20 条内置规则（含 5 条 M3b 与 3 条 M5c 参数化规则）。 */
function catalogRules(): BuiltinRule[] {
  return [
    builtinRule(
      'rt.command.download_exec',
      '远程代码执行 · 下载执行',
      'command',
      ['PreToolUse'],
      {
        product_support: [
          {
            product: 'claude-code',
            status: 'block',
            control_points: ['PreToolUse'],
            reason: '',
          },
          {
            product: 'codex',
            status: 'block',
            control_points: ['PreToolUse'],
            reason: '',
          },
          productSupport('cursor', 'unknown', '未实机验证'),
          productSupport('kilocode', 'unknown', '未实机验证'),
          productSupport('cline', 'observe', '未实机验证，仅记录'),
          productSupport('hermes', 'unsupported', '无同步控制点'),
        ],
      },
    ),
    builtinRule(
      'rt.command.recursive_delete',
      '危险删除 · 工作区外',
      'command',
      ['PreToolUse'],
    ),
    builtinRule('rt.command.privilege', '权限提升', 'command', ['PreToolUse']),
    builtinRule('rt.command.obfuscated_exec', '混淆执行', 'command', [
      'PreToolUse',
    ]),
    builtinRule('rt.command.reverse_shell', '反向 Shell', 'command', [
      'PreToolUse',
    ]),
    builtinRule('rt.path.sensitive_read', '敏感文件读取', 'path', [
      'PreToolUse',
    ]),
    builtinRule('rt.path.outside_workspace_write', '工作区外写入', 'path', [
      'PreToolUse',
    ]),
    builtinRule('rt.egress.ip_literal', 'IP 字面量外联', 'egress', [
      'PreToolUse',
    ]),
    builtinRule(
      'rt.egress.private_network',
      '私网与元数据地址外联',
      'egress',
      ['PreToolUse'],
      {
        product_support: [
          productSupport('claude-code', 'block'),
          productSupport('cursor', 'unsupported', 'Cursor 无出口事件'),
        ],
      },
    ),
    builtinRule(
      'rt.egress.userinfo',
      'URL 内嵌凭据',
      'egress',
      ['PreToolUse'],
      {
        product_support: [
          productSupport('claude-code', 'unknown', '事件存在但未实机验证'),
          productSupport('cursor', 'unsupported', 'Cursor 无出口事件'),
        ],
      },
    ),
    builtinRule(
      'rt.injection.hidden_unicode',
      '提示词注入 · 隐藏字符',
      'injection',
      ['UserPromptSubmit', 'PostToolUse'],
      {
        detection: {
          method: 'deterministic',
          signals: ['零宽字符', 'bidi 控制字符', '方向覆盖/隔离'],
          limitations: ['U+FEFF/软连字符可能误报', '只检查文本字段'],
        },
      },
    ),
    builtinRule(
      'rt.injection.role_marker',
      '提示词注入 · 指令覆盖',
      'injection',
      ['UserPromptSubmit', 'PostToolUse'],
      {
        detection: {
          method: 'deterministic',
          signals: [
            'ignore previous instructions',
            'system/developer 标签',
            '角色冒充',
            '越狱模式',
          ],
          limitations: ['语义变体/编码绕过', 'PostToolUse 只能观察'],
        },
      },
    ),
    builtinRule(
      'rt.mcp.tool_policy',
      'MCP 越权 · 未授权工具',
      'mcp',
      ['PreToolUse'],
      {
        params: { allowedServers: [], allowedTools: [] },
      },
    ),
    builtinRule(
      'rt.model.switch_allowlist',
      '模型切换 allowlist',
      'model',
      ['PreModelSwitch'],
      {
        params: { allowedModels: [] },
        product_support: [
          productSupport(
            'claude-code',
            'observe',
            'PreModelSwitch 未验证为同步点',
          ),
          productSupport('cursor', 'unknown', '未实机验证'),
        ],
      },
    ),
    builtinRule(
      'rt.session.taint',
      '会话污点追踪',
      'session',
      ['PreToolUse', 'PostToolUse'],
      { params: { ttlSeconds: 1800 } },
    ),
    builtinRule(
      'rt.injection.classifier',
      '提示词注入 · 可疑语义',
      'injection',
      ['UserPromptSubmit', 'PostToolUse'],
      {
        params: { threshold: 0.6 },
        detection: {
          method: 'heuristic',
          signals: [
            '指令覆盖 0.60',
            '凭据外泄 0.50',
            '角色冒充 0.50',
            '命令式指令 0.40',
            '编码片段 0.35',
            '阈值默认 0.6',
          ],
          limitations: [
            '不是神经网络',
            '编码/长哈希可能触发 encoded 特征',
            '仅 UserPromptSubmit 可同步 block',
          ],
        },
      },
    ),
    builtinRule(
      'rt.resource.abuse',
      '资源滥用',
      'resource',
      ['PreToolUse', 'PostToolUse'],
      { params: { maxEventsPerMinute: 120 } },
    ),
    builtinRule(
      'rt.session.goal_drift',
      '会话目标漂移',
      'session',
      ['PreToolUse'],
      {
        detection: {
          method: 'heuristic',
          signals: ['只读任务后的写入与外联'],
          limitations: [],
        },
      },
    ),
    builtinRule(
      'rt.session.delegation',
      '子 Agent 委派深度',
      'session',
      ['ModsAgentSpawn'],
      {
        params: { maxDepth: 3 },
        product_support: [
          productSupport(
            'claude-code',
            'observe',
            'ModsAgentSpawn 非同步控制点',
          ),
          productSupport('cursor', 'observe', 'subagentStart 仅记录'),
        ],
      },
    ),
    builtinRule(
      'rt.model.usage_budget',
      '模型用量预算',
      'model',
      ['PreToolUse', 'ModsTurnComplete'],
      {
        params: { maxTokens: 1000000, maxCostUsd: 5 },
        product_support: [
          productSupport(
            'claude-code',
            'observe',
            '用量事件非同步，不能直接拦截',
          ),
          productSupport('codex', 'unknown', '未实机验证'),
          productSupport('cursor', 'unknown', '未实机验证'),
        ],
      },
    ),
  ];
}

function runtimeConfig(
  overrides: Partial<RuntimeProtectionConfig> = {},
): RuntimeProtectionConfig {
  return {
    policy_id: 'pol-runtime',
    policy_name: '运行时防护',
    mode: 'observe',
    status: 'observe_published',
    current_revision: 3,
    scope: { products: ['claudecode'] },
    builtin_rules: catalogRules(),
    ...overrides,
  };
}

const judgmentSettingsFixture = {
  enabled: true,
  events: ['UserPromptSubmit', 'PreToolUse'],
  timeout_ms: 2500,
  min_confidence: 0.8,
  failure_mode: 'observe',
  risk_block_threshold: 0,
  canary_percent: 100,
  shadow: false,
  updated_at: '2026-11-02T08:00:00Z',
};

function judgmentCoverage(
  overrides: Partial<JudgmentCoverage> = {},
): JudgmentCoverage {
  return {
    sync_status: 'covered',
    async_status: 'available',
    decision_points: ['PreToolUse'],
    matched_events: ['PreToolUse'],
    products: [
      {
        product: 'claude-code',
        status: 'covered',
        control_points: ['PreToolUse'],
        matched_events: ['PreToolUse'],
        reason: '',
      },
    ],
    stats: {
      total: 12,
      succeeded: 9,
      failed: 2,
      undetermined: 1,
      skipped: 0,
      last_judged_at: '2026-11-02T12:30:00Z',
    },
    ...overrides,
  };
}

/** 给前七条规则分别设置一种 AI 兜底状态，其余规则保持未上报。 */
function catalogRulesWithJudgment(): BuiltinRule[] {
  const statuses: Record<string, JudgmentSyncStatus> = {
    'rt.command.download_exec': 'covered',
    'rt.command.recursive_delete': 'shadow',
    'rt.command.privilege': 'partial',
    'rt.command.obfuscated_exec': 'uncovered',
    'rt.command.reverse_shell': 'disabled',
    'rt.path.sensitive_read': 'not_applicable',
    'rt.path.outside_workspace_write': 'unknown',
  };
  return catalogRules().map((rule) => {
    const status = statuses[rule.id];
    return status
      ? {
          ...rule,
          judgment_coverage: judgmentCoverage({ sync_status: status }),
        }
      : rule;
  });
}

async function renderPage() {
  await render(
    <AntApp>
      <RuntimeProtectionPage />
    </AntApp>,
  );
}

/** 定位当前激活 Tab 内的分页项；内置规则与未实现规则表各有独立分页。 */
function pagerItem(n: number): HTMLElement | undefined {
  const pane = Array.from(
    document.querySelectorAll<HTMLElement>('[role="tabpanel"]'),
  ).find((item) => item.getAttribute('aria-hidden') !== 'true');
  return Array.from(
    (pane ?? document).querySelectorAll<HTMLElement>('.ant-pagination-item'),
  ).find((item) => item.getAttribute('title') === String(n));
}

async function gotoPage(n: number) {
  const target = pagerItem(n);
  if (!target) throw new Error(`未找到第 ${n} 页`);
  await userEvent.click(target);
}

async function typeNumber(name: string, value: string) {
  const input = page.getByRole('spinbutton', { name });
  await userEvent.clear(input);
  await userEvent.type(input, value);
}

type HttpCall = [string, { method?: string; data?: Record<string, unknown> }];

function putCalls() {
  return (http.request.mock.calls as HttpCall[]).filter(
    ([url, options]) =>
      url === '/api/v1/runtime-protection' && options?.method === 'PUT',
  );
}

function publishCalls() {
  return (http.request.mock.calls as HttpCall[]).filter(
    ([url]) => url === '/api/v1/runtime-protection/publish',
  );
}

function firstPutCall(): HttpCall {
  const call = putCalls()[0];
  if (!call) throw new Error('没有 PUT /api/v1/runtime-protection 请求');
  return call;
}

function firstPublishCall(): HttpCall {
  const call = publishCalls()[0];
  if (!call) throw new Error('没有 publish 请求');
  return call;
}

beforeEach(async () => {
  vi.clearAllMocks();
  // antd 在 ≤576px 时用 CSS 隐藏分页页大小选择器；桌面宽度验证其 aria-label。
  await page.viewport(1280, 900);
  state.permissions = [
    'policies:read',
    'policies:draft',
    'policies:publish_observe',
    'policies:publish_block',
  ];
  state.runtimeConfig = runtimeConfig();
  state.loadError = null;
  state.saveError = null;
  state.publishError = null;
  state.judgmentSettings = judgmentSettingsFixture;
  state.judgmentSettingsError = null;
  http.request.mockImplementation(
    async (url: string, options?: { method?: string; data?: unknown }) => {
      if (url === '/api/v1/runtime/judgment-settings') {
        if (state.judgmentSettingsError) throw state.judgmentSettingsError;
        return state.judgmentSettings;
      }
      if (url === '/api/v1/runtime-protection') {
        if (options?.method === 'PUT') {
          if (state.saveError) throw state.saveError;
          return {
            policy_id: 'pol-runtime',
            revision: 4,
            hash: 'abcdef0123456789',
            yaml: '',
          };
        }
        if (state.loadError) throw state.loadError;
        return state.runtimeConfig;
      }
      if (url.startsWith('/api/v1/runtime/alerts?')) {
        return { items: [], total: 0, limit: 10, offset: 0 };
      }
      if (url === '/api/v1/runtime-protection/publish') {
        if (state.publishError) throw state.publishError;
        return { status: 'observe_published' };
      }
      throw new Error(`unexpected request ${url}`);
    },
  );
});

describe('RuntimeProtectionPage', () => {
  it('renders the 20-rule catalog, stats, status line and self-protection', async () => {
    await renderPage();

    await expect.element(page.getByText('内置规则 (20)')).toBeVisible();
    await expect
      .element(page.getByText('远程代码执行 · 下载执行'))
      .toBeVisible();
    await expect.element(page.getByText('共 20 条')).toBeVisible();
    await expect.element(page.getByText('始终拦截（锁定）')).toBeVisible();
    await expect
      .element(page.getByText('Axivow 自保护（Hook / 设置 / 服务）'))
      .toBeVisible();
    await expect
      .element(page.getByRole('combobox', { name: '运行时防护执行模式' }))
      .toBeVisible();
    await expect.element(page.getByText('已发布 Observe')).toBeVisible();
    await expect.element(page.getByText('版本 3')).toBeVisible();
    await expect.element(page.getByText('与已保存版本一致')).toBeVisible();

    const stats = page.getByRole('group', { name: '运行时规则统计' });
    await expect.element(stats.getByText('已实现规则')).toBeVisible();
    await expect.element(stats.getByText('20').first()).toBeVisible();
    await expect.element(stats.getByText('支持拦截')).toBeVisible();
    await expect.element(stats.getByText('15', { exact: true })).toBeVisible();
    await expect.element(stats.getByText('仅观察')).toBeVisible();
    await expect.element(stats.getByText('4', { exact: true })).toBeVisible();
    await expect
      .element(stats.getByText('未知/不支持'))
      .not.toBeInTheDocument();

    await expect
      .element(page.getByText('没有产品在已验证同步点支持拦截').first())
      .toBeVisible();
  });

  it('searches builtin rules and filters by category and status', async () => {
    await renderPage();

    await page.getByRole('textbox', { name: '搜索内置规则' }).fill('MCP');
    await expect.element(page.getByText(/1 \/ 20/)).toBeVisible();
    await expect
      .element(page.getByText('远程代码执行 · 下载执行'))
      .not.toBeInTheDocument();

    await page.getByRole('textbox', { name: '搜索内置规则' }).fill('');
    await page.getByRole('combobox', { name: '按类别筛选' }).click();
    await page.getByText('MCP 越权', { exact: true }).last().click();
    await expect.element(page.getByText(/1 \/ 20/)).toBeVisible();

    await page.getByRole('combobox', { name: '按状态筛选' }).click();
    await page.getByText('拦截模式', { exact: true }).last().click();
    await expect.element(page.getByText(/0 \/ 20/)).toBeVisible();
  });

  it('lays out the workbench in seven columns with compact product summaries', async () => {
    await renderPage();

    for (const name of [
      '规则名称',
      '规则描述',
      '产品能力',
      'AI 兜底',
      '模式',
      '启用',
      '操作',
    ]) {
      await expect
        .element(page.getByRole('columnheader', { name, exact: true }))
        .toBeVisible();
    }

    // 操作列固定在右侧，窄屏横向滚动时仍然可见。
    const actionsHeader = page.getByRole('columnheader', {
      name: '操作',
      exact: true,
    });
    expect(actionsHeader.element().className).toContain(
      'ant-table-cell-fix-end',
    );

    // 产品能力用紧凑摘要而不是堆叠全部状态 Tag。
    await expect
      .element(page.getByText('可拦截 2 · 仅观察 1 · 未验证 2 · 不支持 1'))
      .toBeVisible();

    // 规则标题可点击打开详情抽屉。
    await page.getByRole('button', { name: '远程代码执行 · 下载执行' }).click();
    const dialog = page.getByRole('dialog');
    await expect.element(dialog).toBeVisible();
    await dialog.getByRole('tab', { name: /产品能力/ }).click();
  });

  it('maps AI fallback coverage statuses and keeps missing coverage as not reported', async () => {
    state.runtimeConfig = runtimeConfig({
      builtin_rules: catalogRulesWithJudgment(),
    });
    await renderPage();

    for (const label of [
      '已覆盖',
      '已覆盖 · 影子',
      '部分覆盖',
      '未覆盖',
      '未启用',
      '不适用',
    ]) {
      await expect
        .element(page.getByText(label, { exact: true }).first())
        .toBeVisible();
    }
    // 未知状态与缺失字段都必须显示“未上报”，不能推断为“未覆盖”。
    await expect
      .element(page.getByText('未上报', { exact: true }).first())
      .toBeVisible();
    await expect
      .element(page.getByText('未覆盖', { exact: true }))
      .toHaveTextContent('未覆盖');
  });

  it('shows AI coverage, product table and statistics in the rule drawer', async () => {
    const rules = catalogRules().map((rule) =>
      rule.id === 'rt.command.download_exec'
        ? { ...rule, judgment_coverage: judgmentCoverage() }
        : rule,
    );
    state.runtimeConfig = runtimeConfig({ builtin_rules: rules });
    await renderPage();

    await page
      .getByRole('button', {
        name: '查看内置规则 rt.command.download_exec 详情',
      })
      .click();
    const dialog = page.getByRole('dialog');
    await dialog.getByRole('tab', { name: 'AI 研判', exact: true }).click();

    await expect
      .element(dialog.getByText('已覆盖', { exact: true }).first())
      .toBeVisible();
    await expect.element(dialog.getByText('逐产品覆盖')).toBeVisible();
    await expect.element(dialog.getByText('总次数')).toBeVisible();
    await expect.element(dialog.getByText('不可判定')).toBeVisible();
    await expect
      .element(dialog.getByText('AI 建议，不是策略决定'))
      .toBeVisible();
    await expect
      .element(dialog.getByText(/覆盖只表示 AI 可能在该控制点提供建议/))
      .toBeVisible();
  });

  it('shows not reported instead of uncovered when judgment coverage is missing', async () => {
    await renderPage();

    await page
      .getByRole('button', {
        name: '查看内置规则 rt.command.download_exec 详情',
      })
      .click();
    const dialog = page.getByRole('dialog');
    await dialog.getByRole('tab', { name: 'AI 研判', exact: true }).click();

    await expect
      .element(dialog.getByText('服务端未上报 AI 兜底覆盖'))
      .toBeVisible();
    await expect
      .element(dialog.getByText('未覆盖', { exact: true }))
      .not.toBeInTheDocument();
  });

  it('shows the async judgment status bar as enabled', async () => {
    state.runtimeConfig = runtimeConfig({
      judgment: {
        sync_enabled: true,
        shadow: false,
        events: ['PreToolUse'],
        async_status: 'available',
      },
    });
    await renderPage();

    await expect
      .element(page.getByText('命中后 AI 研判：已启用（异步、仅建议、不阻断）'))
      .toBeVisible();
  });

  it('shows the async judgment status bar as disabled by server config', async () => {
    state.runtimeConfig = runtimeConfig({
      judgment: {
        sync_enabled: false,
        shadow: false,
        events: [],
        async_status: 'disabled',
      },
    });
    await renderPage();

    await expect
      .element(page.getByText('命中后 AI 研判：未启用（服务端配置）'))
      .toBeVisible();
  });

  it('shows the async judgment status bar as not reported when missing', async () => {
    await renderPage();

    await expect
      .element(page.getByText('命中后 AI 研判：状态未上报'))
      .toBeVisible();
  });

  it('disables judgment settings save when the settings load fails', async () => {
    state.judgmentSettingsError = new Error('runtime:judgment_read 权限不足');
    await renderPage();

    await expect
      .element(page.getByText('读取 AI 研判同步配置失败'))
      .toBeVisible();
    await expect
      .element(page.getByText(/runtime:judgment_read 权限不足/))
      .toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /^保\s*存$/ }))
      .toBeDisabled();
    // 读取失败时不能把默认值当作真实配置提交。
    expect(
      http.request.mock.calls.filter(
        ([url, options]) =>
          url === '/api/v1/runtime/judgment-settings' &&
          options?.method === 'PUT',
      ),
    ).toHaveLength(0);
  });

  it('shows the judgment settings last saved time', async () => {
    await renderPage();

    await expect.element(page.getByText(/最近保存：/)).toBeVisible();
  });

  it('summarizes capability counts and opens product evidence on demand', async () => {
    await renderPage();
    await page
      .getByRole('button', { name: /查看 .* 个产品/ })
      .first()
      .click();
    await expect.element(page.getByText('Claude Code').first()).toBeVisible();
    await expect.element(page.getByText('未实机验证').first()).toBeVisible();
    await expect.element(page.getByText('无同步控制点').first()).toBeVisible();
  });

  it('filters rules by product and excludes unsupported products', async () => {
    await renderPage();

    await page.getByRole('combobox', { name: '按产品筛选' }).click();
    await page.getByText('Kilo Code', { exact: true }).last().click();
    await expect.element(page.getByText(/1 \/ 20/)).toBeVisible();

    // 不支持（unsupported）的产品不适用，不计入可保护规则。
    await page.getByRole('combobox', { name: '按产品筛选' }).click();
    await page.getByText('Hermes', { exact: true }).last().click();
    await expect.element(page.getByText(/0 \/ 20/)).toBeVisible();

    await page.getByRole('combobox', { name: '按产品筛选' }).click();
    await page.getByText('Cursor', { exact: true }).last().click();
    await expect.element(page.getByText(/18 \/ 20/)).toBeVisible();
    await expect
      .element(page.getByText('URL 内嵌凭据'))
      .not.toBeInTheDocument();
    await expect
      .element(page.getByText('私网与元数据地址外联'))
      .not.toBeInTheDocument();
  });

  it('disables block when no product supports the synchronous control point', async () => {
    await renderPage();

    await expect
      .element(page.getByText('没有产品在已验证同步点支持拦截').first())
      .toBeVisible();
    await page
      .getByRole('combobox', {
        name: '内置规则 rt.egress.userinfo 执行模式',
      })
      .click();
    const blockOption = page.getByText('拦截', { exact: true }).last();
    await expect.element(blockOption).toBeVisible();
    expect(
      blockOption
        .element()
        .closest('.ant-select-item-option')
        ?.getAttribute('aria-disabled'),
    ).toBe('true');
  });

  it('shows per-product capability in the rule detail modal', async () => {
    await renderPage();

    await page
      .getByRole('button', {
        name: '查看内置规则 rt.command.download_exec 详情',
      })
      .click();
    const dialog = page.getByRole('dialog');
    await dialog.getByRole('tab', { name: /产品能力/ }).click();
    await expect
      .element(dialog.getByText('可拦截', { exact: true }).first())
      .toBeVisible();
    await expect
      .element(dialog.getByText('仅观察', { exact: true }))
      .toBeVisible();
    await expect
      .element(dialog.getByText('未验证', { exact: true }).first())
      .toBeVisible();
    await expect
      .element(dialog.getByText('不支持', { exact: true }))
      .toBeVisible();
    await expect.element(dialog.getByText('未实机验证，仅记录')).toBeVisible();
    await expect.element(dialog.getByText('无同步控制点')).toBeVisible();
    await expect
      .element(dialog.getByRole('button', { name: /关\s*闭/ }))
      .toBeVisible();
  });

  it('uses separate rule-name and description cells and displays backend-owned guidance', async () => {
    await renderPage();
    await expect
      .element(
        page.getByRole('columnheader', { name: '规则名称', exact: true }),
      )
      .toBeVisible();
    await expect
      .element(
        page.getByRole('columnheader', { name: '规则描述', exact: true }),
      )
      .toBeVisible();
    await page.screenshot({
      path: '/Users/kye/Desktop/code/Axivow/frontend/.vitest/ax-runtime-implemented-desktop.png',
    });
    const description = page.getByText(
      '后端规则摘要：远程代码执行 · 下载执行',
      { exact: true },
    );
    await expect.element(description).toBeVisible();
    expect(
      description.element().closest('td')?.querySelector('button'),
    ).toBeNull();
    await page
      .getByRole('button', {
        name: '查看内置规则 rt.command.download_exec 详情',
      })
      .click();
    const dialog = page.getByRole('dialog');
    await expect
      .element(dialog.getByText('后端维护的攻击原理，随规则目录返回。'))
      .toBeVisible();
    await expect
      .element(dialog.getByText('后端攻击手法', { exact: true }))
      .toBeVisible();
    await expect
      .element(dialog.getByText('后端维护的防护机制与检测时机。'))
      .toBeVisible();
    await expect
      .element(dialog.getByText('<server-owned-example>', { exact: true }))
      .toBeVisible();
    await dialog.screenshot({
      path: '/Users/kye/Desktop/code/Axivow/frontend/.vitest/ax-runtime-implemented-drawer.png',
    });
  });

  it('keeps the drawer inside a narrow viewport and returns keyboard focus on close', async () => {
    await page.viewport(390, 844);
    await renderPage();
    const trigger = page.getByRole('button', {
      name: '远程代码执行 · 下载执行',
      exact: true,
    });
    await trigger.click();
    const dialog = page.getByRole('dialog');
    await expect
      .element(dialog.getByText('后端维护的攻击原理，随规则目录返回。'))
      .toBeVisible();
    await expect
      .poll(() => dialog.element().getBoundingClientRect().right)
      .toBeLessThanOrEqual(390);
    const bounds = dialog.element().getBoundingClientRect();
    expect(bounds.width).toBeLessThanOrEqual(390);
    expect(bounds.left).toBeGreaterThanOrEqual(0);
    await dialog.screenshot({
      path: '/Users/kye/Desktop/code/Axivow/frontend/.vitest/ax-runtime-implemented-mobile.png',
    });
    await userEvent.keyboard('{Escape}');
    await expect.element(dialog).not.toBeInTheDocument();
    await expect.element(trigger).toHaveFocus();
  });

  it('hides missing backend guidance without inventing rule descriptions', async () => {
    state.runtimeConfig = runtimeConfig({
      builtin_rules: catalogRules().map((rule) => ({
        ...rule,
        guidance: undefined,
      })),
    });
    await renderPage();
    await page
      .getByRole('button', {
        name: '查看内置规则 rt.command.download_exec 详情',
      })
      .click();
    const dialog = page.getByRole('dialog');
    await expect
      .element(dialog.getByRole('heading', { name: '攻击原理' }))
      .not.toBeInTheDocument();
    await expect
      .element(dialog.getByRole('heading', { name: '防护机制' }))
      .not.toBeInTheDocument();
    await expect
      .element(dialog.getByText('后端规则摘要：远程代码执行 · 下载执行'))
      .toBeVisible();
  });

  it('loads only the latest ten rule alerts on demand and keeps the full-list link', async () => {
    const original = http.request.getMockImplementation();
    http.request.mockImplementation(async (url: string, options?: unknown) => {
      if (url.startsWith('/api/v1/runtime/alerts?'))
        return {
          total: 100,
          items: Array.from({ length: 12 }, (_, i) => ({
            alert_id: `alert-${i}`,
            severity: 'high',
            effect_status: 'observed',
            last_seen: `2026-11-02T12:${String(i).padStart(2, '0')}:00Z`,
            reason: `命中原因 ${i}`,
          })),
        };
      return original?.(url, options);
    });
    await renderPage();
    await page
      .getByRole('button', {
        name: '查看内置规则 rt.command.download_exec 详情',
      })
      .click();
    expect(
      http.request.mock.calls.some(([url]) =>
        String(url).includes('/runtime/alerts?'),
      ),
    ).toBe(false);
    const dialog = page.getByRole('dialog');
    await dialog.getByRole('tab', { name: '最近告警', exact: true }).click();
    await expect
      .element(dialog.getByText('已显示 10 条 · 共 100 条'))
      .toBeVisible();
    expect(http.request).toHaveBeenCalledWith(
      '/api/v1/runtime/alerts?protection_id=rt.command.download_exec&limit=10&offset=0',
      { method: 'GET' },
    );
    await expect
      .element(dialog.getByText('命中原因 11', { exact: true }))
      .toBeVisible();
    await expect
      .element(dialog.getByText('命中原因 0', { exact: true }))
      .not.toBeInTheDocument();
    await expect
      .element(dialog.getByRole('link', { name: '查看该规则的全部告警' }))
      .toHaveAttribute(
        'href',
        '/runtime/alerts?protection_id=rt.command.download_exec',
      );
  });

  it('paginates the builtin table at 10 rows per page and switches pages', async () => {
    await renderPage();

    await expect.element(page.getByText('共 20 条')).toBeVisible();
    await expect
      .element(page.getByText('远程代码执行 · 下载执行'))
      .toBeVisible();
    // 第 11 条规则只在第 2 页。
    await expect
      .element(page.getByText('提示词注入 · 隐藏字符'))
      .not.toBeInTheDocument();

    await gotoPage(2);
    await expect.element(page.getByText('提示词注入 · 隐藏字符')).toBeVisible();
    await expect
      .element(page.getByText('远程代码执行 · 下载执行'))
      .not.toBeInTheDocument();
  });

  it('changes the builtin page size to 20 from a labelled control', async () => {
    await renderPage();

    const sizeSelect = page.getByRole('combobox', {
      name: '内置规则每页条数',
    });
    await expect.element(sizeSelect).toBeVisible();
    await sizeSelect.click();
    await page.getByRole('option', { name: /20/ }).click();

    await expect.element(page.getByText('提示词注入 · 隐藏字符')).toBeVisible();
    await expect.element(page.getByText('模型用量预算')).toBeVisible();
    await expect.element(page.getByText('共 20 条')).toBeVisible();
  });

  it('resets builtin pagination to page 1 when filters change', async () => {
    await renderPage();
    await gotoPage(2);
    await expect.element(page.getByText('提示词注入 · 隐藏字符')).toBeVisible();

    await page
      .getByRole('textbox', { name: '搜索内置规则' })
      .fill('rt.command');

    await expect.element(page.getByText(/5 \/ 20/)).toBeVisible();
    await expect
      .element(page.getByText('远程代码执行 · 下载执行'))
      .toBeVisible();
    await expect.element(page.getByText('反向 Shell')).toBeVisible();
    expect(pagerItem(1)?.classList.contains('ant-pagination-item-active')).toBe(
      true,
    );
  });

  it('keeps pagination keyboard reachable', async () => {
    await renderPage();

    const pageTwo = pagerItem(2);
    expect(pageTwo?.getAttribute('tabindex')).toBe('0');
    pageTwo?.focus();
    await userEvent.keyboard('{Enter}');

    await expect.element(page.getByText('提示词注入 · 隐藏字符')).toBeVisible();
  });

  it('shows backend detection signals without the known-limitations section', async () => {
    await renderPage();
    await gotoPage(2);

    await page
      .getByRole('button', {
        name: '查看内置规则 rt.injection.classifier 详情',
      })
      .click();
    const dialog = page.getByRole('dialog');
    await expect.element(dialog.getByText('检测逻辑')).toBeVisible();
    await expect
      .element(dialog.getByText('启发式', { exact: true }))
      .toBeVisible();
    await expect.element(dialog.getByText('heuristic')).toBeVisible();
    await expect.element(dialog.getByText('指令覆盖 0.60')).toBeVisible();
    await expect.element(dialog.getByText('阈值默认 0.6')).toBeVisible();
    await expect.element(dialog.getByText('已知限制')).not.toBeInTheDocument();
    await expect
      .element(dialog.getByText('不是神经网络'))
      .not.toBeInTheDocument();
    await expect
      .element(dialog.getByText('仅 UserPromptSubmit 可同步 block'))
      .not.toBeInTheDocument();
    // 详情只读：没有参数提交按钮。
    await expect
      .element(dialog.getByRole('button', { name: /应\s*用/ }))
      .not.toBeInTheDocument();
  });

  it('shows the not-reported hint when the backend omits detection', async () => {
    const rules = catalogRules().map((rule) => ({
      ...rule,
      detection: undefined,
    }));
    state.runtimeConfig = runtimeConfig({ builtin_rules: rules });
    await renderPage();

    await page
      .getByRole('button', {
        name: '查看内置规则 rt.command.download_exec 详情',
      })
      .click();
    const dialog = page.getByRole('dialog');
    await expect.element(dialog.getByText('未上报检测逻辑')).toBeVisible();
    await expect.element(dialog.getByText('检测信号')).not.toBeInTheDocument();
  });

  it('associates the detail drawer title with the dialog', async () => {
    await renderPage();

    await page
      .getByRole('button', {
        name: '查看内置规则 rt.command.download_exec 详情',
      })
      .click();
    const dialog = page.getByRole('dialog');
    await expect.element(dialog).toBeVisible();
    const labelledBy = dialog.element().getAttribute('aria-labelledby');
    expect(labelledBy).toBeTruthy();
    // 抽屉标题元素与 aria-labelledby 指向同一节点（React useId 在测试环境
    // 可能与其他组件重名，因此在抽屉内部按 id 查找）。
    const title = dialog.element().querySelector('.ant-drawer-title');
    expect(title?.getAttribute('id')).toBe(labelledBy);
    expect(title?.textContent).toContain('远程代码执行 · 下载执行 · 详情');
    await expect
      .element(dialog.getByRole('button', { name: /关\s*闭/ }))
      .toBeVisible();
  });

  it('shows per-product capability in the params modal', async () => {
    await renderPage();
    await gotoPage(2);

    await page
      .getByRole('button', { name: '配置内置规则 rt.session.taint 参数' })
      .click();
    const dialog = page.getByRole('dialog');
    await expect.element(dialog.getByText('产品支持情况')).toBeVisible();
    await expect.element(dialog.getByText('Claude Code')).toBeVisible();
    await expect.element(dialog.getByText('Cursor')).toBeVisible();
  });

  it('disables model block and explains the unverified control point', async () => {
    await renderPage();
    await gotoPage(2);

    await page
      .getByRole('combobox', {
        name: '内置规则 rt.model.switch_allowlist 执行模式',
      })
      .click();
    const blockOption = page.getByText('拦截', { exact: true }).last();
    await expect.element(blockOption).toBeVisible();
    expect(
      blockOption
        .element()
        .closest('.ant-select-item-option')
        ?.getAttribute('aria-disabled'),
    ).toBe('true');
  });

  it('shows goal_drift as heuristic with no editable params', async () => {
    await renderPage();
    await gotoPage(2);

    await page
      .getByRole('button', { name: '查看内置规则 rt.session.goal_drift 详情' })
      .click();
    await expect
      .element(page.getByRole('dialog').getByText('启发式', { exact: true }))
      .toBeVisible();
    await page
      .getByRole('dialog')
      .getByRole('button', { name: /关\s*闭/ })
      .click();
    await expect
      .element(
        page.getByRole('button', {
          name: '配置内置规则 rt.session.goal_drift 参数',
        }),
      )
      .not.toBeInTheDocument();
  });

  it('disables delegation block and explains the non-sync control point', async () => {
    await renderPage();
    await gotoPage(2);

    await page
      .getByRole('combobox', {
        name: '内置规则 rt.session.delegation 执行模式',
      })
      .click();
    const blockOption = page.getByText('拦截', { exact: true }).last();
    await expect.element(blockOption).toBeVisible();
    expect(
      blockOption
        .element()
        .closest('.ant-select-item-option')
        ?.getAttribute('aria-disabled'),
    ).toBe('true');
    await expect
      .element(page.getByText('仅观察：ModsAgentSpawn 非同步控制点'))
      .toBeVisible();
  });

  it('configures delegation depth and saves it as rule params', async () => {
    await renderPage();
    await gotoPage(2);

    await page
      .getByRole('button', {
        name: '配置内置规则 rt.session.delegation 参数',
      })
      .click();
    await typeNumber('委派深度上限', '5');
    await page.getByRole('button', { name: /应\s*用/ }).click();
    await expect.element(page.getByText('未保存 1 项')).toBeVisible();
    await page.getByRole('button', { name: /保存草稿/ }).click();

    await expect.poll(() => putCalls().length).toBe(1);
    expect(firstPutCall()[1].data?.builtin_rules).toEqual([
      {
        id: 'rt.session.delegation',
        enabled: true,
        mode: '',
        params: { maxDepth: 5 },
      },
    ]);
  });

  it('keeps usage budget in observe and saves token and cost params', async () => {
    await renderPage();
    await gotoPage(2);

    await page
      .getByRole('combobox', {
        name: '内置规则 rt.model.usage_budget 执行模式',
      })
      .click();
    const blockOption = page.getByText('拦截', { exact: true }).last();
    await expect.element(blockOption).toBeVisible();
    // 用量事件非同步：没有产品可 block，拦截选项必须禁用。
    expect(
      blockOption
        .element()
        .closest('.ant-select-item-option')
        ?.getAttribute('aria-disabled'),
    ).toBe('true');

    await page
      .getByRole('button', {
        name: '配置内置规则 rt.model.usage_budget 参数',
      })
      .click();
    await expect
      .element(
        page
          .getByRole('dialog')
          .getByText('默认观察；用量事件非同步，不能直接拦截'),
      )
      .toBeVisible();
    await typeNumber('Token 上限', '2000000');
    await typeNumber('成本上限（USD）', '12.5');
    await page.getByRole('button', { name: /应\s*用/ }).click();
    await page.getByRole('button', { name: /保存草稿/ }).click();

    await expect.poll(() => putCalls().length).toBe(1);
    expect(firstPutCall()[1].data?.builtin_rules).toEqual([
      {
        id: 'rt.model.usage_budget',
        enabled: true,
        mode: '',
        params: { maxTokens: 2000000, maxCostUsd: 12.5 },
      },
    ]);
  });

  it('validates usage budget ranges in the params modal', async () => {
    await renderPage();
    await gotoPage(2);

    await page
      .getByRole('button', {
        name: '配置内置规则 rt.model.usage_budget 参数',
      })
      .click();
    await typeNumber('Token 上限', '999');

    await expect
      .element(page.getByText('取值范围 1000–100000000'))
      .toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /应\s*用/ }))
      .toBeDisabled();
  });

  it('reports a save failure', async () => {
    state.saveError = new Error('policies:draft 权限不足');
    await renderPage();

    await page
      .getByRole('switch', { name: '内置规则 rt.command.download_exec 启用' })
      .click();
    await page.getByRole('button', { name: /保存草稿/ }).click();

    await expect
      .element(page.getByText(/保存草稿失败：policies:draft 权限不足/))
      .toBeVisible();
  });

  it('configures taint TTL and saves it as rule params', async () => {
    await renderPage();
    await gotoPage(2);

    await page
      .getByRole('button', { name: '配置内置规则 rt.session.taint 参数' })
      .click();
    await typeNumber('污点 TTL（秒）', '900');
    await page.getByRole('button', { name: /应\s*用/ }).click();
    await expect.element(page.getByText('未保存 1 项')).toBeVisible();
    await page.getByRole('button', { name: /保存草稿/ }).click();

    await expect.poll(() => putCalls().length).toBe(1);
    expect(firstPutCall()[1].data?.builtin_rules).toEqual([
      {
        id: 'rt.session.taint',
        enabled: true,
        mode: '',
        params: { ttlSeconds: 900 },
      },
    ]);
    await expect.element(page.getByText(/已保存草稿版本 4/)).toBeVisible();
  });

  it('shows out-of-range errors and blocks applying invalid params', async () => {
    await renderPage();
    await gotoPage(2);

    await page
      .getByRole('button', { name: '配置内置规则 rt.session.taint 参数' })
      .click();
    await typeNumber('污点 TTL（秒）', '30');

    await expect.element(page.getByText('取值范围 60–86400')).toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /应\s*用/ }))
      .toBeDisabled();
  });

  it('marks the classifier as heuristic in the parameters modal', async () => {
    await renderPage();
    await gotoPage(2);

    await page
      .getByRole('button', {
        name: '配置内置规则 rt.injection.classifier 参数',
      })
      .click();
    await expect
      .element(page.getByText('启发式分类器，非神经网络'))
      .toBeVisible();
  });

  it('saves a disabled builtin rule override', async () => {
    await renderPage();

    await page
      .getByRole('switch', { name: '内置规则 rt.command.download_exec 启用' })
      .click();
    await page.getByRole('button', { name: /保存草稿/ }).click();

    await expect.poll(() => putCalls().length).toBe(1);
    const payload = firstPutCall()[1].data;
    expect(payload?.builtin_rules).toEqual([
      { id: 'rt.command.download_exec', enabled: false, mode: '' },
    ]);
    // 运行时防护只提交自己的 section；检测器与 DLP 规则不会出现在请求体。
    expect(payload).toMatchObject({
      mode: 'observe',
      scope: { products: ['claudecode'] },
    });
    expect(payload).not.toHaveProperty('detectors');
    expect(payload).not.toHaveProperty('rules');
  });

  it('changes the runtime mode independently and submits it', async () => {
    await renderPage();

    await page.getByRole('combobox', { name: '运行时防护执行模式' }).click();
    await page
      .getByText('拦截 · 按产品能力阻断', { exact: true })
      .last()
      .click();

    await expect.element(page.getByText('未保存 1 项')).toBeVisible();
    await page.getByRole('button', { name: /保存草稿/ }).click();

    await expect.poll(() => putCalls().length).toBe(1);
    expect(firstPutCall()[1].data).toMatchObject({
      mode: 'block',
      scope: { products: ['claudecode'] },
    });
    expect(firstPutCall()[1].data).not.toHaveProperty('detectors');
    expect(firstPutCall()[1].data).not.toHaveProperty('rules');
  });

  it('does not expose DLP management inside runtime protection', async () => {
    await renderPage();

    await expect
      .element(page.getByRole('tab', { name: /DLP 规则/ }))
      .not.toBeInTheDocument();
    await expect
      .element(page.getByRole('button', { name: '管理检测器' }))
      .not.toBeInTheDocument();
    // 运行时页不读取敏感信息防护的 detectors/rules。
    await expect
      .element(page.getByText('secret.api_key'))
      .not.toBeInTheDocument();
    await expect.element(page.getByText(/敏感信息与 DLP/)).toBeVisible();
  });

  it('shows planned rules read-only in a separate tab', async () => {
    const rules = catalogRules().map((rule) =>
      rule.id === 'rt.injection.classifier'
        ? {
            ...rule,
            implemented: false,
            configurable: false,
            enabled: false,
            params: undefined,
          }
        : rule,
    );
    state.runtimeConfig = runtimeConfig({ builtin_rules: rules });
    await renderPage();

    await page.getByRole('tab', { name: /未实现 \(1\)/ }).click();
    await expect.element(page.getByText('未实现（只读）')).toBeVisible();
    await expect
      .element(
        page.getByRole('switch', {
          name: '内置规则 rt.injection.classifier 启用',
        }),
      )
      .not.toBeInTheDocument();
  });

  it('confirms before publishing newly added blocks', async () => {
    await renderPage();

    await page
      .getByRole('combobox', {
        name: '内置规则 rt.command.download_exec 执行模式',
      })
      .click();
    await page.getByText('拦截', { exact: true }).last().click();
    await page.getByRole('button', { name: /发\s*布/ }).click();

    await expect.element(page.getByText('确认发布新增拦截')).toBeVisible();
    await expect
      .element(page.getByRole('dialog').getByText('rt.command.download_exec'))
      .toBeVisible();
    await page.getByRole('button', { name: '确认发布' }).click();

    await expect.poll(() => publishCalls().length).toBe(1);
    expect(firstPublishCall()[1].data).toEqual({ mode: 'observe' });
    expect(putCalls()).toHaveLength(1);
    await expect.element(page.getByText(/已发布观察策略/)).toBeVisible();
  });

  it('publishes directly and reports a publish failure', async () => {
    state.publishError = new Error('有效 block 规则必须落在同步控制点');
    await renderPage();

    await page
      .getByRole('switch', { name: '内置规则 rt.command.download_exec 启用' })
      .click();
    await page.getByRole('button', { name: /发\s*布/ }).click();

    await expect
      .element(page.getByText(/发布失败：有效 block 规则必须落在同步控制点/))
      .toBeVisible();
    expect(publishCalls()).toHaveLength(1);
  });

  it('blocks saving when a stored block rule has invalid params', async () => {
    const rules = catalogRules().map((rule) =>
      rule.id === 'rt.model.switch_allowlist'
        ? { ...rule, mode: 'block' as const, source: 'policy' }
        : rule,
    );
    state.runtimeConfig = runtimeConfig({ builtin_rules: rules });
    await renderPage();

    await expect
      .element(page.getByText('参数校验未通过，保存与发布已暂停'))
      .toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /保存草稿/ }))
      .toBeDisabled();
    await expect
      .element(page.getByRole('button', { name: /发\s*布/ }))
      .toBeDisabled();
  });

  it('blocks saving when a stored block rule has no blocking product', async () => {
    const rules = catalogRules().map((rule) =>
      rule.id === 'rt.model.usage_budget'
        ? {
            ...rule,
            mode: 'block' as const,
            source: 'policy',
            product_support: [
              productSupport('claude-code', 'observe', '仅记录'),
            ],
          }
        : rule,
    );
    state.runtimeConfig = runtimeConfig({ builtin_rules: rules });
    await renderPage();

    await expect
      .element(page.getByText('参数校验未通过，保存与发布已暂停'))
      .toBeVisible();
    await expect
      .element(page.getByText(/没有产品在已验证同步点支持拦截，不能设置为拦截/))
      .toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /保存草稿/ }))
      .toBeDisabled();
  });

  it('disables editing without policies:draft', async () => {
    state.permissions = ['policies:read'];
    await renderPage();

    await expect
      .element(page.getByRole('button', { name: /保存草稿/ }))
      .toBeDisabled();
    await expect
      .element(page.getByRole('button', { name: /发\s*布/ }))
      .toBeDisabled();
    await expect
      .element(
        page.getByRole('combobox', {
          name: '内置规则 rt.command.download_exec 执行模式',
        }),
      )
      .toBeDisabled();
    await expect
      .element(
        page.getByRole('switch', {
          name: '内置规则 rt.command.download_exec 启用',
        }),
      )
      .toBeDisabled();
    await gotoPage(2);
    await expect
      .element(
        page.getByRole('button', {
          name: '配置内置规则 rt.session.taint 参数',
        }),
      )
      .toBeDisabled();
    await expect.element(page.getByText('只读').first()).toBeVisible();
  });

  it('warns only when the backend omits the builtin catalog', async () => {
    state.runtimeConfig = runtimeConfig({ builtin_rules: undefined });
    await renderPage();

    await expect
      .element(page.getByText('服务端未返回内置规则目录'))
      .toBeVisible();
  });

  it('shows a load error with retry', async () => {
    state.loadError = new Error('policies:read 权限不足');
    await renderPage();

    await expect
      .element(page.getByText('加载运行时防护配置失败'))
      .toBeVisible();
    await expect
      .element(page.getByText('policies:read 权限不足'))
      .toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /重\s*试/ }))
      .toBeVisible();
  });
});
