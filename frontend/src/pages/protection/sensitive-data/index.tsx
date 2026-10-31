import type { ProColumns } from '@ant-design/pro-components';
import { ProCard, ProTable } from '@ant-design/pro-components';
import { useModel } from '@umijs/max';
import {
  Alert,
  App,
  Badge,
  Button,
  Popconfirm,
  Radio,
  Space,
  Spin,
  Switch,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import { useCallback, useEffect, useMemo, useState } from 'react';
import type {
  SensitiveDetector,
  SensitiveRule,
} from '@/services/ant-design-pro/api';
import {
  getSensitiveProtection,
  publishSensitiveProtection,
  saveSensitiveProtection,
} from '@/services/ant-design-pro/api';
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

function detectorColor(category: string) {
  if (category.startsWith('secret.')) return 'red';
  if (category.startsWith('credential.')) return 'volcano';
  if (category.startsWith('pii.')) return 'geekblue';
  return 'purple';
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
  const [policyStatus, setPolicyStatus] = useState('draft');
  const [revision, setRevision] = useState(0);
  const [policyId, setPolicyId] = useState('');
  const [dirty, setDirty] = useState(false);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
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
      const data = await getSensitiveProtection();
      setDetectors(data.detectors ?? []);
      setRules(data.rules ?? []);
      setMode(data.mode === 'block' ? 'block' : 'observe');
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

  const persist = async (targetMode: 'observe' | 'block') => {
    const result = await saveSensitiveProtection({
      mode: targetMode,
      detectors,
      rules,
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
      const policy = await publishSensitiveProtection(targetMode);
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

  const detectorColumns: ProColumns<SensitiveDetector>[] = [
    {
      title: '分类',
      dataIndex: 'category',
      width: 220,
      render: (_, r) => (
        <Space orientation="vertical" size={2}>
          <Tag color={detectorColor(r.category)} bordered={false}>
            {r.category}
          </Tag>
          <Typography.Text type="secondary" className="sensitive-mono">
            {r.validator ? `validator: ${r.validator}` : '无附加校验'}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: '名称与说明',
      dataIndex: 'name',
      render: (_, r) => (
        <Space orientation="vertical" size={2}>
          <Typography.Text strong>{r.name || r.category}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {r.description || '—'}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: '来源',
      dataIndex: 'builtin',
      width: 90,
      render: (_, r) =>
        r.builtin ? (
          <Tag color="blue">内置</Tag>
        ) : (
          <Tag color="purple">自定义</Tag>
        ),
    },
    {
      title: '正则',
      dataIndex: 'pattern',
      width: 280,
      render: (_, r) => (
        <Typography.Text
          code
          copyable={{ text: r.pattern }}
          ellipsis={{ tooltip: r.pattern }}
          style={{ maxWidth: 260 }}
        >
          {r.pattern}
        </Typography.Text>
      ),
    },
    {
      title: '启用',
      dataIndex: 'enabled',
      width: 72,
      render: (_, r) => (
        <Switch
          size="small"
          checked={r.enabled}
          disabled={!canDraft}
          onChange={(checked) => toggleDetector(r.category, checked)}
        />
      ),
    },
    {
      title: '操作',
      valueType: 'option',
      width: 110,
      render: (_, r) => [
        <Button
          key="edit"
          type="link"
          size="small"
          disabled={!canDraft}
          onClick={() => setDetectorModal({ open: true, initial: r })}
        >
          编辑
        </Button>,
        r.builtin ? null : (
          <Popconfirm
            key="del"
            title="删除该自定义分类？"
            onConfirm={() => removeDetector(r.category)}
          >
            <Button type="link" size="small" danger disabled={!canDraft}>
              删除
            </Button>
          </Popconfirm>
        ),
      ],
    },
  ];

  const ruleColumns: ProColumns<SensitiveRule>[] = [
    {
      title: '规则 ID',
      dataIndex: 'id',
      width: 190,
      render: (_, r) => <Typography.Text code>{r.id}</Typography.Text>,
    },
    {
      title: '事件',
      dataIndex: 'event',
      width: 190,
      render: (_, r) => <Tag color="blue">{r.event}</Tag>,
    },
    {
      title: '字段',
      dataIndex: 'field',
      width: 170,
      render: (_, r) =>
        r.field ? (
          <Typography.Text code>{r.field}</Typography.Text>
        ) : (
          '任意可见字段'
        ),
    },
    {
      title: '检测分类',
      dataIndex: 'detector',
      width: 180,
      render: (_, r) => (
        <Tag color={detectorColor(r.detector)} bordered={false}>
          {r.detector}
        </Tag>
      ),
    },
    {
      title: '动作',
      dataIndex: 'action',
      width: 150,
      render: (_, r) =>
        r.action === 'deny' ? (
          <Tag color="red">deny · 阻断</Tag>
        ) : (
          <Tag color="orange">redact · 改写</Tag>
        ),
    },
    {
      title: '优先级',
      dataIndex: 'priority',
      width: 90,
    },
    {
      title: '操作',
      valueType: 'option',
      width: 110,
      render: (_, r) => [
        <Button
          key="edit"
          type="link"
          size="small"
          disabled={!canDraft}
          onClick={() => setRuleModal({ open: true, initial: r })}
        >
          编辑
        </Button>,
        <Popconfirm
          key="del"
          title="删除该规则？"
          onConfirm={() => removeRule(r.id)}
        >
          <Button type="link" size="small" danger disabled={!canDraft}>
            删除
          </Button>
        </Popconfirm>,
      ],
    },
  ];

  if (error) {
    return <Alert type="error" showIcon title={error} />;
  }

  const pagination = {
    defaultPageSize: 8,
    hideOnSinglePage: true,
    showSizeChanger: false,
  } as const;

  return (
    <Spin spinning={loading}>
      <ProCard variant="outlined" className="sensitive-header">
        <div className="sensitive-header__top">
          <div className="sensitive-header__title">
            <Space size={10} wrap>
              <Typography.Title level={4} style={{ margin: 0 }}>
                敏感信息防护
              </Typography.Title>
              <Tag color={statusColor[policyStatus] ?? 'default'}>
                {statusLabel[policyStatus] ?? policyStatus}
              </Tag>
              <Typography.Text type="secondary">
                版本 {revision}
              </Typography.Text>
              {dirty ? (
                <Badge status="processing" text="有未保存修改" />
              ) : (
                <Badge status="default" text="与已保存版本一致" />
              )}
            </Space>
            <Typography.Paragraph
              type="secondary"
              style={{ margin: '8px 0 0' }}
            >
              识别规则决定“什么算敏感”，运行规则决定“在哪个事件、哪个字段、采取什么动作”。
              保存生成不可变版本；发布后随签名策略快照下发，Agent
              内置分类只作兜底。
            </Typography.Paragraph>
          </div>
          <Space wrap>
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
          </Space>
        </div>

        <div className="sensitive-metrics">
          <div>
            <span>识别分类</span>
            <strong>{detectors.length}</strong>
            <em>
              内置 {stats.builtin} · 自定义 {stats.custom}
            </em>
          </div>
          <div>
            <span>已启用</span>
            <strong>{stats.enabled}</strong>
            <em>关闭的分类不会参与运行时匹配</em>
          </div>
          <div>
            <span>运行规则</span>
            <strong>{rules.length}</strong>
            <em>按优先级在同步控制点执行</em>
          </div>
          <div>
            <span>执行模式</span>
            <strong>{mode === 'block' ? 'Block' : 'Observe'}</strong>
            <em>
              {mode === 'block'
                ? '满足控制点条件时阻断'
                : '只记录命中，不改变行为'}
            </em>
          </div>
        </div>

        <div className="sensitive-mode">
          <Radio.Group
            value={mode}
            onChange={(e) => {
              setMode(e.target.value);
              setDirty(true);
            }}
            disabled={!canDraft}
            optionType="button"
            buttonStyle="solid"
            options={[
              { value: 'observe', label: 'Observe · 只记录' },
              { value: 'block', label: 'Block · 同步阻断' },
            ]}
          />
          <Typography.Text type="secondary">
            {mode === 'block'
              ? '仅在已验证的同步控制点执行阻断或改写；其他事件保持观察。'
              : '所有命中只记录并脱敏上报，不影响 AI Agent 的运行。'}
          </Typography.Text>
        </div>
        {!canDraft && (
          <Typography.Text type="secondary">
            当前账号没有 policies:draft 权限：配置只读。
          </Typography.Text>
        )}
      </ProCard>

      <ProCard
        variant="outlined"
        style={{ marginTop: 16 }}
        styles={{ body: { paddingTop: 8 } }}
      >
        <Tabs
          items={[
            {
              key: 'detectors',
              label: `识别规则 · ${detectors.length}`,
              children: (
                <ProTable<SensitiveDetector>
                  rowKey="category"
                  headerTitle="敏感数据类别"
                  toolBarRender={() => [
                    <Button
                      key="add"
                      type="primary"
                      disabled={!canDraft}
                      onClick={() =>
                        setDetectorModal({ open: true, initial: null })
                      }
                    >
                      新增自定义类别
                    </Button>,
                  ]}
                  search={false}
                  pagination={pagination}
                  options={false}
                  columns={detectorColumns}
                  dataSource={detectors}
                  scroll={{ x: 1050 }}
                />
              ),
            },
            {
              key: 'rules',
              label: `运行规则 · ${rules.length}`,
              children: (
                <ProTable<SensitiveRule>
                  rowKey="id"
                  headerTitle="事件、字段与动作"
                  toolBarRender={() => [
                    <Button
                      key="add"
                      type="primary"
                      disabled={!canDraft}
                      onClick={() =>
                        setRuleModal({ open: true, initial: null })
                      }
                    >
                      新增运行规则
                    </Button>,
                  ]}
                  search={false}
                  pagination={pagination}
                  options={false}
                  columns={ruleColumns}
                  dataSource={rules}
                  scroll={{ x: 1000 }}
                />
              ),
            },
          ]}
        />
      </ProCard>

      <Alert
        style={{ marginTop: 16 }}
        type="info"
        showIcon
        title="发布、送达与执行是不同事实"
        description={`策略发布后由 Agent 在下次同步时确认并应用；实际命中、Observe 与改写结果在“运行时安全 → 敏感数据事件”中查看。组织当前只下发最近发布的一个策略版本：若之后在其他策略入口发布了更新版本，本策略需要重新发布才会再次下发。${policyId ? '' : '当前组织尚未创建该策略，首次保存会自动创建。'}`}
      />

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
