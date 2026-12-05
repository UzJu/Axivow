import {
  CheckCircleOutlined,
  CloudServerOutlined,
  EyeOutlined,
  GlobalOutlined,
  InboxOutlined,
  InfoCircleOutlined,
  LinkOutlined,
  PlusOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  SearchOutlined,
  SendOutlined,
  SettingOutlined,
  StopOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { Link, useModel } from '@umijs/max';
import {
  Alert,
  App,
  Badge,
  Button,
  Drawer,
  Input,
  Modal,
  Popconfirm,
  Radio,
  Select,
  Space,
  Spin,
  Table,
  Tag,
  Tooltip,
} from 'antd';
import { type ReactNode, useCallback, useEffect, useState } from 'react';

import {
  addressClassLabel,
  addressClassTone,
} from '@/components/AIInventory/address-class';
import { PageHeading } from '@/components/SecurityPage';
import {
  type EndpointReference,
  listEndpointReferences,
} from '@/services/axivow/references';
import type {
  EgressLayerSummary,
  EgressPolicyDoc,
  EgressPolicyResponse,
  EgressRule,
  EgressSummary,
  ModelAddressEgress,
  ModelAddressEntry,
} from './service';
import {
  getEgressPolicy,
  getEgressSummary,
  listModelAddresses,
  publishEgressPolicy,
  saveEgressPolicyDocument,
  validateEgressPolicyDocument,
} from './service';
import './style.less';

const statusMeta: Record<string, { label: string; color: string }> = {
  draft: { label: '草稿', color: 'default' },
  validated: { label: '已校验', color: 'blue' },
  observe_published: { label: '已发布 · 观察', color: 'cyan' },
  block_published: { label: '已发布 · 阻断', color: 'red' },
  rolled_back: { label: '已回滚', color: 'orange' },
};

const actionMeta: Record<
  string,
  { label: string; color: string; icon: ReactNode }
> = {
  block: {
    label: '阻断',
    color: 'red',
    icon: <StopOutlined />,
  },
  allow: {
    label: '允许',
    color: 'green',
    icon: <CheckCircleOutlined />,
  },
  observe: {
    label: '观察',
    color: 'blue',
    icon: <EyeOutlined />,
  },
};

const actionOptions = [
  { value: 'block', label: '阻断' },
  { value: 'allow', label: '允许' },
  { value: 'observe', label: '观察' },
];

const defaultActionOptions = [
  { value: 'allow', label: '允许' },
  { value: 'block', label: '阻断（白名单语义）' },
  { value: 'observe', label: '观察' },
];

const layerModeOptions = [
  { value: 'enforce', label: '强制执行' },
  { value: 'observe', label: '仅观察' },
  { value: 'off', label: '关闭' },
];

const failModeOptions = [
  { value: 'hold', label: '保留规则（故障关闭）' },
  { value: 'revert', label: '撤销规则（故障放行）' },
];

const productOptions = [
  { value: 'claude-code', label: 'Claude Code' },
  { value: 'codex', label: 'Codex' },
  { value: 'cursor', label: 'Cursor' },
  { value: 'cline', label: 'Cline' },
  { value: 'kilocode', label: 'Kilo Code' },
  { value: 'openclaw', label: 'OpenClaw' },
  { value: 'qoder', label: 'Qoder' },
  { value: 'qoder-cn', label: 'Qoder（国内）' },
  { value: 'hermes', label: 'Hermes' },
  { value: 'deepseek-harness', label: 'DeepSeek Harness' },
  { value: 'workbuddy', label: 'WorkBuddy' },
];

const productLabels = Object.fromEntries(
  productOptions.map((option) => [option.value, option.label]),
);

const layerNames = ['config', 'dns', 'ip_rules', 'proxy'] as const;

const layerMeta: Record<
  (typeof layerNames)[number],
  { label: string; hint: string }
> = {
  config: { label: '托管配置', hint: '从受控产品配置中移除地址' },
  dns: { label: 'DNS', hint: 'hosts 与本地解析器黑洞' },
  ip_rules: { label: 'IP 规则', hint: '按解析结果写防火墙规则' },
  proxy: { label: '本地代理', hint: '按连接与进程拒绝请求' },
};

const statTone: Record<string, string> = {
  blocked: 'is-ok',
  allowed: 'is-muted',
  observe: 'is-info',
  unenforced: 'is-warn',
  withheld: 'is-muted',
};

const observedLabels: Record<string, string> = {
  allowed: '探测可访问',
  blocked_by_resolver: '解析器确认阻断',
  blocked_by_proxy: '代理确认阻断',
  removed_from_config: '配置已移除地址',
  not_enforced_unknown: '未能确认执行结果',
};

function parsePorts(values: string[]) {
  return values
    .map((value) => Number.parseInt(value.trim(), 10))
    .filter((port) => Number.isInteger(port) && port > 0 && port <= 65535);
}

function newRule(index: number): EgressRule {
  return {
    id: `rule-${index + 1}`,
    action: 'block',
    hosts: [],
    ports: [443],
  };
}

function hostMatches(pattern: string, host: string) {
  const value = pattern.trim().toLowerCase();
  const target = host.trim().toLowerCase();
  if (!value || !target) return false;
  if (value === target) return true;
  if (value.startsWith('*.')) {
    const suffix = value.slice(2);
    return target === suffix || target.endsWith(`.${suffix}`);
  }
  return false;
}

/** What the policy says about one address, independent of enforcement. */
function ruleCoverage(rules: EgressRule[], host: string) {
  const matched = rules.filter((rule) =>
    rule.hosts?.some((pattern) => hostMatches(pattern, host)),
  );
  if (matched.length === 0) return { action: 'none', scoped: false };
  const action = matched.some((rule) => rule.action === 'block')
    ? 'block'
    : matched.some((rule) => rule.action === 'allow')
      ? 'allow'
      : 'observe';
  const scoped = matched.every((rule) => (rule.endpoints?.length ?? 0) > 0);
  return { action, scoped };
}

/** Access state derived from agent evidence, never from the policy alone. */
function addressAccess(egress?: ModelAddressEgress) {
  if (!egress || egress.endpoint_count === 0) {
    return {
      label: '未上报',
      color: 'default',
      detail: '端点尚未上报该地址的执行证据',
    };
  }
  const total = egress.endpoint_count;
  const detail = [
    `${total} 个端点上报`,
    egress.applied_layers.length > 0
      ? `层 ${egress.applied_layers.join(' / ')}`
      : '',
    observedLabels[egress.observed_state] ?? '',
  ]
    .filter(Boolean)
    .join(' · ');
  if (egress.blocked > 0 && egress.unenforced > 0) {
    return { label: '部分生效', color: 'orange', detail };
  }
  if (egress.blocked > 0) {
    return { label: '已阻断', color: 'green', detail };
  }
  if (egress.unenforced > 0) {
    return { label: '未生效', color: 'orange', detail };
  }
  if (egress.withheld > 0) {
    return { label: '未下发', color: 'default', detail };
  }
  if (egress.observe > 0) {
    return { label: '仅观察', color: 'blue', detail };
  }
  if (egress.allowed > 0) {
    return { label: '允许', color: 'default', detail };
  }
  return { label: '无证据', color: 'default', detail };
}

export default function ModelAccessPage() {
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canDraft = permissions.includes('policies:draft');
  const canPublishObserve = permissions.includes('policies:publish_observe');
  const canPublishBlock = permissions.includes('policies:publish_block');

  const [data, setData] = useState<EgressPolicyResponse | null>(null);
  const [policy, setPolicy] = useState<EgressPolicyDoc | null>(null);
  const [summary, setSummary] = useState<EgressSummary | null>(null);
  const [addresses, setAddresses] = useState<ModelAddressEntry[]>([]);
  const [addressTotal, setAddressTotal] = useState(0);
  const [addressPage, setAddressPage] = useState(1);
  const [addressLimit] = useState(20);
  const [addressSearch, setAddressSearch] = useState('');
  const [addressQuery, setAddressQuery] = useState('');
  const [addressLoading, setAddressLoading] = useState(false);
  const [addressesTruncated, setAddressesTruncated] = useState(false);
  const [addressError, setAddressError] = useState('');
  const [endpoints, setEndpoints] = useState<EndpointReference[]>([]);
  const [endpointsLoaded, setEndpointsLoaded] = useState(false);
  const [ruleModalOpen, setRuleModalOpen] = useState(false);
  const [ruleIndex, setRuleIndex] = useState<number | null>(null);
  const [ruleDraft, setRuleDraft] = useState<EgressRule>(() => newRule(0));
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [error, setError] = useState('');
  const [check, setCheck] = useState<{ ok: boolean; text: string } | null>(
    null,
  );
  const [publishOpen, setPublishOpen] = useState(false);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [publishMode, setPublishMode] = useState<'observe' | 'block'>(
    'observe',
  );

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const [response, summaryResponse] = await Promise.all([
        getEgressPolicy(),
        getEgressSummary().catch(() => null),
      ]);
      setData(response);
      setPolicy(response.policy);
      setSummary(summaryResponse);
      setDirty(false);
      setCheck(null);
    } catch {
      setError('加载模型地址访问控制策略失败');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const fetchAddresses = useCallback(
    async (page: number, limit: number, query: string) => {
      setAddressLoading(true);
      try {
        const response = await listModelAddresses({ page, limit, query });
        setAddresses(response.items ?? []);
        setAddressTotal(response.total);
        setAddressPage(response.page || page);
        setAddressesTruncated(response.truncated);
        setAddressError('');
      } catch {
        setAddressError('加载模型地址失败');
      } finally {
        setAddressLoading(false);
      }
    },
    [],
  );

  // 地址可能上千条，搜索输入去抖后走服务端分页，一次只取一页。
  useEffect(() => {
    const timer = window.setTimeout(() => {
      setAddressQuery(addressSearch);
      void fetchAddresses(1, addressLimit, addressSearch);
    }, 300);
    return () => window.clearTimeout(timer);
  }, [addressSearch, addressLimit, fetchAddresses]);

  const loadEndpointReferences = useCallback(async () => {
    if (endpointsLoaded) return;
    try {
      const response = await listEndpointReferences({ silent: true });
      setEndpoints(response.items ?? []);
    } catch {
      // 终端目录不可用时仍可把规则留空，表示全部终端。
    } finally {
      setEndpointsLoaded(true);
    }
  }, [endpointsLoaded]);

  const updatePolicy = (patch: Partial<EgressPolicyDoc>) => {
    setPolicy((current) => (current ? { ...current, ...patch } : current));
    setDirty(true);
    setCheck(null);
  };

  const updateEnforcement = (
    patch: Partial<EgressPolicyDoc['enforcement']>,
  ) => {
    setPolicy((current) =>
      current
        ? { ...current, enforcement: { ...current.enforcement, ...patch } }
        : current,
    );
    setDirty(true);
    setCheck(null);
  };

  const openRuleEditor = (index: number | null) => {
    if (!policy) return;
    setRuleIndex(index);
    setRuleDraft(
      index === null
        ? newRule(policy.rules.length)
        : { ...policy.rules[index] },
    );
    setRuleModalOpen(true);
    void loadEndpointReferences();
  };

  const saveRuleDraft = () => {
    if (!policy) return;
    const draft = {
      ...ruleDraft,
      hosts: ruleDraft.hosts ?? [],
      ports: ruleDraft.ports ?? [],
    };
    if (!draft.id.trim()) {
      message.error('规则 ID 不能为空');
      return;
    }
    if (draft.hosts.length === 0) {
      message.error('至少填写一个主机');
      return;
    }
    const duplicate = policy.rules.some(
      (rule, index) => index !== ruleIndex && rule.id === draft.id,
    );
    if (duplicate) {
      message.error(`规则 ID ${draft.id} 已存在`);
      return;
    }
    setPolicy((current) => {
      if (!current) return current;
      const rules =
        ruleIndex === null
          ? [...current.rules, draft]
          : current.rules.map((rule, index) =>
              index === ruleIndex ? draft : rule,
            );
      return { ...current, rules };
    });
    setDirty(true);
    setCheck(null);
    setRuleModalOpen(false);
  };

  const removeRule = (index: number) => {
    setPolicy((current) => {
      if (!current) return current;
      return { ...current, rules: current.rules.filter((_, i) => i !== index) };
    });
    setDirty(true);
    setCheck(null);
  };

  const blockAddress = (entry: ModelAddressEntry) => {
    const id = `block-${entry.host.replace(/[^a-z0-9]+/gi, '-')}-${entry.port}`;
    setRuleIndex(null);
    setRuleDraft({
      id,
      action: 'block',
      hosts: [entry.host],
      ports: [entry.port],
      // 从已采集地址建规则时带上该地址实际归属的产品，避免默认落到
      // “全部产品”而与列表显示的产品不一致。
      products: entry.products.length > 0 ? entry.products : undefined,
      reason: '从已采集地址添加',
    });
    setRuleModalOpen(true);
    void loadEndpointReferences();
  };

  const persist = () => {
    if (!policy) {
      return Promise.reject(new Error('策略尚未加载'));
    }
    return saveEgressPolicyDocument(policy, data?.revision || undefined);
  };

  const onValidate = async () => {
    if (!policy) return;
    setBusy(true);
    try {
      const result = await validateEgressPolicyDocument(policy);
      setPolicy(result.policy);
      const text = result.has_block
        ? '校验通过 · 包含阻断规则；发布为观察时不会实际阻断'
        : '校验通过 · 不包含阻断规则';
      setCheck({ ok: true, text });
      message.success('策略校验通过');
    } catch (err) {
      const text = err instanceof Error ? err.message : '策略内容无效';
      setCheck({ ok: false, text });
      message.error(text);
    } finally {
      setBusy(false);
    }
  };

  const onSave = async () => {
    if (!canDraft) return;
    if (!dirty) {
      message.info('当前内容与已保存版本一致');
      return;
    }
    setBusy(true);
    try {
      const saved = await persist();
      message.success(`草稿已保存为版本 #${saved.revision}，尚未下发`);
      await load();
    } catch (err) {
      message.error(err instanceof Error ? err.message : '保存失败');
    } finally {
      setBusy(false);
    }
  };

  const onPublish = async () => {
    if (!policy) return;
    setBusy(true);
    try {
      let revision = data?.revision ?? 0;
      if (dirty || !revision) {
        const saved = await persist();
        revision = saved.revision;
      }
      await publishEgressPolicy(revision, publishMode);
      setPublishOpen(false);
      message.success(
        publishMode === 'block'
          ? '已发布阻断策略；执行结果以端点上报为准'
          : '已发布观察策略；只记录执行证据，不阻断访问',
      );
      await load();
    } catch (err) {
      message.error(err instanceof Error ? err.message : '发布失败');
    } finally {
      setBusy(false);
    }
  };

  const rules = policy?.rules ?? [];
  const blockRuleCount = rules.filter((rule) => rule.action === 'block').length;
  const hasBlock =
    policy?.default_action === 'block' ||
    policy?.unknown_class_action === 'block' ||
    blockRuleCount > 0;
  const allowlistMode = policy?.default_action === 'block';
  const status = statusMeta[data?.status ?? ''] ?? {
    label: data?.status ?? '草稿',
    color: 'default',
  };
  const canOpenPublish = canPublishObserve || canPublishBlock;
  const blockPublishAllowed = hasBlock && !allowlistMode && canPublishBlock;

  const openPublish = () => {
    setPublishMode('observe');
    setPublishOpen(true);
  };

  const endpointOptions = endpoints
    .filter((endpoint) => endpoint.installation_id)
    .map((endpoint) => ({
      value: endpoint.installation_id as string,
      label: [
        endpoint.hostname || '未命名终端',
        (endpoint.installation_id as string).slice(0, 8),
        endpoint.status === 'offline' ? '离线' : '',
      ]
        .filter(Boolean)
        .join(' · '),
    }));

  return (
    <div className="ma-page">
      <PageHeading
        icon={<SafetyCertificateOutlined />}
        title="模型访问控制"
        subtitle="查看已采集的大模型地址及其实际访问状态，并把不允许访问的地址加入阻断规则。策略经签名文档下发，由端点本地执行层拦截。"
        meta={
          <>
            <Tag color={status.color}>{status.label}</Tag>
            <span className="ma-version">
              版本 {data?.revision ? `#${data.revision}` : '未保存'}
            </span>
            {loading ? null : dirty ? (
              <Badge status="processing" text="有未保存修改" />
            ) : (
              <Badge status="success" text="与已保存版本一致" />
            )}
          </>
        }
        actions={
          <Space size={8}>
            <Button
              icon={<ReloadOutlined />}
              onClick={() => void load()}
              loading={loading}
            >
              刷新
            </Button>
            <Badge dot={dirty} offset={[-2, 2]}>
              <Button
                type="primary"
                icon={<SettingOutlined />}
                onClick={() => setDrawerOpen(true)}
              >
                配置策略
              </Button>
            </Badge>
          </Space>
        }
      />

      {error ? (
        <Alert
          type="error"
          showIcon
          title="无法加载模型访问控制"
          description={error}
          action={
            <Button size="small" onClick={() => void load()}>
              重试
            </Button>
          }
        />
      ) : null}

      <section className="ma-stats" aria-label="执行概览">
        {[
          {
            key: 'blocked',
            label: '已阻断',
            value: summary?.blocked,
            hint: '执行层确认阻断',
            icon: <CheckCircleOutlined />,
          },
          {
            key: 'allowed',
            label: '允许',
            value: summary?.allowed,
            hint: '策略显式放行',
            icon: <LinkOutlined />,
          },
          {
            key: 'observe',
            label: '仅观察',
            value: summary?.observe_only,
            hint: '命中规则未执行',
            icon: <EyeOutlined />,
          },
          {
            key: 'unenforced',
            label: '未生效',
            value: summary?.unenforced,
            hint: '已下发未生效',
            icon: <WarningOutlined />,
          },
          {
            key: 'withheld',
            label: '未下发',
            value: summary?.withheld,
            hint: '能力门控扣留',
            icon: <CloudServerOutlined />,
          },
        ].map((item) => (
          <div
            className={`ma-stat ${statTone[item.key]}`}
            key={item.key}
            title={item.hint}
          >
            <span className="ma-stat__icon" aria-hidden>
              {item.icon}
            </span>
            <span className="ma-stat__label">{item.label}</span>
            <strong className="ma-stat__value">
              {summary ? (item.value ?? 0) : '—'}
            </strong>
          </div>
        ))}
      </section>

      <Spin spinning={loading}>
        <div className="ma-stack">
          <section className="ma-panel" aria-label="已采集的模型地址">
            <header className="ma-panel__head">
              <div>
                <h2>已采集的模型地址</h2>
                <p>
                  按 host:port
                  聚合所有终端上报的模型地址；“未上报”表示端点还没有该地址的执行证据，不等于可访问。
                </p>
              </div>
              <Input
                allowClear
                prefix={<SearchOutlined />}
                placeholder="搜索地址、模型或产品"
                aria-label="搜索模型地址"
                className="ma-addresses__search"
                value={addressSearch}
                onChange={(event) => setAddressSearch(event.target.value)}
              />
            </header>
            <div className="ma-panel__body">
              {addressError ? (
                <Alert type="error" showIcon title={addressError} />
              ) : addressTotal === 0 && !addressLoading ? (
                <div className="ma-empty">
                  <span className="ma-empty__icon" aria-hidden>
                    <GlobalOutlined />
                  </span>
                  <strong>
                    {addressQuery ? '没有匹配的地址' : '尚未采集到模型地址'}
                  </strong>
                  <p>
                    {addressQuery
                      ? '调整搜索词，或清空筛选查看全部地址。'
                      : '端点上报模型使用后，这里会列出地址、归属分类和实际执行状态。'}
                  </p>
                </div>
              ) : (
                <>
                  <Table<ModelAddressEntry>
                    size="small"
                    rowKey={(entry) => `${entry.host}:${entry.port}`}
                    dataSource={addresses}
                    loading={addressLoading || loading}
                    pagination={{
                      current: addressPage,
                      pageSize: addressLimit,
                      total: addressTotal,
                      showSizeChanger: false,
                      hideOnSinglePage: true,
                      showTotal: (total) => `共 ${total} 个地址`,
                      onChange: (page) =>
                        void fetchAddresses(page, addressLimit, addressQuery),
                    }}
                    columns={[
                      {
                        title: '地址',
                        key: 'address',
                        width: 260,
                        render: (_, entry) => (
                          <div className="ma-address">
                            <span className="ma-address__host">
                              {entry.host}:{entry.port}
                            </span>
                            <span className="ma-address__meta">
                              {entry.models.length > 0
                                ? entry.models.slice(0, 2).join('、') +
                                  (entry.model_count > entry.models.length
                                    ? ` 等 ${entry.model_count} 个模型`
                                    : '')
                                : '未关联模型身份'}
                            </span>
                          </div>
                        ),
                      },
                      {
                        title: '分类',
                        key: 'class',
                        width: 110,
                        responsive: ['xl'],
                        render: (_, entry) => (
                          <Tag color={addressClassTone(entry)}>
                            {addressClassLabel(entry.address_class)}
                          </Tag>
                        ),
                      },
                      {
                        title: '产品',
                        key: 'products',
                        width: 150,
                        responsive: ['xl'],
                        render: (_, entry) => {
                          const text =
                            entry.products.length > 0
                              ? entry.products
                                  .map(
                                    (product) =>
                                      productLabels[product] ?? product,
                                  )
                                  .join('、')
                              : '—';
                          return (
                            <span className="ma-products" title={text}>
                              {text}
                            </span>
                          );
                        },
                      },
                      {
                        title: '访问状态',
                        key: 'access',
                        width: 120,
                        render: (_, entry) => {
                          const access = addressAccess(entry.egress);
                          return (
                            <Tooltip title={access.detail}>
                              <Tag color={access.color} className="ma-status">
                                {access.label}
                              </Tag>
                            </Tooltip>
                          );
                        },
                      },
                      {
                        title: '阻断规则',
                        key: 'coverage',
                        width: 140,
                        render: (_, entry) => {
                          const coverage = ruleCoverage(rules, entry.host);
                          const scopeHint = coverage.scoped
                            ? '仅对规则中指定的终端生效'
                            : '对全部终端生效';
                          if (coverage.action === 'block') {
                            return (
                              <Tooltip title={scopeHint}>
                                <Tag color="red" icon={<StopOutlined />}>
                                  {coverage.scoped
                                    ? '已禁止 · 指定终端'
                                    : '已禁止'}
                                </Tag>
                              </Tooltip>
                            );
                          }
                          if (coverage.action === 'allow') {
                            return (
                              <Tooltip title={scopeHint}>
                                <Tag color="green">
                                  {coverage.scoped
                                    ? '已允许 · 指定终端'
                                    : '已允许'}
                                </Tag>
                              </Tooltip>
                            );
                          }
                          if (coverage.action === 'observe') {
                            return <Tag color="blue">仅观察</Tag>;
                          }
                          return (
                            <span className="ma-address__muted">未覆盖</span>
                          );
                        },
                      },
                      {
                        title: '操作',
                        key: 'action',
                        width: 110,
                        render: (_, entry) =>
                          ruleCoverage(rules, entry.host).action === 'block' ? (
                            <Button size="small" disabled>
                              已加入
                            </Button>
                          ) : (
                            <Button
                              size="small"
                              danger
                              onClick={() => blockAddress(entry)}
                            >
                              禁止访问
                            </Button>
                          ),
                      },
                    ]}
                  />
                  {addressesTruncated ? (
                    <span className="ma-panel__note">
                      地址清单基于前 2000 个模型身份，可能不是完整清单。
                    </span>
                  ) : null}
                </>
              )}
            </div>
          </section>

          <Drawer
            title={
              <div className="ma-drawer__title">
                <span>模型访问控制策略</span>
                <Tag color={status.color}>{status.label}</Tag>
                <span className="ma-version">
                  {data?.revision ? `版本 #${data.revision}` : '未保存'}
                </span>
              </div>
            }
            open={drawerOpen}
            onClose={() => setDrawerOpen(false)}
            size={720}
            destroyOnHidden
            footer={
              <div className="ma-drawer__foot">
                <div className="ma-panel__status">
                  {dirty ? (
                    <Badge status="processing" text="有未保存修改" />
                  ) : (
                    <Badge status="success" text="已保存" />
                  )}
                  {check ? (
                    <span
                      className={`ma-check ${check.ok ? 'is-ok' : 'is-bad'}`}
                    >
                      {check.text}
                    </span>
                  ) : null}
                </div>
                <Space size={8}>
                  <Button onClick={() => void onValidate()} loading={busy}>
                    校验
                  </Button>
                  <Button
                    onClick={() => void onSave()}
                    loading={busy}
                    disabled={!canDraft || !dirty}
                  >
                    保存草稿
                  </Button>
                  <Button
                    type="primary"
                    icon={<SendOutlined />}
                    onClick={openPublish}
                    disabled={!canOpenPublish || loading}
                  >
                    发布…
                  </Button>
                </Space>
              </div>
            }
          >
            <div className="ma-drawer">
              <section className="ma-drawer__section" aria-label="默认行为">
                <header className="ma-drawer__sechead">
                  <div>
                    <h3>默认行为</h3>
                    <span>未命中任何规则时的处理方式</span>
                  </div>
                </header>
                <div className="ma-defaults">
                  <div className="ma-field">
                    <span className="ma-field__label">默认动作</span>
                    <Select
                      aria-label="默认动作"
                      value={policy?.default_action}
                      options={defaultActionOptions}
                      onChange={(value) =>
                        updatePolicy({ default_action: value })
                      }
                    />
                    <span className="ma-field__hint">
                      未命中任何规则时的动作
                    </span>
                  </div>
                  <div className="ma-field">
                    <span className="ma-field__label">未分类地址</span>
                    <Select
                      aria-label="未分类地址动作"
                      value={policy?.unknown_class_action}
                      options={defaultActionOptions}
                      onChange={(value) =>
                        updatePolicy({ unknown_class_action: value })
                      }
                    />
                    <span className="ma-field__hint">
                      无法判断归属的地址如何处置
                    </span>
                  </div>
                  <div className="ma-field">
                    <span className="ma-field__label">策略过期</span>
                    <Select
                      aria-label="策略过期行为"
                      value={policy?.enforcement.fail_mode}
                      options={failModeOptions}
                      onChange={(value) =>
                        updateEnforcement({ fail_mode: value })
                      }
                    />
                    <span className="ma-field__hint">
                      撤销规则等于策略到期即放行
                    </span>
                  </div>
                </div>
              </section>

              <section className="ma-drawer__section" aria-label="阻断规则">
                <header className="ma-drawer__sechead">
                  <div>
                    <h3>阻断规则</h3>
                    <span>
                      每条规则可限定适用终端，留空等于全部终端；主机支持精确匹配或{' '}
                      <code>*.example.com</code> 前缀通配
                    </span>
                  </div>
                  <Space size={8}>
                    <Tag>{rules.length} 条规则</Tag>
                    <Button
                      icon={<PlusOutlined />}
                      onClick={() => openRuleEditor(null)}
                      disabled={!canDraft}
                    >
                      添加规则
                    </Button>
                  </Space>
                </header>

                {rules.length === 0 ? (
                  <div className="ma-empty">
                    <span className="ma-empty__icon" aria-hidden>
                      <InboxOutlined />
                    </span>
                    <strong>尚未配置规则</strong>
                    <p>
                      没有规则时策略不会阻断任何地址。可以从上方地址清单点击“禁止访问”，或手动添加规则。
                    </p>
                    <Button
                      icon={<PlusOutlined />}
                      onClick={() => openRuleEditor(null)}
                    >
                      手动添加规则
                    </Button>
                  </div>
                ) : (
                  <Table<EgressRule>
                    size="small"
                    rowKey={(rule) => rule.id}
                    dataSource={rules}
                    pagination={
                      rules.length > 10
                        ? {
                            pageSize: 10,
                            hideOnSinglePage: true,
                            showTotal: (total) => `共 ${total} 条规则`,
                          }
                        : false
                    }
                    columns={[
                      {
                        title: '规则',
                        key: 'id',
                        render: (_, rule) => (
                          <div className="ma-address">
                            <span className="ma-address__host">{rule.id}</span>
                            {rule.reason ? (
                              <span className="ma-address__meta">
                                {rule.reason}
                              </span>
                            ) : null}
                          </div>
                        ),
                      },
                      {
                        title: '动作',
                        key: 'action',
                        width: 88,
                        render: (_, rule) => {
                          const action =
                            actionMeta[rule.action] ?? actionMeta.observe;
                          return (
                            <Tag color={action.color} icon={action.icon}>
                              {action.label}
                            </Tag>
                          );
                        },
                      },
                      {
                        title: '主机',
                        key: 'hosts',
                        width: 220,
                        render: (_, rule) => {
                          const text = rule.hosts.join('、');
                          return (
                            <span className="ma-products" title={text}>
                              {rule.hosts.slice(0, 2).join('、')}
                              {rule.hosts.length > 2
                                ? ` 等 ${rule.hosts.length} 个`
                                : ''}
                            </span>
                          );
                        },
                      },
                      {
                        title: '端口',
                        key: 'ports',
                        width: 100,
                        render: (_, rule) =>
                          rule.ports && rule.ports.length > 0
                            ? rule.ports.join(', ')
                            : '全部',
                      },
                      {
                        title: '适用终端',
                        key: 'endpoints',
                        width: 110,
                        render: (_, rule) =>
                          rule.endpoints && rule.endpoints.length > 0
                            ? `${rule.endpoints.length} 个终端`
                            : '全部终端',
                      },
                      {
                        title: '适用产品',
                        key: 'products',
                        width: 130,
                        responsive: ['xl'],
                        render: (_, rule) =>
                          rule.products && rule.products.length > 0
                            ? rule.products
                                .map(
                                  (product) =>
                                    productLabels[product] ?? product,
                                )
                                .join('、')
                            : '全部产品',
                      },
                      {
                        title: '操作',
                        key: 'ops',
                        width: 120,
                        render: (_, rule) => {
                          const index = rules.indexOf(rule);
                          return (
                            <Space size={4}>
                              <Button
                                size="small"
                                type="link"
                                onClick={() => openRuleEditor(index)}
                              >
                                编辑
                              </Button>
                              <Popconfirm
                                title="删除这条规则？"
                                description="删除后需要重新保存草稿才生效。"
                                onConfirm={() => removeRule(index)}
                              >
                                <Button size="small" type="link" danger>
                                  删除
                                </Button>
                              </Popconfirm>
                            </Space>
                          );
                        },
                      },
                    ]}
                  />
                )}
              </section>

              <section className="ma-drawer__section" aria-label="执行层">
                <header className="ma-drawer__sechead">
                  <div>
                    <h3>执行层</h3>
                    <span>状态来自端点上报；右侧选择该层执行方式</span>
                  </div>
                </header>
                <div className="ma-layers">
                  {layerNames.map((layer) => {
                    const row: EgressLayerSummary | undefined =
                      summary?.by_layer?.find((entry) => entry.layer === layer);
                    const tone = !row
                      ? ''
                      : row.failed > 0
                        ? 'is-bad'
                        : row.partial > 0
                          ? 'is-warn'
                          : row.applied > 0
                            ? 'is-ok'
                            : '';
                    return (
                      <div className="ma-layer" key={layer}>
                        <div className="ma-layer__top">
                          <span className="ma-layer__name">
                            <span
                              className={`ma-layer__dot ${tone}`}
                              aria-hidden
                            />
                            {layerMeta[layer].label}
                          </span>
                          <Select
                            size="small"
                            aria-label={`${layerMeta[layer].label}执行方式`}
                            className="ma-layer__mode"
                            value={policy?.enforcement[layer]}
                            options={layerModeOptions}
                            onChange={(value) =>
                              updateEnforcement({ [layer]: value })
                            }
                          />
                        </div>
                        <span className="ma-layer__meta">
                          {row && row.applied > 0 ? (
                            <Tag color="green">已应用 {row.applied}</Tag>
                          ) : null}
                          {row && row.partial > 0 ? (
                            <Tag color="orange">部分 {row.partial}</Tag>
                          ) : null}
                          {row && row.failed > 0 ? (
                            <Tag color="red">失败 {row.failed}</Tag>
                          ) : null}
                          {row && row.unsupported > 0 ? (
                            <Tag>不支持 {row.unsupported}</Tag>
                          ) : null}
                          {!row ||
                          (row.applied === 0 &&
                            row.partial === 0 &&
                            row.failed === 0 &&
                            row.unsupported === 0) ? (
                            <span className="ma-layer__none">无上报数据</span>
                          ) : null}
                        </span>
                      </div>
                    );
                  })}
                </div>
              </section>

              <div className="ma-drawer__note">
                <InfoCircleOutlined className="ma-side__icon" aria-hidden />
                <div>
                  <h4>下发条件与实际结果</h4>
                  <p>
                    只有声明 <code>policy:egress:v1</code>{' '}
                    且已验证执行层的端点会收到策略，其余端点显示“未下发”。
                  </p>
                  <p>
                    “已下发”不等于“已阻断”；执行结果以执行层上报和地址探测为准。
                  </p>
                  <Link to="/inventory/models" className="ma-side__link">
                    在 AI 模型中查看地址详情 →
                  </Link>
                </div>
              </div>
            </div>
          </Drawer>
        </div>
      </Spin>

      <Modal
        title={ruleIndex === null ? '添加阻断规则' : '编辑阻断规则'}
        open={ruleModalOpen}
        onCancel={() => setRuleModalOpen(false)}
        onOk={saveRuleDraft}
        okText="保存规则"
        width={680}
        destroyOnHidden
      >
        <div className="ma-rule-form">
          <div className="ma-field">
            <span className="ma-field__label">规则 ID</span>
            <Input
              aria-label="规则 ID"
              value={ruleDraft.id}
              placeholder="deny-relay"
              onChange={(event) =>
                setRuleDraft({ ...ruleDraft, id: event.target.value })
              }
            />
          </div>
          <div className="ma-field">
            <span className="ma-field__label">动作</span>
            <Select
              aria-label="动作"
              value={ruleDraft.action}
              options={actionOptions}
              onChange={(value) =>
                setRuleDraft({ ...ruleDraft, action: value })
              }
            />
          </div>
          <div className="ma-field ma-field--wide">
            <span className="ma-field__label">
              主机<em>精确主机或 *. 前缀通配</em>
            </span>
            <Select
              aria-label="主机"
              mode="tags"
              value={ruleDraft.hosts}
              tokenSeparators={[',', ' ']}
              placeholder="api.example.com 或 *.relay.example.com"
              onChange={(values) =>
                setRuleDraft({ ...ruleDraft, hosts: values })
              }
            />
          </div>
          <div className="ma-field">
            <span className="ma-field__label">端口</span>
            <Select
              aria-label="端口"
              mode="tags"
              value={(ruleDraft.ports ?? []).map(String)}
              tokenSeparators={[',', ' ']}
              placeholder="443"
              onChange={(values) =>
                setRuleDraft({ ...ruleDraft, ports: parsePorts(values) })
              }
            />
            <span className="ma-field__hint">1–65535，留空等于全部端口</span>
          </div>
          <div className="ma-field">
            <span className="ma-field__label">
              适用产品<em>留空等于全部</em>
            </span>
            <Select
              aria-label="适用产品"
              mode="multiple"
              value={ruleDraft.products ?? []}
              options={productOptions}
              placeholder="全部产品"
              onChange={(values) =>
                setRuleDraft({ ...ruleDraft, products: values })
              }
            />
          </div>
          <div className="ma-field ma-field--wide">
            <span className="ma-field__label">
              适用终端<em>留空等于全部</em>
            </span>
            <Select
              aria-label="适用终端"
              mode="multiple"
              value={ruleDraft.endpoints ?? []}
              options={endpointOptions}
              placeholder={endpointsLoaded ? '全部终端' : '正在加载终端…'}
              loading={!endpointsLoaded}
              showSearch={{ optionFilterProp: 'label' }}
              onChange={(values) =>
                setRuleDraft({ ...ruleDraft, endpoints: values })
              }
            />
          </div>
          <div className="ma-field ma-field--wide">
            <span className="ma-field__label">
              进程<em>仅本地代理层生效</em>
            </span>
            <Select
              aria-label="进程"
              mode="tags"
              value={ruleDraft.processes ?? []}
              tokenSeparators={[',']}
              placeholder="/usr/bin/curl"
              onChange={(values) =>
                setRuleDraft({ ...ruleDraft, processes: values })
              }
            />
          </div>
          <div className="ma-field ma-field--wide">
            <span className="ma-field__label">
              原因<em>写入审计记录</em>
            </span>
            <Input
              aria-label="规则原因"
              value={ruleDraft.reason ?? ''}
              placeholder="例如：未批准的模型中转站"
              onChange={(event) =>
                setRuleDraft({ ...ruleDraft, reason: event.target.value })
              }
            />
          </div>
        </div>
      </Modal>

      <Modal
        title="发布模型访问控制策略"
        open={publishOpen}
        onCancel={() => setPublishOpen(false)}
        onOk={() => void onPublish()}
        okText={publishMode === 'block' ? '发布为阻断' : '发布为观察'}
        okButtonProps={{
          danger: publishMode === 'block',
          disabled:
            allowlistMode || (publishMode === 'block' && !blockPublishAllowed),
        }}
        confirmLoading={busy}
        width={520}
        destroyOnHidden
      >
        <div className="ma-publish">
          <div className="ma-publish__summary">
            <span>
              规则 <b>{rules.length}</b> 条
            </span>
            <span>
              阻断规则 <b>{blockRuleCount}</b> 条
            </span>
            {dirty ? (
              <Tag color="orange">发布前会先保存当前修改</Tag>
            ) : (
              <Tag color="green">内容已保存</Tag>
            )}
          </div>
          <Radio.Group
            value={publishMode}
            onChange={(event) => setPublishMode(event.target.value)}
            className="ma-publish__group"
          >
            <Radio
              value="observe"
              className={`ma-publish__radio ${publishMode === 'observe' ? 'is-active' : ''}`}
            >
              <strong>观察</strong>
              <em>下发并记录执行证据，不阻断访问；建议先观察确认覆盖范围。</em>
            </Radio>
            <Radio
              value="block"
              disabled={!blockPublishAllowed}
              className={`ma-publish__radio ${publishMode === 'block' ? 'is-active' : ''}`}
            >
              <strong>阻断</strong>
              <em>
                {allowlistMode
                  ? '白名单模式尚未启用，无法发布阻断。'
                  : hasBlock
                    ? '命中规则的地址在端点执行层被阻断。'
                    : '当前策略没有阻断规则，无法以阻断模式发布。'}
                {!allowlistMode && hasBlock && !canPublishBlock
                  ? ' 你没有发布阻断策略的权限。'
                  : ''}
              </em>
            </Radio>
          </Radio.Group>
          {allowlistMode ? (
            <Alert
              type="error"
              showIcon
              title="白名单模式尚未启用"
              description="默认动作为“阻断”的策略无法发布；请改为默认允许，并添加显式的阻断规则。"
            />
          ) : null}
          {publishMode === 'block' ? (
            <Alert
              type="warning"
              showIcon
              title="阻断会立即影响已验证端点上命中地址的访问"
              description="仅对已应用策略的端点生效；请在发布后核对执行层状态与地址探测结果。"
            />
          ) : null}
        </div>
      </Modal>
    </div>
  );
}
