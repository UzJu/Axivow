import {
  ApartmentOutlined,
  AppstoreOutlined,
  CheckCircleFilled,
  CheckCircleOutlined,
  DeleteOutlined,
  EditOutlined,
  EyeOutlined,
  PlusOutlined,
  SearchOutlined,
  StopOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import { useModel } from '@umijs/max';
import {
  Alert,
  App,
  Badge,
  Button,
  Empty,
  Input,
  Popconfirm,
  Segmented,
  Spin,
  Switch,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useCallback, useEffect, useMemo, useState } from 'react';
import type {
  SensitiveDetector,
  SensitiveRule,
} from '@/services/ant-design-pro/api';
import {
  getSensitiveProtectionConfig,
  publishSensitiveProtectionConfig,
  saveSensitiveProtectionConfig,
} from '@/services/axivow/sensitive-protection';
import { severityOf, severityTone } from '@/utils/sensitive-severity';
import DetectorModal from './detector-modal';
import RuleModal from './rule-modal';
import './style.less';

const statusColor: Record<string, string> = {
  draft: 'default',
  validated: 'blue',
  observe_published: 'cyan',
  block_published: 'red',
  superseded: 'default',
  rolled_back: 'orange',
};

const statusLabel: Record<string, string> = {
  draft: '未发布',
  validated: '已校验',
  observe_published: '已发布 Observe',
  block_published: '已发布 Block',
  superseded: '已被取代',
  rolled_back: '已回滚',
};

type DetectorScope = 'all' | 'builtin' | 'custom' | 'disabled';
type PanelTab = 'detectors' | 'rules';

const categoryGroups = [
  {
    key: 'secret',
    title: '密钥与私钥',
    hint: 'PEM 私钥、JWT、连接串与认证头',
  },
  {
    key: 'cloud',
    title: '云厂商凭据',
    hint: 'AWS、GCP、Azure、阿里云、腾讯云与常见 SaaS 令牌',
  },
  {
    key: 'credential',
    title: '口令与账号',
    hint: 'password、token、api_key 等赋值型凭据',
  },
  {
    key: 'finance',
    title: '金融数据',
    hint: 'IBAN、SWIFT/BIC 与加密货币钱包地址',
  },
  {
    key: 'pii',
    title: '个人信息',
    hint: '身份证、银行卡、SSN、护照、邮箱与电话',
  },
  { key: 'other', title: '其他分类', hint: '' },
] as const;

const groupRepresentative: Record<string, string> = {
  secret: 'secret.private_key',
  cloud: 'cloud.aws_access_key',
  credential: 'credential.password',
  finance: 'finance.iban',
  pii: 'pii.email',
};

function groupKeyOf(category: string) {
  if (category.startsWith('secret.')) return 'secret';
  if (category.startsWith('cloud.')) return 'cloud';
  if (category.startsWith('credential.')) return 'credential';
  if (category.startsWith('finance.')) return 'finance';
  if (category.startsWith('pii.')) return 'pii';
  return 'other';
}

function categoryTone(category: string) {
  return severityTone(severityOf(category));
}

function groupTone(key: string) {
  const category = groupRepresentative[key];
  return category ? severityTone(severityOf(category)) : 'other';
}

/**
 * 敏感信息防护：识别规则、运行规则与执行模式由控制台配置，后端保存为不可变
 * 策略版本并随签名快照下发；Agent 内置分类只是未收到策略时的默认兜底。
 */
export default function SensitiveProtectionPage() {
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canDraft = permissions.includes('policies:draft');
  const canPublishObserve = permissions.includes('policies:publish_observe');
  const canPublishBlock = permissions.includes('policies:publish_block');

  const [detectors, setDetectors] = useState<SensitiveDetector[]>([]);
  const [rules, setRules] = useState<SensitiveRule[]>([]);
  const [mode, setMode] = useState<'observe' | 'block'>('observe');
  const [captureOriginal, setCaptureOriginal] = useState(false);
  const [policyStatus, setPolicyStatus] = useState('draft');
  const [revision, setRevision] = useState(0);
  const [policyId, setPolicyId] = useState('');
  const [dirty, setDirty] = useState(false);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [tab, setTab] = useState<PanelTab>('detectors');
  const [scope, setScope] = useState<DetectorScope>('all');
  const [keyword, setKeyword] = useState('');
  const [detectorModal, setDetectorModal] = useState<{
    open: boolean;
    initial?: SensitiveDetector | null;
  }>({ open: false });
  const [ruleModal, setRuleModal] = useState<{
    open: boolean;
    initial?: SensitiveRule | null;
  }>({ open: false });

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const data = await getSensitiveProtectionConfig();
      setDetectors(data.detectors ?? []);
      setRules(data.rules ?? []);
      setMode(data.mode === 'block' ? 'block' : 'observe');
      setCaptureOriginal(data.capture_original === true);
      setPolicyStatus(data.status || 'draft');
      setRevision(data.current_revision ?? 0);
      setPolicyId(data.policy_id ?? '');
      setDirty(false);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载敏感信息防护配置失败');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const stats = useMemo(() => {
    const builtin = detectors.filter((d) => d.builtin).length;
    return {
      builtin,
      custom: detectors.length - builtin,
      enabled: detectors.filter((d) => d.enabled).length,
    };
  }, [detectors]);

  const groups = useMemo(() => {
    const q = keyword.trim().toLowerCase();
    const visible = detectors.filter((detector) => {
      if (scope === 'builtin' && !detector.builtin) return false;
      if (scope === 'custom' && detector.builtin) return false;
      if (scope === 'disabled' && detector.enabled) return false;
      if (!q) return true;
      return [
        detector.category,
        detector.name,
        detector.description,
        detector.pattern,
      ]
        .filter(Boolean)
        .some((value) => value?.toLowerCase().includes(q));
    });
    return categoryGroups
      .map((group) => ({
        ...group,
        items: visible.filter((d) => groupKeyOf(d.category) === group.key),
      }))
      .filter((group) => group.items.length > 0);
  }, [detectors, keyword, scope]);

  const sortedRules = useMemo(
    () => [...rules].sort((a, b) => a.priority - b.priority),
    [rules],
  );

  const persist = async (targetMode: 'observe' | 'block') => {
    const result = await saveSensitiveProtectionConfig({
      mode: targetMode,
      detectors,
      rules,
      capture_original: captureOriginal,
    });
    setPolicyId(result.policy_id);
    setRevision(result.revision);
    return result;
  };

  const saveDraft = async () => {
    if (!canDraft) return;
    setBusy(true);
    try {
      const result = await persist(mode);
      await load();
      message.success(
        `已保存版本 ${result.revision}（${result.hash.slice(0, 8)}），尚未下发`,
      );
    } catch (err) {
      message.error(err instanceof Error ? err.message : '保存失败');
    } finally {
      setBusy(false);
    }
  };

  const publish = async (targetMode: 'observe' | 'block') => {
    setBusy(true);
    try {
      await persist(targetMode);
      const policy = await publishSensitiveProtectionConfig(targetMode);
      setPolicyStatus(policy.status);
      await load();
      message.success(
        targetMode === 'block'
          ? '已发布 Block 策略；各终端需在下一次策略同步时确认并应用'
          : '已发布 Observe 策略；只记录命中，不改变运行时行为',
      );
    } catch (err) {
      message.error(err instanceof Error ? err.message : '发布失败');
    } finally {
      setBusy(false);
    }
  };

  const updateDetector = (next: SensitiveDetector) => {
    setDetectors((prev) => {
      const exists = prev.some((d) => d.category === next.category);
      return exists
        ? prev.map((d) => (d.category === next.category ? next : d))
        : [...prev, next];
    });
    setDirty(true);
    setDetectorModal({ open: false });
  };

  const toggleDetector = (category: string, enabled: boolean) => {
    setDetectors((prev) =>
      prev.map((d) => (d.category === category ? { ...d, enabled } : d)),
    );
    setDirty(true);
  };

  const removeDetector = (category: string) => {
    setDetectors((prev) => prev.filter((d) => d.category !== category));
    setDirty(true);
  };

  const saveRule = (rule: SensitiveRule) => {
    setRules((prev) => {
      const exists = prev.some((r) => r.id === rule.id);
      return exists
        ? prev.map((r) => (r.id === rule.id ? rule : r))
        : [...prev, rule];
    });
    setDirty(true);
    setRuleModal({ open: false });
  };

  const removeRule = (id: string) => {
    setRules((prev) => prev.filter((r) => r.id !== id));
    setDirty(true);
  };

  if (error) {
    return <Alert type="error" showIcon title={error} />;
  }

  const scopeOptions = [
    { value: 'all', label: `全部 ${detectors.length}` },
    { value: 'builtin', label: `内置 ${stats.builtin}` },
    { value: 'custom', label: `自定义 ${stats.custom}` },
    { value: 'disabled', label: `已停用 ${detectors.length - stats.enabled}` },
  ];

  const enabledRatio = detectors.length
    ? Math.round((stats.enabled / detectors.length) * 100)
    : 0;

  return (
    <Spin spinning={loading}>
      <div className="sp-page">
        <section className="sp-hero">
          <div className="sp-hero__main">
            <div className="sp-hero__eyebrow">安全防护 · 运行时数据防泄漏</div>
            <div className="sp-hero__title">
              <h1>敏感信息防护</h1>
              <Tag color={statusColor[policyStatus] ?? 'default'}>
                {statusLabel[policyStatus] ?? policyStatus}
              </Tag>
              <span className="sp-version">版本 {revision}</span>
              {dirty ? (
                <Badge status="processing" text="有未保存修改" />
              ) : (
                <Badge status="success" text="与已保存版本一致" />
              )}
            </div>
            <p className="sp-hero__desc">
              识别规则决定“什么算敏感”，运行规则决定“在哪个事件、哪个字段、采取什么动作”。
              发布后在下次策略同步时下发，Agent 内置分类只作兜底。
            </p>
          </div>
          <div className="sp-hero__actions">
            <Button onClick={saveDraft} loading={busy} disabled={!canDraft}>
              保存草稿
            </Button>
            <Button
              type="primary"
              loading={busy}
              disabled={!canPublishObserve}
              onClick={() => publish('observe')}
            >
              发布为 Observe
            </Button>
            <Popconfirm
              title="发布 Block 策略？"
              description="阻断只在已验证的同步控制点执行，未确认应用不等于已生效。"
              onConfirm={() => publish('block')}
            >
              <Button danger loading={busy} disabled={!canPublishBlock}>
                发布为 Block
              </Button>
            </Popconfirm>
          </div>
        </section>

        <section className="sp-stats" aria-label="策略概况">
          <div className="sp-stat">
            <span className="sp-stat__icon">
              <AppstoreOutlined />
            </span>
            <div className="sp-stat__body">
              <span className="sp-stat__label">识别分类</span>
              <strong className="sp-stat__value">{detectors.length}</strong>
              <em className="sp-stat__hint">
                内置 {stats.builtin} · 自定义 {stats.custom}
              </em>
            </div>
          </div>
          <div className="sp-stat">
            <span className="sp-stat__icon">
              <CheckCircleOutlined />
            </span>
            <div className="sp-stat__body">
              <span className="sp-stat__label">已启用</span>
              <strong className="sp-stat__value">{stats.enabled}</strong>
              <em className="sp-stat__hint">
                {enabledRatio}% 的分类参与运行时匹配
              </em>
              <span className="sp-stat__bar" aria-hidden="true">
                <i style={{ width: `${enabledRatio}%` }} />
              </span>
            </div>
          </div>
          <div className="sp-stat">
            <span className="sp-stat__icon">
              <ApartmentOutlined />
            </span>
            <div className="sp-stat__body">
              <span className="sp-stat__label">运行规则</span>
              <strong className="sp-stat__value">{rules.length}</strong>
              <em className="sp-stat__hint">按优先级在同步控制点执行</em>
            </div>
          </div>
          <div className="sp-stat">
            <span className="sp-stat__icon">
              <ThunderboltOutlined />
            </span>
            <div className="sp-stat__body">
              <span className="sp-stat__label">执行模式</span>
              <strong className="sp-stat__value is-text">
                {mode === 'block' ? 'Block' : 'Observe'}
              </strong>
              <em className="sp-stat__hint">
                {mode === 'block'
                  ? '满足控制点条件时阻断'
                  : '只记录命中，不改变行为'}
              </em>
            </div>
          </div>
        </section>

        <section className="sp-mode">
          <div className="sp-mode__head">
            <h2>执行模式</h2>
          </div>
          <div className="sp-mode__options">
            <button
              type="button"
              aria-pressed={mode === 'observe'}
              className={`sp-mode__card ${mode === 'observe' ? 'is-active' : ''}`}
              disabled={!canDraft}
              onClick={() => {
                if (mode === 'observe') return;
                setMode('observe');
                setDirty(true);
              }}
            >
              <span className="sp-mode__icon is-observe">
                <EyeOutlined />
              </span>
              <span className="sp-mode__copy">
                <strong>Observe · 只记录</strong>
                <em>所有命中只记录并脱敏上报，不影响 AI Agent 的运行。</em>
              </span>
              <span className="sp-mode__check" aria-hidden="true">
                {mode === 'observe' ? <CheckCircleFilled /> : null}
              </span>
            </button>
            <button
              type="button"
              aria-pressed={mode === 'block'}
              className={`sp-mode__card ${mode === 'block' ? 'is-active' : ''}`}
              disabled={!canDraft}
              onClick={() => {
                if (mode === 'block') return;
                setMode('block');
                setDirty(true);
              }}
            >
              <span className="sp-mode__icon is-block">
                <StopOutlined />
              </span>
              <span className="sp-mode__copy">
                <strong>Block · 同步阻断</strong>
                <em>
                  仅在已验证的同步控制点执行阻断或改写；其他事件保持观察。
                </em>
              </span>
              <span className="sp-mode__check" aria-hidden="true">
                {mode === 'block' ? <CheckCircleFilled /> : null}
              </span>
            </button>
          </div>
          <div
            style={{
              display: 'flex',
              gap: 16,
              alignItems: 'flex-start',
              justifyContent: 'space-between',
              marginTop: 16,
              paddingTop: 16,
              borderTop: '1px solid rgba(5, 5, 5, 0.08)',
            }}
          >
            <div>
              <strong>采集命中原文样本</strong>
              <p style={{ margin: '4px 0 0', opacity: 0.72 }}>
                命中敏感字段时最多采集 512
                字节原文，仅用于安全调查。原文会以明文写入事件存储；
                保存并发布后 Agent 才会收到该开关。
              </p>
            </div>
            <Switch
              aria-label="采集命中原文样本"
              checked={captureOriginal}
              disabled={!canDraft}
              onChange={(checked) => {
                setCaptureOriginal(checked);
                setDirty(true);
              }}
            />
          </div>
          {!canDraft ? (
            <p className="sp-hint">
              当前账号没有 policies:draft 权限：配置只读。
            </p>
          ) : null}
        </section>

        <section className="sp-panel">
          <div className="sp-panel__tabs">
            <Segmented
              value={tab}
              onChange={(value) => setTab(value as PanelTab)}
              options={[
                { value: 'detectors', label: `识别规则 · ${detectors.length}` },
                { value: 'rules', label: `运行规则 · ${rules.length}` },
              ]}
            />
          </div>

          {tab === 'detectors' ? (
            <>
              <div className="sp-panel__bar">
                <div className="sp-panel__bar-left">
                  <Segmented
                    size="small"
                    value={scope}
                    onChange={(value) => setScope(value as DetectorScope)}
                    options={scopeOptions}
                  />
                  <Input
                    allowClear
                    prefix={<SearchOutlined />}
                    placeholder="搜索名称、分类或正则"
                    value={keyword}
                    onChange={(event) => setKeyword(event.target.value)}
                    className="sp-search"
                    aria-label="搜索识别分类"
                  />
                </div>
                <Button
                  type="primary"
                  icon={<PlusOutlined />}
                  disabled={!canDraft}
                  onClick={() =>
                    setDetectorModal({ open: true, initial: null })
                  }
                >
                  新增自定义类别
                </Button>
              </div>

              {groups.length === 0 ? (
                <div className="sp-empty">
                  <Empty
                    image={Empty.PRESENTED_IMAGE_SIMPLE}
                    description="没有匹配的识别分类"
                  />
                </div>
              ) : (
                groups.map((group) => (
                  <div className="sp-group" key={group.key}>
                    <div className="sp-group__head">
                      <span
                        className={`sp-dot sp-tone-${groupTone(group.key)}`}
                        aria-hidden="true"
                      />
                      <h3>{group.title}</h3>
                      <span className="sp-group__count">
                        {group.items.length}
                      </span>
                      {group.hint ? <em>{group.hint}</em> : null}
                    </div>
                    <div className="sp-group__list">
                      {group.items.map((detector) => (
                        <article
                          key={detector.category}
                          className={`sp-detector ${detector.enabled ? '' : 'is-off'}`}
                        >
                          <div className="sp-detector__head">
                            <strong>
                              {detector.name || detector.category}
                            </strong>
                            <code
                              className={`sp-code-chip sp-tone-${categoryTone(detector.category)}`}
                            >
                              {detector.category}
                            </code>
                            <span
                              className={`sp-badge ${detector.builtin ? '' : 'is-custom'}`}
                            >
                              {detector.builtin ? '内置' : '自定义'}
                            </span>
                            {detector.validator &&
                            detector.validator !== 'none' ? (
                              <span className="sp-validator" title="附加校验器">
                                {detector.validator}
                              </span>
                            ) : null}
                          </div>
                          <p
                            className="sp-detector__desc"
                            title={detector.description || undefined}
                          >
                            {detector.description || '未填写说明'}
                          </p>
                          <div className="sp-regex">
                            <Typography.Text
                              code
                              copyable={{ text: detector.pattern }}
                              ellipsis={{ tooltip: detector.pattern }}
                              className="sp-regex__code"
                            >
                              {detector.pattern}
                            </Typography.Text>
                          </div>
                          <div className="sp-detector__side">
                            <span
                              className={`sp-enabled ${detector.enabled ? 'is-on' : ''}`}
                            >
                              <i />
                              {detector.enabled ? '参与匹配' : '已停用'}
                            </span>
                            <Switch
                              size="small"
                              checked={detector.enabled}
                              disabled={!canDraft}
                              aria-label={`启用 ${detector.name || detector.category}`}
                              onChange={(checked) =>
                                toggleDetector(detector.category, checked)
                              }
                            />
                            <span className="sp-detector__ops">
                              <Tooltip title="编辑">
                                <Button
                                  type="text"
                                  size="small"
                                  icon={<EditOutlined />}
                                  aria-label="编辑分类"
                                  disabled={!canDraft}
                                  onClick={() =>
                                    setDetectorModal({
                                      open: true,
                                      initial: detector,
                                    })
                                  }
                                />
                              </Tooltip>
                              {detector.builtin ? null : (
                                <Popconfirm
                                  title="删除该自定义分类？"
                                  onConfirm={() =>
                                    removeDetector(detector.category)
                                  }
                                >
                                  <Tooltip title="删除">
                                    <Button
                                      type="text"
                                      size="small"
                                      danger
                                      icon={<DeleteOutlined />}
                                      aria-label="删除分类"
                                      disabled={!canDraft}
                                    />
                                  </Tooltip>
                                </Popconfirm>
                              )}
                            </span>
                          </div>
                        </article>
                      ))}
                    </div>
                  </div>
                ))
              )}
            </>
          ) : (
            <>
              <div className="sp-panel__bar">
                <span className="sp-panel__hint">
                  按优先级从高到低匹配；未命中任何规则的事件保持观察。
                </span>
                <Button
                  type="primary"
                  icon={<PlusOutlined />}
                  disabled={!canDraft}
                  onClick={() => setRuleModal({ open: true, initial: null })}
                >
                  新增运行规则
                </Button>
              </div>

              {sortedRules.length === 0 ? (
                <div className="sp-empty sp-empty--rules">
                  <Empty
                    image={Empty.PRESENTED_IMAGE_SIMPLE}
                    description="还没有运行规则：命中只会被记录并上报，不会改写或阻断。"
                  >
                    <Button
                      type="primary"
                      disabled={!canDraft}
                      onClick={() =>
                        setRuleModal({ open: true, initial: null })
                      }
                    >
                      新增第一条规则
                    </Button>
                  </Empty>
                </div>
              ) : (
                <div className="sp-rules">
                  {sortedRules.map((rule) => (
                    <div className="sp-rule" key={rule.id}>
                      <span className="sp-rule__prio" title="优先级">
                        P{rule.priority}
                      </span>
                      <div className="sp-rule__flow">
                        <code>{rule.event}</code>
                        <span className="sp-arrow" aria-hidden="true">
                          →
                        </span>
                        <code>{rule.field || '任意可见字段'}</code>
                        <span className="sp-arrow" aria-hidden="true">
                          →
                        </span>
                        <code
                          className={`sp-code-chip sp-tone-${categoryTone(rule.detector)}`}
                        >
                          {rule.detector}
                        </code>
                        <span className="sp-arrow" aria-hidden="true">
                          →
                        </span>
                        <span
                          className={`sp-action ${rule.action === 'deny' ? 'is-deny' : 'is-redact'}`}
                        >
                          {rule.action === 'deny'
                            ? 'deny · 阻断'
                            : 'redact · 改写'}
                        </span>
                      </div>
                      <div className="sp-rule__ops">
                        <Tooltip title="编辑">
                          <Button
                            type="text"
                            size="small"
                            icon={<EditOutlined />}
                            aria-label="编辑规则"
                            disabled={!canDraft}
                            onClick={() =>
                              setRuleModal({ open: true, initial: rule })
                            }
                          />
                        </Tooltip>
                        <Popconfirm
                          title="删除该规则？"
                          onConfirm={() => removeRule(rule.id)}
                        >
                          <Tooltip title="删除">
                            <Button
                              type="text"
                              size="small"
                              danger
                              icon={<DeleteOutlined />}
                              aria-label="删除规则"
                              disabled={!canDraft}
                            />
                          </Tooltip>
                        </Popconfirm>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </>
          )}
        </section>

        <Typography.Paragraph type="secondary">
          发布、送达与执行是不同事实：发布后由 Agent
          下次同步确认并应用，实际命中与改写结果以“敏感数据事件”为准。组织只下发最近发布的一个策略版本。
          <Tooltip title="若之后在其他策略入口发布了更新版本，本策略需要重新发布才会再次下发。">
            <span style={{ marginInlineStart: 8, cursor: 'help' }}>
              版本说明
            </span>
          </Tooltip>
          {policyId ? '' : '当前组织尚未创建该策略，首次保存会自动创建。'}
        </Typography.Paragraph>
      </div>

      <DetectorModal
        open={detectorModal.open}
        initial={detectorModal.initial}
        existing={detectors}
        onCancel={() => setDetectorModal({ open: false })}
        onSubmit={updateDetector}
      />
      <RuleModal
        open={ruleModal.open}
        initial={ruleModal.initial}
        detectors={detectors}
        existing={rules}
        onCancel={() => setRuleModal({ open: false })}
        onSubmit={saveRule}
      />
    </Spin>
  );
}
