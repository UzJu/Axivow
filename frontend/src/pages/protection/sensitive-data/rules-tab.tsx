import {
  DeleteOutlined,
  EditOutlined,
  PlusOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import {
  Button,
  Empty,
  Flex,
  Input,
  Popconfirm,
  Select,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useMemo, useState } from 'react';
import type {
  SensitiveDetector,
  SensitiveProtectionSnapshot,
  SensitiveRule,
} from '@/services/axivow/sensitive-protection';
import {
  blockIssueOf,
  detectorNameOf,
  isSyncEvent,
  ruleActionLabel,
  ruleActionTone,
  ruleFieldLabel,
} from './catalog';
import { diffRules } from './diff';
import RuleDrawer from './rule-drawer';

type Props = {
  rules: SensitiveRule[];
  detectors: SensitiveDetector[];
  published: SensitiveProtectionSnapshot | null;
  draftMode: 'observe' | 'block';
  canDraft: boolean;
  builtinCount: number;
  enabledCount: number;
  onSave: (rule: SensitiveRule) => void;
  onRemove: (id: string) => void;
  onOpenDetectors: () => void;
};

type Behavior = {
  label: string;
  color: string;
  note: string;
};

function currentBehavior(
  rule: SensitiveRule,
  published: SensitiveProtectionSnapshot | null,
): Behavior {
  if (!published) {
    return {
      label: '未发布',
      color: 'default',
      note: '策略尚未发布，规则不会生效。',
    };
  }
  const active = published.rules.find((candidate) => candidate.id === rule.id);
  const draftOnly = !active;
  const issue = blockIssueOf(rule, published.mode);
  if (issue) {
    return {
      label: '拦截模式下不可执行',
      color: 'warning',
      note: `${issue}；${draftOnly ? '发布前需修改。' : ''}`,
    };
  }
  const changed = active ? diffRules([active], [rule]).length > 0 : false;
  const suffix = changed ? '（按已发布版本）' : '';
  const effectiveMode =
    published.mode === 'observe'
      ? 'observe'
      : active?.mode || rule.mode || 'block';
  if (effectiveMode === 'observe') {
    return {
      label: '仅记录',
      color: 'blue',
      note: draftOnly
        ? '草稿规则，发布后只记录。'
        : `仅记录，不拦截${suffix}。`,
    };
  }
  const action = active?.action ?? rule.action;
  if (action === 'deny') {
    return {
      label: 'Gateway 拦截',
      color: 'red',
      note: draftOnly ? '草稿规则，发布后拦截。' : `命中即拒绝${suffix}。`,
    };
  }
  return {
    label: 'Gateway 脱敏',
    color: 'orange',
    note: draftOnly ? '草稿规则，发布后脱敏。' : `命中后替换转发${suffix}。`,
  };
}

/**
 * 运行规则默认页签：按优先级展示规则、当前实际行为，并说明端点与 Gateway
 * 的执行边界。规则由 AI Gateway 执行；端点只做分类检测和脱敏上报。
 */
export default function RulesTab({
  rules,
  detectors,
  published,
  draftMode,
  canDraft,
  builtinCount,
  enabledCount,
  onSave,
  onRemove,
  onOpenDetectors,
}: Props) {
  const [keyword, setKeyword] = useState('');
  const [eventFilter, setEventFilter] = useState<string | undefined>();
  const [actionFilter, setActionFilter] = useState<string | undefined>();
  const [drawer, setDrawer] = useState<{
    open: boolean;
    initial: SensitiveRule | null;
  }>({ open: false, initial: null });

  const eventOptions = useMemo(() => {
    const values = new Map<string, string>();
    for (const rule of rules) {
      values.set(rule.event, rule.event);
    }
    for (const value of [
      'UserPromptSubmit',
      'PreToolUse',
      'PermissionRequest',
      'PostToolUse',
      'SessionStart',
      'Stop',
    ]) {
      if (!values.has(value)) values.set(value, value);
    }
    return [...values.values()].sort().map((value) => ({
      value,
      label: value,
    }));
  }, [rules]);

  const filtered = useMemo(() => {
    const query = keyword.trim().toLowerCase();
    return [...rules]
      .filter((rule) => {
        if (eventFilter && rule.event !== eventFilter) return false;
        if (actionFilter && rule.action !== actionFilter) return false;
        if (!query) return true;
        return [
          rule.id,
          rule.event,
          rule.field,
          rule.detector,
          detectorNameOf(detectors, rule.detector),
        ]
          .filter(Boolean)
          .some((value) => value?.toLowerCase().includes(query));
      })
      .sort((a, b) => a.priority - b.priority || a.id.localeCompare(b.id));
  }, [rules, keyword, eventFilter, actionFilter, detectors]);

  const openCreate = () => setDrawer({ open: true, initial: null });
  const openEdit = (rule: SensitiveRule) =>
    setDrawer({ open: true, initial: rule });

  const columns: ColumnsType<SensitiveRule> = [
    {
      title: '优先级',
      dataIndex: 'priority',
      width: 78,
      render: (priority: number) => (
        <Tooltip title="用于列表排序与治理；Gateway 对同一字段按动作强度（阻断 > 改写 > 记录）执行。">
          <Tag style={{ fontVariantNumeric: 'tabular-nums' }}>P{priority}</Tag>
        </Tooltip>
      ),
    },
    {
      title: '规则名称',
      dataIndex: 'id',
      width: 180,
      render: (id: string) => <Typography.Text strong>{id}</Typography.Text>,
    },
    {
      title: '事件与字段',
      key: 'event',
      width: 230,
      render: (_, rule) => (
        <Space orientation="vertical" size={2}>
          <span>
            <Typography.Text code>{rule.event}</Typography.Text>
            <Typography.Text type="secondary"> → </Typography.Text>
            <Typography.Text code>{ruleFieldLabel(rule)}</Typography.Text>
          </span>
          <Tag color={isSyncEvent(rule.event) ? 'blue' : 'default'}>
            {isSyncEvent(rule.event) ? '同步控制点' : '仅观察'}
          </Tag>
        </Space>
      ),
    },
    {
      title: '识别分类',
      key: 'detector',
      width: 200,
      render: (_, rule) => (
        <Space orientation="vertical" size={2}>
          <Typography.Text>
            {detectorNameOf(detectors, rule.detector)}
          </Typography.Text>
          <Typography.Text type="secondary" code>
            {rule.detector}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: '配置动作',
      dataIndex: 'action',
      width: 116,
      render: (action: SensitiveRule['action'], rule) => (
        <Space orientation="vertical" size={2}>
          <Tag color={ruleActionTone(action)}>{ruleActionLabel(action)}</Tag>
          {rule.mode ? (
            <Tag color={rule.mode === 'block' ? 'red' : 'blue'}>
              规则级{rule.mode === 'block' ? '拦截' : '观察'}
            </Tag>
          ) : null}
        </Space>
      ),
    },
    {
      title: '当前行为',
      key: 'behavior',
      width: 220,
      render: (_, rule) => {
        const behavior = currentBehavior(rule, published);
        return (
          <Space orientation="vertical" size={2}>
            <Tag color={behavior.color}>{behavior.label}</Tag>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {behavior.note}
            </Typography.Text>
          </Space>
        );
      },
    },
    {
      title: '启用状态',
      key: 'enabled',
      width: 96,
      render: () => (
        <Tooltip title="运行规则没有独立启停字段；删除规则即停止在后续发布中生效。">
          <Tag color="green">启用</Tag>
        </Tooltip>
      ),
    },
    {
      title: '操作',
      key: 'ops',
      width: 96,
      render: (_, rule) => (
        <Space size={2}>
          <Tooltip title="编辑">
            <Button
              type="text"
              size="small"
              icon={<EditOutlined />}
              aria-label={`编辑规则 ${rule.id}`}
              disabled={!canDraft}
              onClick={() => openEdit(rule)}
            />
          </Tooltip>
          <Popconfirm
            title="删除该运行规则？"
            description="保存并发布后停止生效；当前已发布版本在重新发布前不变。"
            onConfirm={() => onRemove(rule.id)}
            disabled={!canDraft}
          >
            <Tooltip title="删除（停用）">
              <Button
                type="text"
                size="small"
                danger
                icon={<DeleteOutlined />}
                aria-label={`删除规则 ${rule.id}`}
                disabled={!canDraft}
              />
            </Tooltip>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <>
      <Typography.Text
        type="secondary"
        style={{ display: 'block', marginBottom: 12 }}
      >
        AI Gateway 执行运行规则；端点检测后脱敏上报。
      </Typography.Text>
      <Flex
        wrap
        gap={8}
        align="center"
        justify="space-between"
        style={{ marginBottom: 12 }}
      >
        <Space wrap size={8}>
          <Input
            allowClear
            prefix={<SearchOutlined />}
            placeholder="搜索规则名称、分类或事件"
            value={keyword}
            onChange={(event) => setKeyword(event.target.value)}
            style={{ width: 260 }}
            aria-label="搜索运行规则"
          />
          <Select
            allowClear
            showSearch
            placeholder="事件"
            value={eventFilter}
            onChange={setEventFilter}
            options={eventOptions}
            style={{ width: 180 }}
            aria-label="按事件筛选"
          />
          <Select
            allowClear
            placeholder="动作"
            value={actionFilter}
            onChange={setActionFilter}
            options={[
              { value: 'deny', label: '阻断' },
              { value: 'redact', label: '改写' },
            ]}
            style={{ width: 120 }}
            aria-label="按动作筛选"
          />
          <Typography.Text type="secondary">
            共 {rules.length} 条
          </Typography.Text>
        </Space>
        <Button
          type="primary"
          icon={<PlusOutlined />}
          disabled={!canDraft}
          onClick={openCreate}
        >
          新增运行规则
        </Button>
      </Flex>

      {rules.length === 0 ? (
        <Empty
          image={Empty.PRESENTED_IMAGE_SIMPLE}
          description={
            <Space orientation="vertical" size={4}>
              <Typography.Text strong>暂无运行规则</Typography.Text>
              <Typography.Text type="secondary">
                当前有 {builtinCount} 个内置分类、{enabledCount}{' '}
                个参与匹配。未配置规则时由 Gateway
                按发布模式执行，端点只检测并脱敏上报，不会拦截。
              </Typography.Text>
            </Space>
          }
          style={{ padding: '36px 0' }}
        >
          <Space wrap>
            <Button type="primary" disabled={!canDraft} onClick={openCreate}>
              新建运行规则
            </Button>
            <Button onClick={onOpenDetectors}>查看识别分类</Button>
          </Space>
        </Empty>
      ) : (
        <Table
          size="small"
          rowKey="id"
          columns={columns}
          dataSource={filtered}
          pagination={{ pageSize: 10, hideOnSinglePage: true }}
          scroll={{ x: 1160 }}
          locale={{
            emptyText: (
              <Empty
                image={Empty.PRESENTED_IMAGE_SIMPLE}
                description="没有匹配的运行规则"
              />
            ),
          }}
        />
      )}

      <RuleDrawer
        open={drawer.open}
        initial={drawer.initial}
        detectors={detectors}
        existing={rules}
        draftMode={draftMode}
        canDraft={canDraft}
        onClose={() => setDrawer({ open: false, initial: null })}
        onSubmit={(rule) => {
          onSave(rule);
          setDrawer({ open: false, initial: null });
        }}
      />
    </>
  );
}
