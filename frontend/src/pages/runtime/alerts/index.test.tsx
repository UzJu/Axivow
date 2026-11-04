import { App as AntApp } from 'antd';
import type { ReactNode } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type {
  AlertJudgmentSummary,
  RuntimeAlert,
} from '@/services/axivow/alerts';
import type { RuntimeJudgment } from '@/services/axivow/judgments';
import RuntimeAlertsPage from './index';

const state = vi.hoisted(() => ({
  permissions: ['runtime:read', 'runtime:triage'] as string[],
}));

const api = vi.hoisted(() => ({
  listRuntimeAlerts: vi.fn(),
  triageRuntimeAlert: vi.fn(),
  listAlertRuleCatalog: vi.fn(),
  listAlertDetections: vi.fn(),
  listEndpoints: vi.fn(),
  getSessionTrace: vi.fn(),
  getSessionEvent: vi.fn(),
  getSessionConversation: vi.fn(),
  getAlertConversation: vi.fn(),
}));

const judgmentApi = vi.hoisted(() => ({
  listAlertJudgments: vi.fn(),
  getRuntimeJudgment: vi.fn(),
  runAlertJudgment: vi.fn(),
  submitJudgmentFeedback: vi.fn(),
}));

vi.mock('@umijs/max', () => ({
  useModel: () => ({
    initialState: { currentUser: { permissions: state.permissions } },
  }),
  useSearchParams: () => [new URLSearchParams(), () => {}],
  Link: ({ to, children }: { to: string; children: ReactNode }) => (
    <a href={to}>{children}</a>
  ),
  request: () => {
    throw new Error('request 应在服务边界被 mock');
  },
}));

vi.mock('@/services/axivow/alerts', () => api);
vi.mock('@/services/axivow/judgments', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/judgments')>();
  return { ...actual, ...judgmentApi };
});
vi.mock('@/services/axivow/runtime', () => ({
  getSessionTrace: api.getSessionTrace,
  getSessionEvent: api.getSessionEvent,
  getSessionConversation: api.getSessionConversation,
  getAlertConversation: api.getAlertConversation,
}));
vi.mock('@/components/SessionTrace/Conversation/AssistantMarkdown', () => ({
  default: ({ text }: { text: string }) => <div>{text}</div>,
}));
vi.mock('@/services/ant-design-pro/api', () => ({
  listEndpoints: api.listEndpoints,
  getCsrfToken: () => 'test-csrf',
  setCsrfToken: vi.fn(),
}));

function alert(overrides: Partial<RuntimeAlert> = {}): RuntimeAlert {
  return {
    alert_id: 'alert-1',
    protection_id: 'prot-1',
    rule_id: 'rule-1',
    detection: {
      source: 'rule',
      shadow: false,
      source_label: '规则命中',
      source_note: '确定性规则命中；AI 是否研判需查看 AI 研判列。',
      display_title: '执行危险命令',
      basis_title: '执行危险命令',
      name: '执行危险命令',
      category: 'command',
      category_label: '命令',
      rule_id: 'rule-1',
      rule_title: '执行危险命令',
      reason: '命令命中危险执行规则',
      hit_object: 'rm -rf /tmp/demo',
      evidence_label: '检测器上报的命中证据',
      empty_evidence_note: '未上报证据片段，无法确认具体命中对象。',
      reason_label: '查看检测器原始判定',
      explanation: '该操作触发了「执行危险命令」规则。请结合命中证据核对操作对象与授权范围。',
    },
    severity: 'high',
    rule_severity: 'high',
    category: 'command',
    control_point: 'PreToolUse',
    decision_action: 'denied',
    rule_mode: 'block',
    reason: '命令命中危险执行规则',
    evidence: ['rm -rf /tmp/demo'],
    status: 'open',
    count: 3,
    first_seen: '2026-11-01T00:00:00Z',
    last_seen: '2026-11-01T00:10:00Z',
    evidence_event_ids: ['evt-a', 'evt-b'],
    effect_status: 'enforced',
    policy_version: 'p-v1',
    scope: {
      endpoint_id: 'ep-1',
      session_id: 'native-s-1',
      runtime_session_id: 'runtime-s-1',
      agent_product: 'claude-code',
      os_user_id: 'kye',
    },
    ...overrides,
  };
}

function catalog() {
  return [
    {
      id: 'rule-1',
      title: '执行危险命令',
      category: 'command',
      severity: 'high',
      detection: {
        method: 'deterministic',
        signals: ['匹配危险命令模式'],
        limitations: ['仅匹配已知命令模式'],
      },
    },
  ];
}

function judgment(
  overrides: Partial<AlertJudgmentSummary> = {},
): AlertJudgmentSummary {
  return {
    judgment_id: 'j-1',
    status: 'succeeded',
    verdict: 'suspicious',
    risk_score: 64,
    confidence: 0.82,
    recommended_action: 'review',
    trigger_kind: 'policy_decision',
    shadow: false,
    created_at: '2026-11-01T00:10:00Z',
    stale: false,
    ...overrides,
  };
}

function fullJudgment(
  overrides: Partial<RuntimeJudgment> = {},
): RuntimeJudgment {
  return {
    judgment_id: 'j-full',
    alert_id: 'alert-1',
    event_id: 'evt-a',
    status: 'succeeded',
    verdict: 'malicious',
    risk_score: 88,
    confidence: 0.91,
    categories: [],
    evidence: [],
    rationale: '下载后立即执行',
    recommended_action: 'block',
    trigger_kind: 'policy_decision',
    shadow: false,
    cache_hit: false,
    input_tokens: 10,
    output_tokens: 20,
    latency_ms: 900,
    created_at: '2026-11-01T00:20:00Z',
    updated_at: '2026-11-01T00:20:00Z',
    ...overrides,
  };
}

function grantJudgment(extra: string[] = []) {
  state.permissions = ['runtime:read', 'runtime:judgment_read', ...extra];
}

const endpoints = {
  items: [{ id: 'ep-1', hostname: 'dev-mac' }],
  next_cursor: null,
};

async function renderPage() {
  await render(
    <AntApp>
      <RuntimeAlertsPage />
    </AntApp>,
  );
}

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  state.permissions = ['runtime:read', 'runtime:triage'];
  api.listAlertDetections.mockResolvedValue({ items: [] });
  api.listRuntimeAlerts.mockResolvedValue({
    items: [alert()],
    total: 1,
    limit: 20,
    offset: 0,
  });
  api.getSessionTrace.mockResolvedValue({
    session: { cwd: '/workspace/demo', os_user_id: 'kye' },
    events: [
      {
        event_id: 'evt-a',
        native_event_name: 'PreToolUse',
        normalized_fields: { cwd: '/workspace/demo' },
        observed_at: '2026-11-01T00:00:00Z',
      },
    ],
    policy_decisions: [],
  });
  api.getSessionEvent.mockResolvedValue({
    event_id: 'evt-a',
    native_event_name: 'PreToolUse',
    observed_at: '2026-11-01T00:00:00Z',
    normalized_fields: {
      cwd: '/workspace/demo',
      tool_name: 'Bash',
      tool_input: { command: 'example-command' },
    },
  });
  api.getAlertConversation.mockResolvedValue({
    alert_id: 'alert-1',
    session_id: 'runtime-s-1',
    items: [],
    next_cursor: '',
    has_more: false,
    coverage: { prompt: 'not_observed' },
    body_access: 'full',
  });
  api.listAlertRuleCatalog.mockResolvedValue(catalog());
  api.listEndpoints.mockResolvedValue(endpoints);
  api.triageRuntimeAlert.mockImplementation(
    async (alertId: string, body: { status: string }) =>
      alert({ alert_id: alertId, status: body.status }),
  );
  judgmentApi.listAlertJudgments.mockResolvedValue([]);
  judgmentApi.getRuntimeJudgment.mockResolvedValue(
    fullJudgment({ rationale: '' }),
  );
  judgmentApi.runAlertJudgment.mockResolvedValue(undefined);
  judgmentApi.submitJudgmentFeedback.mockResolvedValue(undefined);
});

describe('RuntimeAlertsPage', () => {
  it('lists rule, agent, endpoint and effect, then opens the detail drawer', async () => {
    await renderPage();

    await expect.element(page.getByText('高危')).toBeVisible();
    await expect.element(page.getByText('执行危险命令')).toBeVisible();
    await expect.element(page.getByText('rule-1')).toBeVisible();
    await expect.element(page.getByText('Claude Code')).toBeVisible();
    await expect.element(page.getByText('dev-mac')).toBeVisible();
    await expect.element(page.getByText('已阻断')).toBeVisible();
    await expect.element(page.getByText('待处理')).toBeVisible();

    await page.getByRole('button', { name: '详情' }).click();

    await expect.element(page.getByText('已阻断').first()).toBeVisible();
    await expect
      .element(page.getByText('Axivow 在 PreToolUse 阻止了该操作。'))
      .toBeVisible();
    await page.getByRole('tab', { name: '证据与字段' }).click();
    await expect.element(page.getByText('已生效')).toBeVisible();
    await expect.element(page.getByText('命令')).toBeVisible();
    await expect.element(page.getByText('PreToolUse')).toBeVisible();
    await expect
      .element(
        page
          .getByRole('tabpanel', { name: '证据与字段' })
          .getByText('命令命中危险执行规则'),
      )
      .toBeVisible();
    await expect
      .element(
        page
          .getByRole('tabpanel', { name: '证据与字段' })
          .getByText('rm -rf /tmp/demo'),
      )
      .toBeVisible();
    await expect.element(page.getByText('evt-a')).toBeVisible();
    await expect.element(page.getByText('evt-b')).toBeVisible();
    await expect
      .element(
        page.getByRole('tabpanel', { name: '证据与字段' }).getByText('p-v1'),
      )
      .toBeVisible();
    await expect.element(page.getByText('原生会话 ID')).toBeVisible();
    await expect.element(page.getByText('native-s-1')).toBeVisible();
    await expect
      .element(
        page.getByRole('tabpanel', { name: '证据与字段' }).getByText('kye'),
      )
      .toBeVisible();

    const traceLink = page.getByText('查看会话 trace');
    await expect.element(traceLink).toBeVisible();
    expect(traceLink.element().closest('a')?.getAttribute('href')).toBe(
      '/runtime/sessions/runtime-s-1',
    );
    await page.getByRole('tab', { name: '检测规则' }).click();
    await expect
      .element(page.getByText('确定性（deterministic）'))
      .toBeVisible();
    await expect.element(page.getByText('匹配危险命令模式')).toBeVisible();
    await expect.element(page.getByText('仅匹配已知命令模式')).toBeVisible();
  });

  it('opens the alert conversation tab and renders session messages', async () => {
    api.getAlertConversation.mockResolvedValue({
      alert_id: 'alert-1',
      session_id: 'runtime-s-1',
      next_cursor: '',
      has_more: false,
      coverage: { prompt: 'observed' },
      body_access: 'full',
      items: [
        {
          id: 'user:evt-a',
          kind: 'user_message',
          observed_at: '2026-11-01T00:00:00Z',
          text: '请检查这个仓库',
          text_state: 'observed',
        },
        {
          id: 'assistant:evt-b',
          kind: 'assistant_message',
          observed_at: '2026-11-01T00:01:00Z',
          text: '我会先查看目录结构',
          text_state: 'observed',
        },
      ],
    });

    await renderPage();
    await page.getByRole('button', { name: '详情' }).click();
    await page.getByRole('tab', { name: '会话对话' }).click();

    await expect.element(page.getByText('请检查这个仓库')).toBeVisible();
    await expect.element(page.getByText('我会先查看目录结构')).toBeVisible();
    expect(api.getAlertConversation).toHaveBeenCalledWith('alert-1', undefined);
  });

  it('renders critical severity and falls back to IDs when lookups fail', async () => {
    api.listAlertRuleCatalog.mockRejectedValue(new Error('no catalog'));
    api.listEndpoints.mockRejectedValue(new Error('no endpoints'));
    api.listRuntimeAlerts.mockResolvedValue({
      items: [alert({ severity: 'critical', rule_severity: 'critical' })],
      total: 1,
      limit: 20,
      offset: 0,
    });

    await renderPage();

    await expect.element(page.getByText('严重')).toBeVisible();
    await expect.element(page.getByText('rule-1')).toBeVisible();
    await expect.element(page.getByText('ep-1')).toBeVisible();

    await page.getByRole('button', { name: '详情' }).click();
    await expect.element(page.getByText('已阻断').first()).toBeVisible();
    await page.getByRole('tab', { name: '检测规则' }).click();
    await expect.element(page.getByText('未上报检测逻辑。')).toBeVisible();
    await page.getByRole('tab', { name: '告警概览' }).click();
  });

  it('shows the decision action result in the list for observe-mode hits', async () => {
    api.listRuntimeAlerts.mockResolvedValue({
      items: [
        alert({ decision_action: 'would_block', effect_status: 'observed' }),
      ],
      total: 1,
      limit: 20,
      offset: 0,
    });

    await renderPage();

    await expect.element(page.getByText('未实际阻断')).toBeVisible();
  });

  it('shows explicit un-reported states for legacy rows', async () => {
    api.listRuntimeAlerts.mockResolvedValue({
      items: [
        alert({
          rule_id: 'legacy-rule',
          rule_severity: '',
          category: '',
          control_point: '',
          decision_action: '',
          rule_mode: '',
          reason: '',
          evidence: [],
          evidence_event_ids: [],
          effect_status: 'unknown',
          scope: {},
        }),
      ],
      total: 1,
      limit: 20,
      offset: 0,
    });

    await renderPage();
    await expect.element(page.getByText('效果未确认')).toBeVisible();
    await page.getByRole('button', { name: '详情' }).click();

    await expect.element(page.getByText('执行结果未确认')).toBeVisible();
    await expect.element(page.getByText('效果未确认').first()).toBeVisible();
    await page.getByRole('tab', { name: '证据与字段' }).click();
    await expect.element(page.getByText('未上报命中原因。')).toBeVisible();
    await expect.element(page.getByText('未上报证据。')).toBeVisible();
    await page.getByRole('tab', { name: '检测规则' }).click();
    await expect.element(page.getByText('未上报检测逻辑。')).toBeVisible();
    await page.getByRole('tab', { name: '告警概览' }).click();
    await page.getByRole('tab', { name: '证据与字段' }).click();
    await expect.element(page.getByText('legacy-rule').first()).toBeVisible();
    await expect.element(page.getByText('未提供').first()).toBeVisible();
  });

  it('submits a triage decision with a comment', async () => {
    await renderPage();
    await page.getByRole('button', { name: '详情' }).click();
    await expect.element(page.getByText('已阻断').first()).toBeVisible();

    await page.getByRole('tab', { name: '处置' }).click();
    await page
      .getByPlaceholder('记录判断依据、复核结论或后续动作')
      .fill('已确认风险');
    await page.getByRole('button', { name: '保存分诊' }).click();

    await expect.poll(() => api.triageRuntimeAlert.mock.calls.length).toBe(1);
    expect(api.triageRuntimeAlert).toHaveBeenCalledWith('alert-1', {
      status: 'open',
      comment: '已确认风险',
    });
    await expect.element(page.getByText('分诊已保存')).toBeVisible();
  });

  it('disables triage without runtime:triage', async () => {
    state.permissions = ['runtime:read'];
    await renderPage();
    await page.getByRole('button', { name: '详情' }).click();

    await page.getByRole('tab', { name: '处置' }).click();
    await expect
      .element(page.getByText('当前账号缺少 runtime:triage 权限'))
      .toBeVisible();
    await expect
      .element(page.getByRole('button', { name: '保存分诊' }))
      .toBeDisabled();
  });

  it('shows an explicit empty state instead of implying safety', async () => {
    api.listRuntimeAlerts.mockResolvedValue({
      items: [],
      total: 0,
      limit: 20,
      offset: 0,
    });
    await renderPage();

    await expect.element(page.getByText('没有符合条件的告警。')).toBeVisible();
  });

  it('shows the failure reason and a retry action', async () => {
    api.listRuntimeAlerts.mockRejectedValue(new Error('backend down'));
    await renderPage();

    await expect.element(page.getByText('无法加载运行时告警')).toBeVisible();
    await expect.element(page.getByText('backend down')).toBeVisible();
    const retry = page.getByRole('button', { name: /重\s*试/ });
    await expect.element(retry).toBeVisible();
    await retry.click();
    await expect.poll(() => api.listRuntimeAlerts.mock.calls.length).toBe(2);
  });
});

describe('AI 研判可见性', () => {
  it('hides the judgment column and AI tab without runtime:judgment_read', async () => {
    api.listRuntimeAlerts.mockResolvedValue({
      items: [alert({ judgment: judgment({ verdict: 'malicious' }) })],
      total: 1,
      limit: 20,
      offset: 0,
    });

    await renderPage();
    await expect.element(page.getByText('执行危险命令')).toBeVisible();
    expect(page.getByText('AI 研判').elements()).toHaveLength(0);
    expect(page.getByText('恶意').elements()).toHaveLength(0);

    await page.getByRole('button', { name: '详情' }).click();
    await expect
      .element(page.getByRole('tab', { name: '告警概览' }))
      .toBeVisible();
    expect(page.getByRole('tab', { name: 'AI 研判' }).elements()).toHaveLength(
      0,
    );
    expect(judgmentApi.listAlertJudgments).not.toHaveBeenCalled();
  });

  it('shows failed, undetermined, benign and stale judgment states', async () => {
    grantJudgment();
    api.listRuntimeAlerts.mockResolvedValue({
      items: [
        alert({
          alert_id: 'a-failed',
          judgment: judgment({
            judgment_id: 'j-failed',
            status: 'failed',
            verdict: undefined,
            error_code: 'model_timeout',
          }),
        }),
        alert({
          alert_id: 'a-undetermined',
          judgment: judgment({
            judgment_id: 'j-undetermined',
            status: 'undetermined',
            verdict: undefined,
          }),
        }),
        alert({
          alert_id: 'a-benign',
          judgment: judgment({
            judgment_id: 'j-benign',
            verdict: 'benign',
            risk_score: 4,
            confidence: 0.95,
          }),
        }),
        alert({
          alert_id: 'a-stale',
          judgment: judgment({ judgment_id: 'j-stale', stale: true }),
        }),
      ],
      total: 4,
      limit: 20,
      offset: 0,
    });

    await renderPage();

    await expect.element(page.getByText('研判失败')).toBeVisible();
    await expect.element(page.getByText('model_timeout')).toBeVisible();
    await expect.element(page.getByText('不可判定')).toBeVisible();
    await expect.element(page.getByText('模型未发现风险')).toBeVisible();
    await expect.element(page.getByText('研判早于最近命中')).toBeVisible();
    await expect.element(page.getByText(/风险 4/)).toBeVisible();
  });

  it('shows the AI summary in the overview and opens the judgment tab', async () => {
    grantJudgment(['runtime:judgment_run']);
    judgmentApi.getRuntimeJudgment.mockResolvedValue(
      fullJudgment({ rationale: '命中命令与外联，需要人工复核' }),
    );
    api.listRuntimeAlerts.mockResolvedValue({
      items: [
        alert({
          judgment: judgment({
            stale: true,
          }),
        }),
      ],
      total: 1,
      limit: 20,
      offset: 0,
    });

    await renderPage();
    await page.getByRole('button', { name: '详情' }).click();

    await expect
      .element(page.getByRole('tab', { name: '告警概览' }))
      .toBeVisible();
    await expect.element(page.getByText('查看 AI 研判详情')).toBeVisible();
    await expect
      .element(page.getByText('命中命令与外联，需要人工复核'))
      .toBeVisible();
    await expect.element(page.getByText('可疑').first()).toBeVisible();
    await expect
      .element(page.getByText('研判早于最近命中').first())
      .toBeVisible();
    expect(
      page.getByRole('button', { name: '发起 AI 研判' }).elements(),
    ).toHaveLength(0);

    await page.getByRole('button', { name: '查看 AI 研判详情' }).click();
    await expect.element(page.getByText('尚无 AI 研判')).toBeVisible();
  });

  it('starts a judgment from the overview when none exists', async () => {
    grantJudgment(['runtime:judgment_run']);
    api.listRuntimeAlerts.mockResolvedValue({
      items: [alert({ judgment: null })],
      total: 1,
      limit: 20,
      offset: 0,
    });

    await renderPage();
    await page.getByRole('button', { name: '详情' }).click();
    const start = page.getByRole('button', { name: '发起 AI 研判' });
    await expect.element(start).toBeVisible();
    await start.click();

    await expect
      .poll(() => judgmentApi.runAlertJudgment.mock.calls.length)
      .toBe(1);
    expect(judgmentApi.runAlertJudgment).toHaveBeenCalledWith('alert-1');
    await expect.element(page.getByText('研判中…').first()).toBeVisible();
  });

  it('polls after a manual run until a new judgment appears', async () => {
    grantJudgment(['runtime:judgment_run']);
    judgmentApi.listAlertJudgments
      .mockResolvedValueOnce([])
      .mockResolvedValue([fullJudgment()]);
    api.listRuntimeAlerts.mockResolvedValue({
      items: [alert({ judgment: null })],
      total: 1,
      limit: 20,
      offset: 0,
    });

    await renderPage();
    await page.getByRole('button', { name: '详情' }).click();
    await page.getByRole('tab', { name: 'AI 研判' }).click();
    await expect.element(page.getByText('尚无 AI 研判')).toBeVisible();

    await page.getByRole('button', { name: '发起 AI 研判' }).click();
    await expect
      .poll(() => judgmentApi.runAlertJudgment.mock.calls.length)
      .toBe(1);
    await expect.element(page.getByText('研判中…').first()).toBeVisible();

    await expect.element(page.getByText('模型结论：恶意')).toBeVisible();
    expect(judgmentApi.listAlertJudgments.mock.calls.length).toBeGreaterThan(1);
  });

  it('distinguishes a disabled judgment service from an empty result', async () => {
    grantJudgment();
    judgmentApi.listAlertJudgments.mockRejectedValue({
      response: {
        status: 503,
        data: { code: 'judgment_unavailable', message: '研判服务未启用' },
      },
    });
    api.listRuntimeAlerts.mockResolvedValue({
      items: [alert({ judgment: null })],
      total: 1,
      limit: 20,
      offset: 0,
    });

    await renderPage();
    await page.getByRole('button', { name: '详情' }).click();
    await page.getByRole('tab', { name: 'AI 研判' }).click();

    await expect
      .element(
        page.getByText('研判服务未启用。联系管理员开启 AI 研判后再查看。'),
      )
      .toBeVisible();
  });
});

describe('告警调查工作区', () => {
  it('loads context lazily and preserves it in full screen', async () => {
    await renderPage();
    await page.getByRole('button', { name: '详情' }).click();
    expect(api.getSessionTrace).not.toHaveBeenCalled();
    await expect
      .element(page.getByText('example-command', { exact: true }))
      .toBeVisible();
    await expect.element(page.getByText('它尝试做什么')).toBeVisible();
    await expect.element(page.getByText('为什么需要关注')).toBeVisible();
    await expect.element(page.getByText('接下来怎么处理')).toBeVisible();
    await Promise.all(
      document
        .getAnimations()
        .map((animation) => animation.finished.catch(() => {})),
    );
    await page.screenshot({
      path: '/Users/kye/Desktop/code/Axivow/frontend/.vitest/axivow-alert-drawer.png',
    });
    await page.getByRole('tab', { name: '关联调查' }).click();
    await expect
      .element(
        page
          .getByRole('tabpanel', { name: '关联调查' })
          .getByText('/workspace/demo'),
      )
      .toBeVisible();
    expect(api.getSessionTrace).toHaveBeenCalledWith('runtime-s-1');
    await page.getByRole('button', { name: /展开完整详情/ }).click();
    await expect
      .element(page.getByRole('button', { name: /收起详情/ }))
      .toBeVisible();
    await expect
      .element(
        page
          .getByRole('tabpanel', { name: '关联调查' })
          .getByText('/workspace/demo'),
      )
      .toBeVisible();
    await page.getByRole('button', { name: 'evt-a', exact: true }).click();
    await expect
      .element(
        page
          .getByRole('tabpanel', { name: '关联调查' })
          .getByText(/example-command/),
      )
      .toBeVisible();
    expect(api.getSessionEvent).toHaveBeenCalledWith('runtime-s-1', 'evt-a');
    await Promise.all(
      document
        .getAnimations()
        .map((animation) => animation.finished.catch(() => {})),
    );
    await page.screenshot({
      path: '/Users/kye/Desktop/code/Axivow/frontend/.vitest/axivow-alert-investigation.png',
    });
    await page.viewport(390, 844);
    await expect
      .poll(() =>
        Math.round(
          page.getByRole('dialog').element().getBoundingClientRect().width,
        ),
      )
      .toBe(390);
    await Promise.all(
      document
        .getAnimations()
        .map((animation) => animation.finished.catch(() => {})),
    );
    await page.screenshot({
      path: '/Users/kye/Desktop/code/Axivow/frontend/.vitest/axivow-alert-mobile.png',
    });
  });
  it('never uses a native ID to fetch internal session data', async () => {
    api.listRuntimeAlerts.mockResolvedValue({
      items: [alert({ scope: { session_id: 'native-only' } })],
      total: 1,
    });
    await renderPage();
    await page.getByRole('button', { name: '详情' }).click();
    await page.getByRole('tab', { name: '关联调查' }).click();
    await expect.element(page.getByText('未关联内部会话')).toBeVisible();
    expect(api.getSessionTrace).not.toHaveBeenCalled();
  });
});

describe('RuntimeAlertsPage AI-only detection basis', () => {
  it('shows why an AI-only alert hit instead of an empty rule label', async () => {
    api.listRuntimeAlerts.mockResolvedValue({
      items: [
        alert({
          alert_id: 'alert-ai',
          protection_id: 'runtime.ai-context',
          rule_id: '',
          category: 'prompt_injection',
          decision_action: 'would_block',
          effect_status: 'not_applied',
          detection: {
            source: 'ai',
            shadow: false,
            source_label: 'AI 上下文命中',
            source_note: '模型基于会话上下文命中；没有规则命中，AI 结论不能单独表示已阻断。',
            display_title: 'AI 上下文：凭据窃取与外传',
            basis_title: '凭据窃取与外传',
            name: '凭据窃取与外传',
            category: 'prompt_injection',
            category_label: '提示词注入',
            reason: '模型识别到会话正在读取凭证并外传',
            hit_object: '会话上下文',
            evidence_label: 'AI 研判依据',
            empty_evidence_note:
              '该告警由会话上下文研判命中，没有单条工具证据；请查看 AI 研判理由与会话对话。',
            reason_label: '查看 AI 研判摘要',
            explanation:
              'AI 上下文研判判定为「凭据窃取与外传」。判定依据是跨事件的会话上下文，而不是单条确定性规则。',
          },
          rule_severity: 'critical',
          severity: 'critical',
        }),
      ],
      total: 1,
      limit: 20,
      offset: 0,
    })
    await renderPage()

    await expect
      .element(page.getByRole('columnheader', { name: '检测依据' }))
      .toBeVisible()
    await expect.element(page.getByText('AI 上下文命中')).toBeVisible()
    await expect.element(page.getByText('提示词注入').first()).toBeVisible()
    await expect.element(page.getByText('凭据窃取与外传')).toBeVisible()
    await expect.element(page.getByText('无规则命中')).not.toBeInTheDocument()
  })
})
