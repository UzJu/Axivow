import { describe, expect, it } from 'vitest';
import {
  addressRuleInfo,
  deliveryStatus,
  diffPolicies,
  effectivePorts,
  executionStatus,
  hostMatches,
  hostPatternsOverlap,
  observationAuthority,
  policySignature,
  renderNoticeTemplate,
  ruleSignature,
  ruleSource,
} from './helpers';
import type { EgressPolicyDoc, EgressRule, ModelAddressEntry } from './service';

const basePolicy: EgressPolicyDoc = {
  revision: '1',
  default_action: 'allow',
  unknown_class_action: 'observe',
  rules: [],
  enforcement: {
    config: 'off',
    dns: 'off',
    ip_rules: 'off',
    proxy: 'off',
    fail_mode: 'hold',
  },
};

const address: ModelAddressEntry = {
  address: 'https://api.example.com:443/v1',
  host: 'api.example.com',
  port: 443,
  address_class: 'official',
  products: ['claude-code'],
  models: ['ANTHROPIC_BASE_URL'],
  model_count: 1,
};

function rule(overrides: Partial<EgressRule> = {}): EgressRule {
  return {
    id: 'block-example',
    action: 'block',
    hosts: ['api.example.com'],
    ports: [443],
    reason: '手动添加',
    ...overrides,
  };
}

describe('host matching', () => {
  it('matches exact hosts and subdomains but never the apex', () => {
    expect(hostMatches('api.example.com', 'API.EXAMPLE.COM.')).toBe(true);
    expect(hostMatches('*.example.com', 'api.example.com')).toBe(true);
    expect(hostMatches('*.example.com', 'a.b.example.com')).toBe(true);
    expect(hostMatches('*.example.com', 'example.com')).toBe(false);
    expect(hostMatches('api.*.com', 'api.example.com')).toBe(false);
  });

  it('treats empty ports as the backend default 80 and 443', () => {
    expect(effectivePorts(rule({ ports: [] }))).toEqual([80, 443]);
    expect(ruleSignature(rule({ ports: [] }))).toBe(
      ruleSignature(rule({ ports: [443, 80] })),
    );
  });

  it('detects overlapping wildcard ranges without crossing the apex', () => {
    expect(hostPatternsOverlap('*.example.com', 'api.example.com')).toBe(true);
    expect(hostPatternsOverlap('*.example.com', 'example.com')).toBe(false);
    expect(hostPatternsOverlap('*.a.example.com', '*.example.com')).toBe(true);
  });
});

describe('address rule coverage', () => {
  it('reports configured blocking and local drafts separately', () => {
    const saved = addressRuleInfo([rule()], [rule()], address);
    expect(saved.state).toBe('block');
    expect(saved.draft).toBe(false);
    expect(saved.coversObservedProduct).toBe(true);

    const draft = addressRuleInfo([rule()], [], address);
    expect(draft.draft).toBe(true);

    const none = addressRuleInfo([rule({ ports: [8443] })], [], address);
    expect(none.state).toBe('none');
  });

  it('marks a product-scoped rule that misses the observed Agent', () => {
    const info = addressRuleInfo([rule({ products: ['codex'] })], [], address);
    expect(info.state).toBe('block');
    expect(info.coversObservedProduct).toBe(false);
  });

  it('classifies the rule source from the audit reason', () => {
    expect(ruleSource(rule({ reason: '从已采集地址添加' }))).toBe('collected');
    expect(ruleSource(rule({ reason: '手动添加' }))).toBe('manual');
    expect(ruleSource(rule({ reason: '' }))).toBe('legacy');
  });
});

describe('delivery and execution evidence', () => {
  it('does not treat an unreported endpoint as delivered', () => {
    expect(deliveryStatus(undefined).label).toBe('状态未上报');
  });

  it('separates withheld, partial and delivered endpoints', () => {
    expect(
      deliveryStatus({
        endpoint_count: 2,
        blocked: 0,
        unenforced: 0,
        observe: 0,
        allowed: 0,
        withheld: 2,
        expectation: 'allow',
        applied_layers: [],
        observed_state: 'allowed',
      }).label,
    ).toBe('未下发');
    expect(
      deliveryStatus({
        endpoint_count: 2,
        blocked: 0,
        unenforced: 0,
        observe: 0,
        allowed: 1,
        withheld: 1,
        expectation: 'allow',
        applied_layers: [],
        observed_state: 'allowed',
      }).label,
    ).toBe('部分下发');
    expect(
      deliveryStatus({
        endpoint_count: 2,
        blocked: 2,
        unenforced: 0,
        observe: 0,
        allowed: 0,
        withheld: 0,
        expectation: 'block',
        applied_layers: ['dns'],
        observed_state: 'blocked_by_resolver',
      }).label,
    ).toBe('已下发');
  });

  it('shows partial blocking instead of claiming every terminal is blocked', () => {
    const result = executionStatus({
      endpoint_count: 3,
      blocked: 1,
      unenforced: 1,
      observe: 0,
      allowed: 1,
      withheld: 0,
      expectation: 'block',
      applied_layers: ['dns'],
      observed_state: 'blocked_by_resolver',
    });
    expect(result.label).toBe('部分终端已阻断');
    expect(result.detail).toContain('1/3 台终端');
  });

  it('keeps a withheld block rule at no execution evidence', () => {
    const result = executionStatus({
      endpoint_count: 2,
      blocked: 0,
      unenforced: 0,
      observe: 0,
      allowed: 0,
      withheld: 2,
      expectation: 'allow',
      applied_layers: [],
      observed_state: 'allowed',
    });
    expect(result.label).toBe('暂无执行证据');
  });

  it('explains withheld delivery with the terminal capability distribution', () => {
    const result = deliveryStatus(
      {
        endpoint_count: 2,
        blocked: 0,
        unenforced: 0,
        observe: 0,
        allowed: 0,
        withheld: 2,
        expectation: 'allow',
        applied_layers: [],
        observed_state: 'allowed',
      },
      {
        readiness: {
          total: 2,
          supported: 0,
          pending_review: 2,
          unsupported: 0,
        },
      },
    );
    expect(result.note).toBe('终端未声明出口能力');
    expect(result.detail).toContain(
      '2 台终端均未声明 policy:egress:v1=supported',
    );
    expect(result.detail).toContain('Agent 版本并重新上报能力后会自动下发');
  });

  it('labels evidence that predates the published revision', () => {
    const result = deliveryStatus(
      {
        endpoint_count: 1,
        blocked: 0,
        unenforced: 0,
        observe: 0,
        allowed: 0,
        withheld: 1,
        expectation: 'allow',
        applied_layers: [],
        observed_state: 'allowed',
        observed_at: '2026-12-05T17:37:47+08:00',
      },
      {
        publishedAt: '2026-12-05T17:57:21+08:00',
        readiness: {
          total: 1,
          supported: 1,
          pending_review: 0,
          unsupported: 0,
        },
      },
    );
    expect(result.note).toBe('证据早于当前发布');
    expect(result.detail).toContain('早于当前已发布修订');
  });
});

describe('publish diff', () => {
  it('reports added, modified and removed rules', () => {
    const origin: EgressPolicyDoc = {
      ...basePolicy,
      rules: [
        rule({ id: 'keep' }),
        rule({ id: 'change', hosts: ['old.example.com'] }),
        rule({ id: 'remove', hosts: ['remove.example.com'] }),
      ],
    };
    const current: EgressPolicyDoc = {
      ...basePolicy,
      rules: [
        rule({ id: 'keep' }),
        rule({ id: 'change', hosts: ['new.example.com'] }),
        rule({ id: 'add', hosts: ['add.example.com'] }),
      ],
    };
    const diff = diffPolicies(origin, current);
    expect(diff.added.map((entry) => entry.id)).toEqual(['add']);
    expect(diff.removed.map((entry) => entry.id)).toEqual(['remove']);
    expect(diff.modified.map((entry) => entry.after.id)).toEqual(['change']);
  });
});

describe('metadata authority', () => {
  it('extracts the default port from observation metadata', () => {
    expect(
      observationAuthority({ endpoint: 'https://api.example.com/v1' }),
    ).toEqual({ host: 'api.example.com', port: 443 });
    expect(
      observationAuthority({ base_url_host: 'http://127.0.0.1:8080' }),
    ).toEqual({ host: '127.0.0.1', port: 8080 });
  });
});

describe('interception notice', () => {
  it('renders the built-in template when the policy has no custom text', () => {
    expect(
      renderNoticeTemplate(undefined, {
        host: 'api.example.com',
        port: 443,
        rule: 'block-api-example-com-443',
      }),
    ).toBe(
      '请求已被 Axivow 模型访问策略拦截：api.example.com:443（规则 block-api-example-com-443）。如需放行请在 Axivow 控制台调整策略。',
    );
  });

  it('renders placeholders and the default-action rule label', () => {
    expect(
      renderNoticeTemplate('{host} 端口 {port}：{rule}', {
        host: 'api.example.com',
        port: 8443,
        rule: '',
      }),
    ).toBe('api.example.com 端口 8443：默认动作');
  });

  it('includes the notice in the draft signature', () => {
    const withNotice = { ...basePolicy, notice: { blocked: '自定义提示' } };
    expect(policySignature(withNotice)).not.toBe(policySignature(basePolicy));
    expect(policySignature({ ...basePolicy, notice: { blocked: '  ' } })).toBe(
      policySignature(basePolicy),
    );
  });
});
