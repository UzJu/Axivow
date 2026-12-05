import {
  DeleteOutlined,
  PlusOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import {
  App,
  Button,
  Empty,
  Input,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useMemo, useState } from 'react';
import type {
  SensitiveDetector,
  SensitiveRule,
} from '@/services/axivow/sensitive-protection';
import {
  CATEGORY_GROUPS,
  groupKeyOf,
  groupTitleOf,
  ruleFieldLabel,
} from './catalog';
import DetectorDrawer from './detector-drawer';

type Props = {
  detectors: SensitiveDetector[];
  rules: SensitiveRule[];
  canDraft: boolean;
  onSaveDetector: (detector: SensitiveDetector) => void;
  onToggleDetector: (category: string, enabled: boolean) => void;
  onRemoveDetector: (category: string) => void;
  onRemoveRules: (ids: string[]) => void;
};

type SourceFilter = 'all' | 'builtin' | 'custom';
type StateFilter = 'all' | 'enabled' | 'disabled';

/**
 * 识别分类页签：紧凑表格 + 详情抽屉。停用被运行规则引用的分类前，先展示
 * 受影响规则与实际后果（保存会被后端拒绝，需同时删除规则）。
 */
export default function DetectorsTab({
  detectors,
  rules,
  canDraft,
  onSaveDetector,
  onToggleDetector,
  onRemoveDetector,
  onRemoveRules,
}: Props) {
  const { modal } = App.useApp();
  const [keyword, setKeyword] = useState('');
  const [source, setSource] = useState<SourceFilter>('all');
  const [group, setGroup] = useState<string | undefined>();
  const [state, setState] = useState<StateFilter>('all');
  const [drawer, setDrawer] = useState<{
    open: boolean;
    detector: SensitiveDetector | null;
  }>({ open: false, detector: null });

  const referencingRules = (category: string) =>
    rules.filter((rule) => rule.detector === category);

  const confirmDisable = (
    detector: SensitiveDetector,
    affected: SensitiveRule[],
    after: () => void,
  ) => {
    modal.confirm({
      title: `停用「${detector.name}」并删除引用的运行规则？`,
      width: 520,
      okText: '停用并删除规则',
      okButtonProps: { danger: true },
      cancelText: '取消',
      content: (
        <Space orientation="vertical" size={8}>
          <Typography.Text>
            以下 {affected.length} 条运行规则引用该分类。后端会拒绝引用已停用
            分类的策略，因此必须同时删除这些规则：
          </Typography.Text>
          <Space orientation="vertical" size={2}>
            {affected.map((rule) => (
              <span key={rule.id}>
                <Tag>{rule.id}</Tag>
                {rule.event} → {ruleFieldLabel(rule)} ·{' '}
                {rule.action === 'deny' ? '阻断' : '改写'}
              </span>
            ))}
          </Space>
          <Typography.Text type="secondary">
            删除在保存草稿后进入草稿，发布前当前已发布版本仍按原规则执行。
          </Typography.Text>
        </Space>
      ),
      onOk: after,
    });
  };

  const requestToggle = (detector: SensitiveDetector, enabled: boolean) => {
    if (enabled) {
      onToggleDetector(detector.category, true);
      return;
    }
    const affected = referencingRules(detector.category);
    if (affected.length === 0) {
      onToggleDetector(detector.category, false);
      return;
    }
    confirmDisable(detector, affected, () => {
      onToggleDetector(detector.category, false);
      onRemoveRules(affected.map((rule) => rule.id));
    });
  };

  const requestRemove = (detector: SensitiveDetector) => {
    const affected = referencingRules(detector.category);
    if (affected.length === 0) {
      onRemoveDetector(detector.category);
      return;
    }
    confirmDisable(detector, affected, () => {
      onRemoveDetector(detector.category);
      onRemoveRules(affected.map((rule) => rule.id));
    });
  };

  const saveDetector = (next: SensitiveDetector) => {
    const previous = drawer.detector;
    const affected = referencingRules(next.category);
    if (previous?.enabled && !next.enabled && affected.length > 0) {
      confirmDisable(next, affected, () => {
        onSaveDetector(next);
        onRemoveRules(affected.map((rule) => rule.id));
        setDrawer({ open: false, detector: null });
      });
      return;
    }
    onSaveDetector(next);
    setDrawer({ open: false, detector: null });
  };

  const filtered = useMemo(() => {
    const query = keyword.trim().toLowerCase();
    return detectors.filter((detector) => {
      if (source === 'builtin' && !detector.builtin) return false;
      if (source === 'custom' && detector.builtin) return false;
      if (group && groupKeyOf(detector.category) !== group) return false;
      if (state === 'enabled' && !detector.enabled) return false;
      if (state === 'disabled' && detector.enabled) return false;
      if (!query) return true;
      return [detector.category, detector.name, detector.description]
        .filter(Boolean)
        .some((value) => value?.toLowerCase().includes(query));
    });
  }, [detectors, keyword, source, group, state]);

  const enabledCount = detectors.filter((detector) => detector.enabled).length;

  const columns: ColumnsType<SensitiveDetector> = [
    {
      title: '名称',
      key: 'name',
      width: 220,
      render: (_, detector) => (
        <Space orientation="vertical" size={2}>
          <Typography.Text strong>
            {detector.name || detector.category}
          </Typography.Text>
          <Typography.Text
            type="secondary"
            ellipsis={{ tooltip: detector.description }}
            style={{ fontSize: 12, maxWidth: 200 }}
          >
            {detector.description || '未填写说明'}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: '分类 ID',
      dataIndex: 'category',
      width: 200,
      render: (category: string) => (
        <Typography.Text code>{category}</Typography.Text>
      ),
    },
    {
      title: '所属分组',
      key: 'group',
      width: 120,
      render: (_, detector) => groupTitleOf(detector.category),
    },
    {
      title: '来源',
      dataIndex: 'builtin',
      width: 86,
      render: (builtin: boolean) => (
        <Tag color={builtin ? 'default' : 'purple'}>
          {builtin ? '内置' : '自定义'}
        </Tag>
      ),
    },
    {
      title: '参与匹配',
      key: 'enabled',
      width: 104,
      render: (_, detector) => (
        <span onClick={(event) => event.stopPropagation()}>
          <Switch
            size="small"
            checked={detector.enabled}
            disabled={!canDraft}
            aria-label={`${detector.name || detector.category} 参与匹配`}
            onChange={(checked) => requestToggle(detector, checked)}
          />
        </span>
      ),
    },
    {
      title: '操作',
      key: 'ops',
      width: 120,
      render: (_, detector) => (
        <Space size={2} onClick={(event) => event.stopPropagation()}>
          <Button
            type="link"
            size="small"
            onClick={() => setDrawer({ open: true, detector })}
          >
            详情
          </Button>
          {detector.builtin ? null : (
            <Popconfirm
              title="删除该自定义分类？"
              description="若被运行规则引用，保存策略会被拒绝。"
              onConfirm={() => requestRemove(detector)}
              disabled={!canDraft}
            >
              <Tooltip title="删除">
                <Button
                  type="text"
                  size="small"
                  danger
                  icon={<DeleteOutlined />}
                  aria-label={`删除分类 ${detector.category}`}
                  disabled={!canDraft}
                />
              </Tooltip>
            </Popconfirm>
          )}
        </Space>
      ),
    },
  ];

  return (
    <>
      <div
        style={{
          display: 'flex',
          flexWrap: 'wrap',
          gap: 8,
          alignItems: 'center',
          justifyContent: 'space-between',
          marginBottom: 12,
        }}
      >
        <Space wrap size={8}>
          <Input
            allowClear
            prefix={<SearchOutlined />}
            placeholder="搜索名称或分类 ID"
            value={keyword}
            onChange={(event) => setKeyword(event.target.value)}
            style={{ width: 230 }}
            aria-label="搜索识别分类"
          />
          <Select
            value={source}
            onChange={setSource}
            style={{ width: 120 }}
            aria-label="按来源筛选"
            options={[
              { value: 'all', label: '全部来源' },
              { value: 'builtin', label: '内置' },
              { value: 'custom', label: '自定义' },
            ]}
          />
          <Select
            allowClear
            placeholder="分组"
            value={group}
            onChange={setGroup}
            style={{ width: 150 }}
            aria-label="按分组筛选"
            options={CATEGORY_GROUPS.map((item) => ({
              value: item.key,
              label: item.title,
            }))}
          />
          <Select
            value={state}
            onChange={setState}
            style={{ width: 130 }}
            aria-label="按状态筛选"
            options={[
              { value: 'all', label: '全部状态' },
              { value: 'enabled', label: '参与匹配' },
              { value: 'disabled', label: '已停用' },
            ]}
          />
          <Typography.Text type="secondary">
            共 {detectors.length} 个 · 参与匹配 {enabledCount}
          </Typography.Text>
        </Space>
        <Button
          type="primary"
          icon={<PlusOutlined />}
          disabled={!canDraft}
          onClick={() => setDrawer({ open: true, detector: null })}
        >
          新增自定义分类
        </Button>
      </div>

      <Table
        size="small"
        rowKey="category"
        columns={columns}
        dataSource={filtered}
        pagination={{ pageSize: 10, hideOnSinglePage: true }}
        scroll={{ x: 940 }}
        onRow={(detector) => ({
          onClick: () => setDrawer({ open: true, detector }),
          style: { cursor: 'pointer' },
        })}
        locale={{
          emptyText: (
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description="没有匹配的识别分类"
            />
          ),
        }}
      />

      <DetectorDrawer
        open={drawer.open}
        initial={drawer.detector}
        referencingRules={
          drawer.detector ? referencingRules(drawer.detector.category) : []
        }
        canDraft={canDraft}
        onClose={() => setDrawer({ open: false, detector: null })}
        onSave={saveDetector}
      />
    </>
  );
}
