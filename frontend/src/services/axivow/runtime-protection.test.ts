import { beforeEach, describe, expect, it, vi } from 'vitest';

const http = vi.hoisted(() => ({
  request: vi.fn(),
}));

vi.mock('@umijs/max', () => ({
  request: http.request,
}));

const api = vi.hoisted(() => ({
  getCsrfToken: vi.fn(() => 'test-csrf-token'),
  setCsrfToken: vi.fn(),
}));

vi.mock('@/services/ant-design-pro/api', () => api);

import type {
  BuiltinRule,
  ProductSupport,
  ProductSupportStatus,
  RuntimeRule,
} from './runtime-protection';
import {
  builtinRuleAllowlistEmpty,
  builtinRuleBlockDisabledReason,
  builtinRuleBlockUnverified,
  builtinRuleCapability,
  builtinRuleOverrides,
  builtinRuleParamErrors,
  builtinRuleValidationIssues,
  defaultBuiltinRuleParams,
  effectiveBuiltinRuleMode,
  effectiveRuleMode,
  getRuntimeProtection,
  normalizeBuiltinRules,
  normalizeProductSupport,
  normalizeRuleDetection,
  normalizeRuleGuidance,
  normalizeRuleMode,
  normalizeRuntimeProtectionConfig,
  productSupportCanBlock,
  publishRuntimeProtection,
  saveRuntimeProtection,
} from './runtime-protection';

function rule(overrides: Partial<RuntimeRule> = {}): RuntimeRule {
  return {
    id: 'rule-1',
    priority: 100,
    event: 'PreToolUse',
    field: 'tool_input',
    detector: 'secret.api_key',
    action: 'deny',
    ...overrides,
  };
}

function builtin(overrides: Partial<BuiltinRule> = {}): BuiltinRule {
  return {
    id: 'rt.command.download_exec',
    category: 'command',
    title: '远程代码执行 · 下载执行',
    description: '',
    control_points: ['PreToolUse'],
    default_mode: 'observe',
    severity: 'high',
    implemented: true,
    configurable: true,
    enabled: true,
    mode: '',
    source: 'default',
    ...overrides,
  };
}

function ps(
  product: string,
  status: ProductSupportStatus,
  reason = '',
): ProductSupport {
  return { product, status, control_points: [], reason };
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe('normalizeRuleMode', () => {
  it('keeps the contract values and maps everything else to inherit', () => {
    expect(normalizeRuleMode('observe')).toBe('observe');
    expect(normalizeRuleMode('block')).toBe('block');
    expect(normalizeRuleMode('')).toBe('');
    expect(normalizeRuleMode(undefined)).toBe('');
    expect(normalizeRuleMode('audit')).toBe('');
  });
});

describe('effectiveRuleMode', () => {
  it('inherits the global mode when the rule has no mode', () => {
    expect(effectiveRuleMode(rule(), 'observe')).toBe('observe');
    expect(effectiveRuleMode(rule({ mode: '' }), 'block')).toBe('block');
  });

  it('lets a rule override the global mode in both directions', () => {
    expect(effectiveRuleMode(rule({ mode: 'observe' }), 'block')).toBe(
      'observe',
    );
    expect(effectiveRuleMode(rule({ mode: 'block' }), 'observe')).toBe('block');
  });
});

describe('getRuntimeProtection', () => {
  it('reads the runtime endpoint and keeps only runtime fields', async () => {
    http.request.mockResolvedValue({
      policy_id: 'pol-runtime',
      policy_name: '运行时防护',
      mode: 'block',
      status: 'block_published',
      current_revision: 7,
      scope: { products: ['claude-code'] },
      builtin_rules: [builtin({ mode: 'block', source: 'policy' })],
      // 过渡期 Backend 仍可能带出敏感信息字段；运行时模块必须丢弃。
      detectors: [{ category: 'secret.api_key' }],
      rules: [{ id: 'rule-1' }],
    });

    const config = await getRuntimeProtection();

    expect(http.request).toHaveBeenCalledWith('/api/v1/runtime-protection', {
      method: 'GET',
    });
    expect(config).toMatchObject({
      policy_id: 'pol-runtime',
      policy_name: '运行时防护',
      mode: 'block',
      status: 'block_published',
      current_revision: 7,
      scope: { products: ['claude-code'] },
    });
    expect(config.builtin_rules?.[0].mode).toBe('block');
    expect(config).not.toHaveProperty('detectors');
    expect(config).not.toHaveProperty('rules');
  });

  it('falls back to observe for an unknown mode and omits a missing catalog', async () => {
    http.request.mockResolvedValue({
      policy_id: '',
      mode: 'audit',
      status: 'draft',
      current_revision: 0,
    });

    const config = await getRuntimeProtection();
    expect(config.mode).toBe('observe');
    expect(config.builtin_rules).toBeUndefined();
  });
});

describe('normalizeRuntimeProtectionConfig', () => {
  it('drops sensitive sections and normalizes scope products', () => {
    const config = normalizeRuntimeProtectionConfig({
      policy_id: 'pol-1',
      mode: 'block',
      current_revision: 2,
      scope: { products: ['claude-code', ' claude-code ', '', 7] },
      detectors: [],
      rules: [],
      builtin_rules: [{ id: 'rt.command.download_exec' }],
    });

    expect(config.scope).toEqual({ products: ['claude-code'] });
    expect(config.builtin_rules).toHaveLength(1);
    expect(config).not.toHaveProperty('detectors');
    expect(config).not.toHaveProperty('rules');
  });
});

describe('saveRuntimeProtection', () => {
  it('submits only mode, scope and builtin_rules to the runtime endpoint', async () => {
    http.request.mockResolvedValue({
      policy_id: 'pol-runtime',
      revision: 2,
      hash: 'abc',
      yaml: '',
    });
    const result = await saveRuntimeProtection({
      mode: 'block',
      scope: { products: ['claude-code'] },
      builtinRules: [
        { id: 'rt.command.download_exec', enabled: true, mode: 'block' },
      ],
    });

    expect(http.request).toHaveBeenCalledWith('/api/v1/runtime-protection', {
      method: 'PUT',
      data: {
        mode: 'block',
        scope: { products: ['claude-code'] },
        builtin_rules: [
          { id: 'rt.command.download_exec', enabled: true, mode: 'block' },
        ],
      },
      headers: { 'X-CSRF-Token': 'test-csrf-token' },
    });
    const payload = http.request.mock.calls[0][1].data;
    expect(payload).not.toHaveProperty('detectors');
    expect(payload).not.toHaveProperty('rules');
    expect(result.revision).toBe(2);
  });

  it('omits scope when the caller does not provide it', async () => {
    http.request.mockResolvedValue({
      policy_id: 'pol-runtime',
      revision: 3,
      hash: 'def',
      yaml: '',
    });

    await saveRuntimeProtection({ mode: 'observe', builtinRules: [] });

    const payload = http.request.mock.calls[0][1].data;
    expect(payload).toEqual({ mode: 'observe', builtin_rules: [] });
    expect(payload).not.toHaveProperty('scope');
  });
});

describe('normalizeBuiltinRules', () => {
  it('returns undefined when the backend does not return builtin_rules', () => {
    expect(normalizeBuiltinRules(undefined)).toBeUndefined();
    expect(normalizeBuiltinRules(null)).toBeUndefined();
    expect(normalizeBuiltinRules({})).toBeUndefined();
  });

  it('normalizes defaults and drops entries without an id', () => {
    const parsed = normalizeBuiltinRules([
      undefined,
      {},
      { id: '' },
      { id: 'rt.path.sensitive_read' },
      {
        id: 'rt.command.privilege',
        category: 'command',
        title: '提权命令',
        control_points: ['PreToolUse', 7],
        default_mode: 'block',
        severity: 'critical',
        implemented: true,
        enabled: false,
        mode: 'block',
        source: 'policy',
      },
      { id: 'rt.injection.role_marker', implemented: true, mode: 'audit' },
    ]);

    expect(parsed).toHaveLength(3);
    expect(parsed?.[0]).toMatchObject({
      id: 'rt.path.sensitive_read',
      title: 'rt.path.sensitive_read',
      control_points: [],
      default_mode: 'observe',
      implemented: false,
      configurable: false,
      enabled: true,
      mode: '',
      source: '',
    });
    expect(parsed?.[1]).toMatchObject({
      id: 'rt.command.privilege',
      control_points: ['PreToolUse'],
      default_mode: 'block',
      implemented: true,
      enabled: false,
      // 与 default_mode 等价的覆盖会被保存端丢弃，这里同样折算为跟随默认。
      mode: '',
      source: 'policy',
    });
    expect(parsed?.[2]).toMatchObject({
      id: 'rt.injection.role_marker',
      mode: '',
      enabled: true,
      configurable: true,
    });
  });
  it('treats source=default as follow-default regardless of the sent mode', () => {
    const parsed = normalizeBuiltinRules([
      {
        id: 'rt.command.download_exec',
        implemented: true,
        default_mode: 'observe',
        source: 'default',
        mode: 'observe',
      },
      {
        id: 'rt.command.privilege',
        implemented: true,
        default_mode: 'observe',
        source: 'default',
        mode: 'block',
      },
      {
        id: 'rt.path.sensitive_read',
        implemented: true,
        source: 'policy',
        mode: 'block',
      },
      {
        id: 'rt.egress.userinfo',
        implemented: true,
        source: 'policy',
        mode: '',
      },
    ]);

    expect(parsed?.map((rule) => rule.mode)).toEqual(['', '', 'block', '']);
  });

  it('keeps reported detection and omits invalid detection', () => {
    const parsed = normalizeBuiltinRules([
      {
        id: 'rt.injection.classifier',
        detection: {
          method: 'heuristic',
          signals: ['指令覆盖 0.60'],
          limitations: ['不是神经网络'],
        },
      },
      {
        id: 'rt.injection.hidden_unicode',
        detection: { method: 'neural', signals: ['零宽字符'] },
      },
      { id: 'rt.command.privilege' },
    ]);

    expect(parsed?.[0].detection).toEqual({
      method: 'heuristic',
      signals: ['指令覆盖 0.60'],
      limitations: ['不是神经网络'],
    });
    // 未知方法不猜测，按未上报处理。
    expect(parsed?.[1].detection).toBeUndefined();
    expect(parsed?.[2].detection).toBeUndefined();
  });
});

describe('normalizeRuleDetection', () => {
  it('keeps the contract methods and normalizes signal lists', () => {
    expect(
      normalizeRuleDetection({
        method: 'deterministic',
        signals: [' 零宽字符 ', '零宽字符', '', 7, 'bidi 控制字符'],
        limitations: [' U+FEFF/软连字符可能误报 '],
      }),
    ).toEqual({
      method: 'deterministic',
      signals: ['零宽字符', 'bidi 控制字符'],
      limitations: ['U+FEFF/软连字符可能误报'],
    });
  });

  it('returns undefined for missing or unknown methods', () => {
    expect(normalizeRuleDetection(undefined)).toBeUndefined();
    expect(normalizeRuleDetection(null)).toBeUndefined();
    expect(normalizeRuleDetection({ signals: ['x'] })).toBeUndefined();
    expect(
      normalizeRuleDetection({ method: 'neural', signals: ['x'] }),
    ).toBeUndefined();
  });

  it('keeps a reported method with empty lists', () => {
    expect(normalizeRuleDetection({ method: 'heuristic' })).toEqual({
      method: 'heuristic',
      signals: [],
      limitations: [],
    });
  });
});

describe('effectiveBuiltinRuleMode', () => {
  it('uses the override mode and falls back to the rule default', () => {
    expect(
      effectiveBuiltinRuleMode(
        builtin({ mode: 'block', default_mode: 'observe' }),
      ),
    ).toBe('block');
    expect(
      effectiveBuiltinRuleMode(builtin({ mode: '', default_mode: 'block' })),
    ).toBe('block');
    expect(effectiveBuiltinRuleMode(builtin({ mode: 'observe' }))).toBe(
      'observe',
    );
  });
});

describe('builtinRuleOverrides', () => {
  it('omits rules kept at their defaults', () => {
    expect(builtinRuleOverrides([builtin()])).toEqual([]);
    expect(
      builtinRuleOverrides([
        builtin({ mode: 'observe', default_mode: 'observe' }),
      ]),
    ).toEqual([]);
  });

  it('submits disabled rules and mode overrides', () => {
    const overrides = builtinRuleOverrides([
      builtin({ id: 'rt.command.download_exec', mode: 'block' }),
      builtin({
        id: 'rt.path.sensitive_read',
        enabled: false,
        mode: 'observe',
      }),
      builtin({
        id: 'rt.egress.userinfo',
        default_mode: 'block',
        mode: 'observe',
      }),
    ]);

    expect(overrides).toEqual([
      { id: 'rt.command.download_exec', enabled: true, mode: 'block' },
      { id: 'rt.path.sensitive_read', enabled: false, mode: 'observe' },
      { id: 'rt.egress.userinfo', enabled: true, mode: 'observe' },
    ]);
  });

  it('never submits unimplemented or non-configurable rules', () => {
    const overrides = builtinRuleOverrides([
      builtin({
        id: 'rt.injection.classifier',
        implemented: false,
        configurable: false,
        enabled: true,
        mode: 'block',
      }),
      builtin({
        id: 'rt.command.privilege',
        implemented: true,
        configurable: false,
        enabled: false,
        mode: 'block',
      }),
    ]);

    expect(overrides).toEqual([]);
  });
});

describe('publishRuntimeProtection', () => {
  it('publishes the runtime policy with the requested mode', async () => {
    http.request.mockResolvedValue({ status: 'observe_published' });

    await publishRuntimeProtection('observe');

    expect(http.request).toHaveBeenCalledWith(
      '/api/v1/runtime-protection/publish',
      {
        method: 'POST',
        data: { mode: 'observe' },
        headers: { 'X-CSRF-Token': 'test-csrf-token' },
      },
    );
  });
});

describe('builtin rule params', () => {
  it('declares contract defaults for the five M3b and three M5c rules', () => {
    expect(defaultBuiltinRuleParams('rt.mcp.tool_policy')).toEqual({
      allowedServers: [],
      allowedTools: [],
    });
    expect(defaultBuiltinRuleParams('rt.model.switch_allowlist')).toEqual({
      allowedModels: [],
    });
    expect(defaultBuiltinRuleParams('rt.session.taint')).toEqual({
      ttlSeconds: 1800,
    });
    expect(defaultBuiltinRuleParams('rt.resource.abuse')).toEqual({
      maxEventsPerMinute: 120,
    });
    expect(defaultBuiltinRuleParams('rt.injection.classifier')).toEqual({
      threshold: 0.6,
    });
    expect(defaultBuiltinRuleParams('rt.session.goal_drift')).toEqual({});
    expect(defaultBuiltinRuleParams('rt.session.delegation')).toEqual({
      maxDepth: 3,
    });
    expect(defaultBuiltinRuleParams('rt.model.usage_budget')).toEqual({
      maxTokens: 1000000,
      maxCostUsd: 5,
    });
    expect(
      defaultBuiltinRuleParams('rt.command.download_exec'),
    ).toBeUndefined();
  });

  it('fills defaults, trims tags and drops invalid or out-of-range values', () => {
    const parsed = normalizeBuiltinRules([
      {
        id: 'rt.mcp.tool_policy',
        implemented: true,
        params: {
          allowedServers: [' github ', 'github', '', 7],
          allowedTools: 'not-a-list',
          unknownKey: true,
        },
      },
      {
        id: 'rt.session.taint',
        implemented: true,
        params: { ttlSeconds: 10 },
      },
      {
        id: 'rt.resource.abuse',
        implemented: true,
        params: { maxEventsPerMinute: 240.5 },
      },
      {
        id: 'rt.injection.classifier',
        implemented: true,
        params: { threshold: 0.9 },
      },
      {
        id: 'rt.command.download_exec',
        implemented: true,
        params: { future: 'kept' },
      },
    ]);

    expect(parsed?.[0].params).toEqual({
      allowedServers: ['github'],
      allowedTools: [],
    });
    // 越界/非整数回退到契约默认值，不把非法值带入保存。
    expect(parsed?.[1].params).toEqual({ ttlSeconds: 1800 });
    expect(parsed?.[2].params).toEqual({ maxEventsPerMinute: 120 });
    expect(parsed?.[3].params).toEqual({ threshold: 0.9 });
    // 没有参数契约的规则原样保留后端参数。
    expect(parsed?.[4].params).toEqual({ future: 'kept' });
  });

  it('normalizes M5c session and usage budget params', () => {
    const parsed = normalizeBuiltinRules([
      { id: 'rt.session.goal_drift', implemented: true, params: {} },
      {
        id: 'rt.session.delegation',
        implemented: true,
        params: { maxDepth: 11 },
      },
      {
        id: 'rt.session.delegation',
        implemented: true,
        params: { maxDepth: 5 },
      },
      {
        id: 'rt.model.usage_budget',
        implemented: true,
        params: { maxTokens: 999, maxCostUsd: 0 },
      },
      {
        id: 'rt.model.usage_budget',
        implemented: true,
        params: { maxTokens: 2000000, maxCostUsd: 12.5 },
      },
    ]);

    // 无参数规则不会带入任何字段。
    expect(parsed?.[0].params).toEqual({});
    // 越界/非整数回退到契约默认；合法值原样保留。
    expect(parsed?.[1].params).toEqual({ maxDepth: 3 });
    expect(parsed?.[2].params).toEqual({ maxDepth: 5 });
    expect(parsed?.[3].params).toEqual({ maxTokens: 1000000, maxCostUsd: 5 });
    expect(parsed?.[4].params).toEqual({
      maxTokens: 2000000,
      maxCostUsd: 12.5,
    });
  });

  it('submits params only when they differ from defaults', () => {
    expect(
      builtinRuleOverrides([
        builtin({
          id: 'rt.mcp.tool_policy',
          params: { allowedServers: [], allowedTools: [] },
        }),
        builtin({ id: 'rt.session.taint', params: { ttlSeconds: 1800 } }),
      ]),
    ).toEqual([]);

    expect(
      builtinRuleOverrides([
        builtin({
          id: 'rt.mcp.tool_policy',
          params: {
            allowedServers: ['github', 'internal-*'],
            allowedTools: [],
          },
        }),
        builtin({ id: 'rt.session.taint', params: { ttlSeconds: 900 } }),
      ]),
    ).toEqual([
      {
        id: 'rt.mcp.tool_policy',
        enabled: true,
        mode: '',
        params: { allowedServers: ['github', 'internal-*'], allowedTools: [] },
      },
      {
        id: 'rt.session.taint',
        enabled: true,
        mode: '',
        params: { ttlSeconds: 900 },
      },
    ]);
  });

  it('treats allowlist order as insignificant', () => {
    expect(
      builtinRuleOverrides([
        builtin({
          id: 'rt.model.switch_allowlist',
          params: { allowedModels: ['b', 'a'] },
        }),
      ]),
    ).toEqual([
      {
        id: 'rt.model.switch_allowlist',
        enabled: true,
        mode: '',
        params: { allowedModels: ['b', 'a'] },
      },
    ]);
  });

  it('submits M5c params together with the rule override', () => {
    expect(
      builtinRuleOverrides([
        builtin({ id: 'rt.session.goal_drift', params: {} }),
        builtin({
          id: 'rt.session.delegation',
          params: { maxDepth: 3 },
        }),
        builtin({
          id: 'rt.model.usage_budget',
          params: { maxTokens: 1000000, maxCostUsd: 5 },
        }),
      ]),
    ).toEqual([]);

    expect(
      builtinRuleOverrides([
        builtin({
          id: 'rt.session.delegation',
          mode: 'observe',
          params: { maxDepth: 5 },
        }),
        builtin({
          id: 'rt.model.usage_budget',
          mode: 'block',
          params: { maxTokens: 2000000, maxCostUsd: 12.5 },
        }),
      ]),
    ).toEqual([
      {
        id: 'rt.session.delegation',
        enabled: true,
        mode: 'observe',
        params: { maxDepth: 5 },
      },
      {
        id: 'rt.model.usage_budget',
        enabled: true,
        mode: 'block',
        params: { maxTokens: 2000000, maxCostUsd: 12.5 },
      },
    ]);
  });

  it('validates ranges, integer constraints and block preconditions', () => {
    const taint = {
      id: 'rt.session.taint',
      enabled: true,
      mode: '' as const,
      default_mode: 'observe' as const,
    };
    expect(
      builtinRuleParamErrors({ ...taint, params: { ttlSeconds: 30 } }),
    ).toEqual({ ttlSeconds: '取值范围 60–86400' });
    expect(
      builtinRuleParamErrors({ ...taint, params: { ttlSeconds: 900.5 } }),
    ).toEqual({ ttlSeconds: '请输入整数' });
    expect(
      builtinRuleParamErrors({ ...taint, params: { ttlSeconds: null } }),
    ).toEqual({ ttlSeconds: '请输入数字' });
    expect(
      builtinRuleParamErrors({ ...taint, params: { ttlSeconds: 900 } }),
    ).toEqual({});

    const classifier = {
      id: 'rt.injection.classifier',
      enabled: true,
      mode: '' as const,
      default_mode: 'observe' as const,
    };
    expect(
      builtinRuleParamErrors({ ...classifier, params: { threshold: 1.2 } }),
    ).toEqual({ threshold: '取值范围 0–1' });
    expect(
      builtinRuleParamErrors({ ...classifier, params: { threshold: 0.75 } }),
    ).toEqual({});

    const mcp = {
      id: 'rt.mcp.tool_policy',
      enabled: true,
      mode: '' as const,
      default_mode: 'observe' as const,
    };
    // 空 allowlist 只观察，block 前置条件不通过。
    expect(
      builtinRuleParamErrors({
        ...mcp,
        params: { allowedServers: [], allowedTools: [] },
      }),
    ).toEqual({});
    expect(
      builtinRuleParamErrors({
        ...mcp,
        mode: 'block',
        params: { allowedServers: [], allowedTools: [] },
      }),
    ).toEqual({
      block: '设置为拦截前，至少填写一项 allowedServers / allowedTools',
    });
    expect(
      builtinRuleParamErrors({
        ...mcp,
        mode: 'block',
        params: { allowedServers: [], allowedTools: ['github_search'] },
      }),
    ).toEqual({});

    const model = {
      id: 'rt.model.switch_allowlist',
      enabled: true,
      mode: 'block' as const,
      default_mode: 'observe' as const,
    };
    expect(
      builtinRuleParamErrors({ ...model, params: { allowedModels: [] } }),
    ).toEqual({
      block: 'PreModelSwitch 未验证，仅观察，不能设置为拦截',
    });
    // PreModelSwitch 不是已验证同步点：即使配置 allowlist 也不能拦截。
    expect(
      builtinRuleParamErrors({
        ...model,
        params: { allowedModels: ['claude-sonnet-*'] },
      }),
    ).toEqual({
      block: 'PreModelSwitch 未验证，仅观察，不能设置为拦截',
    });

    const delegation = {
      id: 'rt.session.delegation',
      enabled: true,
      mode: '' as const,
      default_mode: 'observe' as const,
    };
    expect(
      builtinRuleParamErrors({ ...delegation, params: { maxDepth: 0 } }),
    ).toEqual({ maxDepth: '取值范围 1–10' });
    expect(
      builtinRuleParamErrors({ ...delegation, params: { maxDepth: 2.5 } }),
    ).toEqual({ maxDepth: '请输入整数' });
    expect(
      builtinRuleParamErrors({ ...delegation, params: { maxDepth: 5 } }),
    ).toEqual({});
    // ModsAgentSpawn 不是同步点：即使参数合法也不能拦截。
    expect(
      builtinRuleParamErrors({
        ...delegation,
        mode: 'block',
        params: { maxDepth: 5 },
      }),
    ).toEqual({ block: '仅观察：ModsAgentSpawn 非同步控制点，不能设置为拦截' });

    const usage = {
      id: 'rt.model.usage_budget',
      enabled: true,
      mode: 'block' as const,
      default_mode: 'observe' as const,
    };
    expect(
      builtinRuleParamErrors({
        ...usage,
        params: { maxTokens: 999, maxCostUsd: 5 },
      }),
    ).toEqual({ maxTokens: '取值范围 1000–100000000' });
    expect(
      builtinRuleParamErrors({
        ...usage,
        params: { maxTokens: 1000000, maxCostUsd: 0.001 },
      }),
    ).toEqual({ maxCostUsd: '取值范围 0.01–1000' });
    expect(
      builtinRuleParamErrors({
        ...usage,
        params: { maxTokens: 1000000, maxCostUsd: 1000 },
      }),
    ).toEqual({});
    // PreToolUse 是已验证同步点，usage_budget 可以拦截。
    expect(
      builtinRuleParamErrors({
        id: 'rt.session.goal_drift',
        enabled: true,
        mode: 'block',
        default_mode: 'observe',
        params: {},
      }),
    ).toEqual({});
  });

  it('reports block eligibility for the MCP and model rules', () => {
    expect(
      builtinRuleBlockDisabledReason(
        builtin({
          id: 'rt.mcp.tool_policy',
          params: { allowedServers: [], allowedTools: [] },
        }),
      ),
    ).toBe('未配置 allowlist，只能观察');
    expect(
      builtinRuleBlockDisabledReason(
        builtin({
          id: 'rt.mcp.tool_policy',
          params: { allowedServers: ['github'], allowedTools: [] },
        }),
      ),
    ).toBeNull();
    expect(
      builtinRuleBlockDisabledReason(
        builtin({
          id: 'rt.model.switch_allowlist',
          params: { allowedModels: ['claude-sonnet-*'] },
        }),
      ),
    ).toBe('PreModelSwitch 未验证，仅观察');
    expect(
      builtinRuleBlockDisabledReason(
        builtin({ id: 'rt.session.taint', params: { ttlSeconds: 1800 } }),
      ),
    ).toBeNull();
    expect(
      builtinRuleBlockUnverified(builtin({ id: 'rt.model.switch_allowlist' })),
    ).toBe(true);
    expect(
      builtinRuleBlockUnverified(builtin({ id: 'rt.mcp.tool_policy' })),
    ).toBe(false);
    expect(
      builtinRuleBlockDisabledReason(
        builtin({
          id: 'rt.session.delegation',
          params: { maxDepth: 3 },
        }),
      ),
    ).toBe('仅观察：ModsAgentSpawn 非同步控制点');
    expect(
      builtinRuleBlockUnverified(builtin({ id: 'rt.session.delegation' })),
    ).toBe(true);
    expect(
      builtinRuleBlockDisabledReason(
        builtin({
          id: 'rt.model.usage_budget',
          params: { maxTokens: 1000000, maxCostUsd: 5 },
        }),
      ),
    ).toBeNull();
    expect(
      builtinRuleBlockDisabledReason(
        builtin({ id: 'rt.session.goal_drift', params: {} }),
      ),
    ).toBeNull();
    expect(
      builtinRuleBlockUnverified(builtin({ id: 'rt.model.usage_budget' })),
    ).toBe(false);
  });

  it('reports empty allowlists and aggregates issues for implemented rules', () => {
    const emptyMcp = builtin({
      id: 'rt.mcp.tool_policy',
      params: defaultBuiltinRuleParams('rt.mcp.tool_policy'),
    });
    expect(builtinRuleAllowlistEmpty(emptyMcp)).toBe(true);
    expect(
      builtinRuleAllowlistEmpty(
        builtin({
          id: 'rt.mcp.tool_policy',
          params: { allowedServers: ['github'], allowedTools: [] },
        }),
      ),
    ).toBe(false);
    expect(
      builtinRuleAllowlistEmpty(
        builtin({ id: 'rt.session.taint', params: { ttlSeconds: 60 } }),
      ),
    ).toBe(false);

    const issues = builtinRuleValidationIssues([
      builtin({
        id: 'rt.session.taint',
        params: { ttlSeconds: 10 },
      }),
      builtin({
        id: 'rt.injection.classifier',
        params: { threshold: 2 },
      }),
      builtin({
        id: 'rt.injection.classifier',
        implemented: false,
        configurable: false,
        params: { threshold: 9 },
      }),
    ]);
    expect(issues).toEqual([
      {
        ruleId: 'rt.session.taint',
        field: 'ttlSeconds',
        message: '取值范围 60–86400',
      },
      {
        ruleId: 'rt.injection.classifier',
        field: 'threshold',
        message: '取值范围 0–1',
      },
    ]);
  });
});

describe('product support', () => {
  it('normalizes statuses, drops invalid entries and never upgrades to block', () => {
    expect(normalizeProductSupport(undefined)).toBeUndefined();
    expect(normalizeProductSupport({})).toBeUndefined();

    expect(
      normalizeProductSupport([
        {
          product: 'claude-code',
          status: 'block',
          control_points: ['PreToolUse', 7],
          reason: '',
        },
        { product: ' codex ', status: 'audit', reason: 7 },
        { product: '', status: 'block' },
        { product: 'claude-code', status: 'unsupported' },
        null,
      ]),
    ).toEqual([
      {
        product: 'claude-code',
        status: 'block',
        control_points: ['PreToolUse'],
        reason: '',
      },
      // 未知状态降级为 unknown，不得显示为可拦截。
      { product: 'codex', status: 'unknown', control_points: [], reason: '' },
    ]);
  });

  it('keeps product_support from the catalog and distinguishes unreported rules', () => {
    const parsed = normalizeBuiltinRules([
      {
        id: 'rt.command.download_exec',
        implemented: true,
        product_support: [
          {
            product: 'claude-code',
            status: 'block',
            control_points: ['PreToolUse'],
            reason: '',
          },
        ],
      },
      { id: 'rt.path.sensitive_read', implemented: true },
    ]);

    expect(parsed?.[0].product_support).toEqual([
      {
        product: 'claude-code',
        status: 'block',
        control_points: ['PreToolUse'],
        reason: '',
      },
    ]);
    // 未上报与明确无产品不同：未上报时字段缺省。
    expect(parsed?.[1].product_support).toBeUndefined();
  });

  it('detects whether any product can block', () => {
    expect(productSupportCanBlock(builtin())).toBeUndefined();
    expect(productSupportCanBlock(builtin({ product_support: [] }))).toBe(
      false,
    );
    expect(
      productSupportCanBlock(
        builtin({ product_support: [ps('claude-code', 'observe')] }),
      ),
    ).toBe(false);
    expect(
      productSupportCanBlock(
        builtin({
          product_support: [ps('claude-code', 'unknown'), ps('codex', 'block')],
        }),
      ),
    ).toBe(true);
  });

  it('disables block and reports the reason when no product supports it', () => {
    expect(
      builtinRuleBlockDisabledReason(
        builtin({
          id: 'rt.session.taint',
          product_support: [ps('claude-code', 'observe')],
        }),
      ),
    ).toBe('没有产品在已验证同步点支持拦截');
    expect(
      builtinRuleBlockDisabledReason(
        builtin({
          id: 'rt.session.taint',
          product_support: [ps('claude-code', 'observe'), ps('codex', 'block')],
        }),
      ),
    ).toBeNull();
    // 旧 Backend 未上报时保持原有参数前置条件判断。
    expect(
      builtinRuleBlockDisabledReason(
        builtin({ id: 'rt.model.switch_allowlist', params: {} }),
      ),
    ).toBe('PreModelSwitch 未验证，仅观察');
  });

  it('classifies rules into block / observe / unknown', () => {
    // 未上报：退回参数前置条件，不冒充“未验证”。
    expect(builtinRuleCapability(builtin({ id: 'rt.session.taint' }))).toBe(
      'block',
    );
    expect(
      builtinRuleCapability(builtin({ id: 'rt.model.switch_allowlist' })),
    ).toBe('observe');

    expect(
      builtinRuleCapability(
        builtin({
          id: 'rt.session.taint',
          product_support: [ps('claude-code', 'block')],
        }),
      ),
    ).toBe('block');
    expect(
      builtinRuleCapability(
        builtin({
          id: 'rt.session.taint',
          product_support: [ps('claude-code', 'observe')],
        }),
      ),
    ).toBe('observe');
    // 未验证/不支持：没有任何产品可观察或拦截。
    expect(
      builtinRuleCapability(
        builtin({
          id: 'rt.session.taint',
          product_support: [
            ps('claude-code', 'unknown'),
            ps('cursor', 'unsupported'),
          ],
        }),
      ),
    ).toBe('unknown');
    // 即使产品声明 block，规则本身不支持同步拦截时仍只算观察。
    expect(
      builtinRuleCapability(
        builtin({
          id: 'rt.model.switch_allowlist',
          product_support: [ps('claude-code', 'block')],
        }),
      ),
    ).toBe('observe');
  });

  it('rejects block in params validation when no product supports it', () => {
    const taint = {
      id: 'rt.session.taint',
      enabled: true,
      mode: 'block' as const,
      default_mode: 'observe' as const,
      params: { ttlSeconds: 1800 },
    };
    expect(
      builtinRuleParamErrors({
        ...taint,
        product_support: [ps('claude-code', 'observe')],
      }),
    ).toEqual({
      block: '没有产品在已验证同步点支持拦截，不能设置为拦截',
    });
    expect(
      builtinRuleParamErrors({
        ...taint,
        product_support: [ps('claude-code', 'block')],
      }),
    ).toEqual({});
    expect(builtinRuleParamErrors(taint)).toEqual({});
  });
});

describe('backend rule guidance', () => {
  it('normalizes backend text and rejects malformed entries without fabricating defaults', () => {
    expect(normalizeRuleGuidance(undefined)).toBeUndefined();
    expect(normalizeRuleGuidance({})).toBeUndefined();
    expect(
      normalizeRuleGuidance({
        objective: 123,
        attack_methods: ['invalid'],
        examples: [null],
      }),
    ).toBeUndefined();
    const raw = {
      objective: ' 后端防护目标 ',
      attack_principle: ' 后端原理 ',
      defense_mechanism: ' 后端机制 ',
      attack_methods: [
        null,
        { title: ' 手法 ', description: ' 说明 ' },
        { title: '缺少说明' },
      ],
      examples: [
        { title: ' 示例 ', content: ' <example> ' },
        { content: '缺少标题' },
      ],
    };
    const rules = normalizeBuiltinRules([
      {
        id: 'server.rule',
        implemented: true,
        mode: 'block',
        source: 'policy',
        guidance: raw,
      },
    ]);
    expect(rules?.[0].guidance).toEqual({
      objective: '后端防护目标',
      attack_principle: '后端原理',
      defense_mechanism: '后端机制',
      attack_methods: [{ title: '手法', description: '说明' }],
      examples: [{ title: '示例', content: '<example>' }],
    });
    expect(builtinRuleOverrides(rules ?? [])[0]).not.toHaveProperty('guidance');
  });
});
