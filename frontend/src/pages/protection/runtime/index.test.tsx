import { App as AntApp } from 'antd';
import type { ReactNode } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page, userEvent } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type {
  BuiltinRule,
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
}));

const api = vi.hoisted(() => ({
  getCsrfToken: vi.fn(() => 'test-csrf-token'),
  setCsrfToken: vi.fn(),
  getSensitiveProtection: vi.fn(),
  saveSensitiveProtection: vi.fn(),
  publishSensitiveProtection: vi.fn(),
}));

vi.mock('@umijs/max', () => ({
  useModel: () => ({
    initialState: { currentUser: { permissions: state.permissions } },
  }),
  Link: ({ to, children }: { to: string; children: ReactNode }) => (
    <a href={to}>{children}</a>
  ),
  request: () => {
    throw new Error('request 应在服务边界被 mock');
  },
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
    description: '',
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
      '下载后执行',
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
    builtinRule('rt.command.recursive_delete', '危险递归删除', 'command', [
      'PreToolUse',
    ]),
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
      '隐藏 Unicode 字符',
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
      '角色冒充与指令覆盖',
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
    builtinRule('rt.mcp.tool_policy', 'MCP 工具策略', 'mcp', ['PreToolUse'], {
      params: { allowedServers: [], allowedTools: [] },
    }),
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
      '提示注入分类器',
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
    builtinRule('rt.session.goal_drift', '会话目标漂移', 'session', [
      'PreToolUse',
    ]),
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
    policy_id: 'pol-1',
    policy_name: '组织敏感信息防护',
    mode: 'observe',
    status: 'observe_published',
    current_revision: 3,
    scope: { products: ['claudecode'] },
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
      {
        id: 'rule-2',
        priority: 200,
        event: 'UserPromptSubmit',
        field: 'prompt',
        detector: 'pii.email',
        action: 'deny',
        mode: 'block',
      },
    ],
    builtin_rules: catalogRules(),
    ...overrides,
  };
}

async function renderPage() {
  await render(
    <AntApp>
      <RuntimeProtectionPage />
    </AntApp>,
  );
}

/** 定位当前激活 Tab 内的分页项；内置与 DLP 表各有独立分页。 */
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
  api.getSensitiveProtection.mockResolvedValue(runtimeConfig());
  api.saveSensitiveProtection.mockResolvedValue({
    policy_id: 'pol-1',
    revision: 4,
    hash: 'abcdef0123456789',
    yaml: '',
  });
  api.publishSensitiveProtection.mockResolvedValue({
    status: 'observe_published',
  });
});

describe('RuntimeProtectionPage', () => {
  it('renders the 20-rule catalog, stats, status line and self-protection', async () => {
    await renderPage();

    await expect.element(page.getByText('内置规则 (20)')).toBeVisible();
    await expect.element(page.getByText('下载后执行')).toBeVisible();
    await expect.element(page.getByText('共 20 条')).toBeVisible();
    await expect.element(page.getByText('始终拦截（锁定）')).toBeVisible();
    await expect
      .element(page.getByText('Axivow 自保护（Hook / 设置 / 服务）'))
      .toBeVisible();
    await expect.element(page.getByText('全局 观察')).toBeVisible();
    await expect.element(page.getByText('版本 3')).toBeVisible();
    await expect.element(page.getByText('与已保存版本一致')).toBeVisible();

    const stats = page.getByRole('group', { name: '运行时规则统计' });
    await expect.element(stats.getByText('已实现规则')).toBeVisible();
    await expect.element(stats.getByText('20').first()).toBeVisible();
    await expect.element(stats.getByText('至少一个产品可 block')).toBeVisible();
    await expect.element(stats.getByText('15', { exact: true })).toBeVisible();
    await expect.element(stats.getByText('仅观察')).toBeVisible();
    await expect.element(stats.getByText('4', { exact: true })).toBeVisible();
    await expect.element(stats.getByText('未知/不支持')).toBeVisible();
    await expect.element(stats.getByText('1', { exact: true })).toBeVisible();

    await expect
      .element(page.getByText('没有产品在已验证同步点支持拦截').first())
      .toBeVisible();
  });

  it('searches builtin rules and filters by category and status', async () => {
    await renderPage();

    await page.getByRole('textbox', { name: '搜索内置规则' }).fill('MCP');
    await expect.element(page.getByText(/1 \/ 20/)).toBeVisible();
    await expect.element(page.getByText('下载后执行')).not.toBeInTheDocument();

    await page.getByRole('textbox', { name: '搜索内置规则' }).fill('');
    await page.getByRole('combobox', { name: '按类别筛选' }).click();
    await page.getByText('MCP', { exact: true }).last().click();
    await expect.element(page.getByText(/1 \/ 20/)).toBeVisible();

    await page.getByRole('combobox', { name: '按状态筛选' }).click();
    await page.getByText('拦截模式', { exact: true }).last().click();
    await expect.element(page.getByText(/0 \/ 20/)).toBeVisible();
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
    await expect.element(dialog.getByText('产品能力')).toBeVisible();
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

  it('paginates the builtin table at 10 rows per page and switches pages', async () => {
    await renderPage();

    await expect.element(page.getByText('共 20 条')).toBeVisible();
    await expect.element(page.getByText('下载后执行')).toBeVisible();
    // 第 11 条规则只在第 2 页。
    await expect
      .element(page.getByText('隐藏 Unicode 字符'))
      .not.toBeInTheDocument();

    await gotoPage(2);
    await expect.element(page.getByText('隐藏 Unicode 字符')).toBeVisible();
    await expect.element(page.getByText('下载后执行')).not.toBeInTheDocument();
  });

  it('changes the builtin page size to 20 from a labelled control', async () => {
    await renderPage();

    const sizeSelect = page.getByRole('combobox', {
      name: '内置规则每页条数',
    });
    await expect.element(sizeSelect).toBeVisible();
    await sizeSelect.click();
    await page.getByRole('option', { name: /20/ }).click();

    await expect.element(page.getByText('隐藏 Unicode 字符')).toBeVisible();
    await expect.element(page.getByText('模型用量预算')).toBeVisible();
    await expect.element(page.getByText('共 20 条')).toBeVisible();
  });

  it('resets builtin pagination to page 1 when filters change', async () => {
    await renderPage();
    await gotoPage(2);
    await expect.element(page.getByText('隐藏 Unicode 字符')).toBeVisible();

    await page
      .getByRole('textbox', { name: '搜索内置规则' })
      .fill('rt.command');

    await expect.element(page.getByText(/5 \/ 20/)).toBeVisible();
    await expect.element(page.getByText('下载后执行')).toBeVisible();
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

    await expect.element(page.getByText('隐藏 Unicode 字符')).toBeVisible();
  });

  it('shows concrete detection signals and limitations for injection rules', async () => {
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
    await expect.element(dialog.getByText('不是神经网络')).toBeVisible();
    await expect
      .element(dialog.getByText('仅 UserPromptSubmit 可同步 block'))
      .toBeVisible();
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
    api.getSensitiveProtection.mockResolvedValue(
      runtimeConfig({ builtin_rules: rules }),
    );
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
    expect(title?.textContent).toContain('下载后执行 · 详情');
    await expect
      .element(dialog.getByRole('button', { name: /关\s*闭/ }))
      .toBeVisible();
  });

  it('paginates the DLP rule table independently', async () => {
    const rules = Array.from({ length: 12 }, (_, index) => ({
      id: `rule-${index + 1}`,
      priority: 100 + index,
      event: 'PreToolUse',
      field: 'tool_input',
      detector: 'secret.api_key',
      action: 'deny' as const,
    }));
    api.getSensitiveProtection.mockResolvedValue(runtimeConfig({ rules }));
    await renderPage();

    await page.getByRole('tab', { name: /DLP 规则 \(12\)/ }).click();
    await expect.element(page.getByText('共 12 条')).toBeVisible();
    await expect.element(page.getByText('rule-11')).not.toBeInTheDocument();

    const sizeSelect = page.getByRole('combobox', {
      name: 'DLP 规则每页条数',
    });
    await expect.element(sizeSelect).toBeVisible();

    await gotoPage(2);
    await expect.element(page.getByText('rule-11')).toBeVisible();
    await expect.element(page.getByText('rule-12')).toBeVisible();
  });

  it('shows per-product capability in the params modal', async () => {
    await renderPage();
    await gotoPage(2);

    await page
      .getByRole('button', { name: '配置内置规则 rt.session.taint 参数' })
      .click();
    const dialog = page.getByRole('dialog');
    await expect.element(dialog.getByText('产品能力')).toBeVisible();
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

    await expect
      .element(page.getByText('启发式检测，仅观察优先'))
      .toBeVisible();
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

    await expect
      .poll(() => api.saveSensitiveProtection.mock.calls.length)
      .toBe(1);
    expect(api.saveSensitiveProtection.mock.calls[0][0].builtin_rules).toEqual([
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

    await expect
      .poll(() => api.saveSensitiveProtection.mock.calls.length)
      .toBe(1);
    expect(api.saveSensitiveProtection.mock.calls[0][0].builtin_rules).toEqual([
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
    api.saveSensitiveProtection.mockRejectedValue(
      new Error('policies:draft 权限不足'),
    );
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

    await expect
      .poll(() => api.saveSensitiveProtection.mock.calls.length)
      .toBe(1);
    expect(api.saveSensitiveProtection.mock.calls[0][0].builtin_rules).toEqual([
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

    await expect
      .poll(() => api.saveSensitiveProtection.mock.calls.length)
      .toBe(1);
    expect(api.saveSensitiveProtection.mock.calls[0][0].builtin_rules).toEqual([
      { id: 'rt.command.download_exec', enabled: false, mode: '' },
    ]);
  });

  it('switches to the DLP tab and saves a rule mode', async () => {
    await renderPage();

    await page.getByRole('tab', { name: /DLP 规则/ }).click();
    await expect.element(page.getByText('rule-1')).toBeVisible();
    await expect.element(page.getByText('跟随全局 · 观察')).toBeVisible();

    await page.getByRole('combobox', { name: '规则 rule-1 执行模式' }).click();
    await page.getByText('拦截', { exact: true }).last().click();
    await page.getByRole('button', { name: /保存草稿/ }).click();

    await expect
      .poll(() => api.saveSensitiveProtection.mock.calls.length)
      .toBe(1);
    const payload = api.saveSensitiveProtection.mock.calls[0][0];
    expect(
      payload.rules.find((item: { id: string }) => item.id === 'rule-1')?.mode,
    ).toBe('block');
    expect(payload.builtin_rules).toEqual([]);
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
    api.getSensitiveProtection.mockResolvedValue(
      runtimeConfig({ builtin_rules: rules }),
    );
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

    await expect
      .poll(() => api.publishSensitiveProtection.mock.calls.length)
      .toBe(1);
    expect(api.publishSensitiveProtection).toHaveBeenCalledWith('observe');
    expect(api.saveSensitiveProtection).toHaveBeenCalledTimes(1);
    await expect.element(page.getByText(/已发布观察策略/)).toBeVisible();
  });

  it('publishes directly and reports a publish failure', async () => {
    api.publishSensitiveProtection.mockRejectedValue(
      new Error('有效 block 规则必须落在同步控制点'),
    );
    await renderPage();

    await page.getByRole('tab', { name: /DLP 规则/ }).click();
    await page.getByRole('combobox', { name: '规则 rule-1 执行模式' }).click();
    await page.getByText('观察', { exact: true }).last().click();
    await page.getByRole('button', { name: /发\s*布/ }).click();

    await expect
      .element(page.getByText(/发布失败：有效 block 规则必须落在同步控制点/))
      .toBeVisible();
    expect(api.publishSensitiveProtection).toHaveBeenCalledTimes(1);
  });

  it('blocks saving when a stored block rule has invalid params', async () => {
    const rules = catalogRules().map((rule) =>
      rule.id === 'rt.model.switch_allowlist'
        ? { ...rule, mode: 'block' as const, source: 'policy' }
        : rule,
    );
    api.getSensitiveProtection.mockResolvedValue(
      runtimeConfig({ builtin_rules: rules }),
    );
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
    api.getSensitiveProtection.mockResolvedValue(
      runtimeConfig({ builtin_rules: rules }),
    );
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

  it('shows an empty DLP state with a create link', async () => {
    api.getSensitiveProtection.mockResolvedValue(runtimeConfig({ rules: [] }));
    await renderPage();

    await page.getByRole('tab', { name: /DLP 规则 \(0\)/ }).click();
    await expect.element(page.getByText('暂无 DLP 规则')).toBeVisible();
    const create = page.getByText('前往创建');
    await expect.element(create).toBeVisible();
    expect(create.element().closest('a')?.getAttribute('href')).toBe(
      '/protection/sensitive-data',
    );
  });

  it('warns only when the backend omits the builtin catalog', async () => {
    api.getSensitiveProtection.mockResolvedValue(
      runtimeConfig({ builtin_rules: undefined }),
    );
    await renderPage();

    await expect
      .element(page.getByText('服务端未返回内置规则目录'))
      .toBeVisible();
  });

  it('shows a load error with retry', async () => {
    api.getSensitiveProtection.mockRejectedValue(
      new Error('policies:read 权限不足'),
    );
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
