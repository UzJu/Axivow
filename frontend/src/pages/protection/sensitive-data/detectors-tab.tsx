import {
  DeleteOutlined,
  PlusOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { useIntl } from '@umijs/max';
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
  const intl = useIntl();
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
      title: intl.formatMessage(
        {
          id: 'pages.protection.sensitiveData.detectors.disableTitle',
          defaultMessage: '停用「{name}」并删除引用的运行规则？',
        },
        { name: detector.name },
      ),
      width: 520,
      okText: intl.formatMessage({
        id: 'pages.protection.sensitiveData.detectors.disableOk',
        defaultMessage: '停用并删除规则',
      }),
      okButtonProps: { danger: true },
      cancelText: intl.formatMessage({
        id: 'pages.protection.sensitiveData.cancel',
        defaultMessage: '取消',
      }),
      content: (
        <Space orientation="vertical" size={8}>
          <Typography.Text>
            {intl.formatMessage(
              {
                id: 'pages.protection.sensitiveData.detectors.disableDescription',
                defaultMessage:
                  '以下 {count} 条运行规则引用该分类。后端会拒绝引用已停用 分类的策略，因此必须同时删除这些规则：',
              },
              { count: affected.length },
            )}
          </Typography.Text>
          <Space orientation="vertical" size={2}>
            {affected.map((rule) => (
              <span key={rule.id}>
                <Tag>{rule.id}</Tag>
                {rule.event} → {ruleFieldLabel(rule)} ·{' '}
                {rule.action === 'deny'
                  ? intl.formatMessage({
                      id: 'pages.protection.sensitiveData.action.block',
                      defaultMessage: '阻断',
                    })
                  : intl.formatMessage({
                      id: 'pages.protection.sensitiveData.action.redact',
                      defaultMessage: '改写',
                    })}
              </span>
            ))}
          </Space>
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.protection.sensitiveData.detectors.disableDraftNote',
              defaultMessage:
                '删除在保存草稿后进入草稿，发布前当前已发布版本仍按原规则执行。',
            })}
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
      title: intl.formatMessage({
        id: 'pages.protection.sensitiveData.detectors.name',
        defaultMessage: '名称',
      }),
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
            {detector.description ||
              intl.formatMessage({
                id: 'pages.protection.sensitiveData.detectors.noDescription',
                defaultMessage: '未填写说明',
              })}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.sensitiveData.detectors.categoryId',
        defaultMessage: '分类 ID',
      }),
      dataIndex: 'category',
      width: 200,
      render: (category: string) => (
        <Typography.Text code>{category}</Typography.Text>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.sensitiveData.detectors.group',
        defaultMessage: '所属分组',
      }),
      key: 'group',
      width: 120,
      render: (_, detector) => groupTitleOf(detector.category),
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.sensitiveData.detectors.source',
        defaultMessage: '来源',
      }),
      dataIndex: 'builtin',
      width: 86,
      render: (builtin: boolean) => (
        <Tag color={builtin ? 'default' : 'purple'}>
          {intl.formatMessage(
            builtin
              ? {
                  id: 'pages.protection.sensitiveData.detectors.builtin',
                  defaultMessage: '内置',
                }
              : {
                  id: 'pages.protection.sensitiveData.detectors.custom',
                  defaultMessage: '自定义',
                },
          )}
        </Tag>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.sensitiveData.detectors.enabled',
        defaultMessage: '参与匹配',
      }),
      key: 'enabled',
      width: 104,
      render: (_, detector) => (
        <span onClick={(event) => event.stopPropagation()}>
          <Switch
            size="small"
            checked={detector.enabled}
            disabled={!canDraft}
            aria-label={intl.formatMessage(
              {
                id: 'pages.protection.sensitiveData.detectors.enabledAria',
                defaultMessage: '{name} 参与匹配',
              },
              { name: detector.name || detector.category },
            )}
            onChange={(checked) => requestToggle(detector, checked)}
          />
        </span>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.sensitiveData.detectors.ops',
        defaultMessage: '操作',
      }),
      key: 'ops',
      width: 120,
      render: (_, detector) => (
        <Space size={2} onClick={(event) => event.stopPropagation()}>
          <Button
            type="link"
            size="small"
            onClick={() => setDrawer({ open: true, detector })}
          >
            {intl.formatMessage({
              id: 'pages.protection.sensitiveData.detectors.detail',
              defaultMessage: '详情',
            })}
          </Button>
          {detector.builtin ? null : (
            <Popconfirm
              title={intl.formatMessage({
                id: 'pages.protection.sensitiveData.detectors.deleteTitle',
                defaultMessage: '删除该自定义分类？',
              })}
              description={intl.formatMessage({
                id: 'pages.protection.sensitiveData.detectors.deleteDescription',
                defaultMessage: '若被运行规则引用，保存策略会被拒绝。',
              })}
              onConfirm={() => requestRemove(detector)}
              disabled={!canDraft}
            >
              <Tooltip
                title={intl.formatMessage({
                  id: 'pages.protection.sensitiveData.detectors.delete',
                  defaultMessage: '删除',
                })}
              >
                <Button
                  type="text"
                  size="small"
                  danger
                  icon={<DeleteOutlined />}
                  aria-label={intl.formatMessage(
                    {
                      id: 'pages.protection.sensitiveData.detectors.deleteAria',
                      defaultMessage: '删除分类 {category}',
                    },
                    { category: detector.category },
                  )}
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
            placeholder={intl.formatMessage({
              id: 'pages.protection.sensitiveData.detectors.searchPlaceholder',
              defaultMessage: '搜索名称或分类 ID',
            })}
            value={keyword}
            onChange={(event) => setKeyword(event.target.value)}
            style={{ width: 230 }}
            aria-label={intl.formatMessage({
              id: 'pages.protection.sensitiveData.detectors.searchAria',
              defaultMessage: '搜索识别分类',
            })}
          />
          <Select
            value={source}
            onChange={setSource}
            style={{ width: 120 }}
            aria-label={intl.formatMessage({
              id: 'pages.protection.sensitiveData.detectors.sourceFilterAria',
              defaultMessage: '按来源筛选',
            })}
            options={[
              {
                value: 'all',
                label: intl.formatMessage({
                  id: 'pages.protection.sensitiveData.detectors.allSources',
                  defaultMessage: '全部来源',
                }),
              },
              {
                value: 'builtin',
                label: intl.formatMessage({
                  id: 'pages.protection.sensitiveData.detectors.builtin',
                  defaultMessage: '内置',
                }),
              },
              {
                value: 'custom',
                label: intl.formatMessage({
                  id: 'pages.protection.sensitiveData.detectors.custom',
                  defaultMessage: '自定义',
                }),
              },
            ]}
          />
          <Select
            allowClear
            placeholder={intl.formatMessage({
              id: 'pages.protection.sensitiveData.detectors.groupPlaceholder',
              defaultMessage: '分组',
            })}
            value={group}
            onChange={setGroup}
            style={{ width: 150 }}
            aria-label={intl.formatMessage({
              id: 'pages.protection.sensitiveData.detectors.groupFilterAria',
              defaultMessage: '按分组筛选',
            })}
            options={CATEGORY_GROUPS.map((item) => ({
              value: item.key,
              label: item.title,
            }))}
          />
          <Select
            value={state}
            onChange={setState}
            style={{ width: 130 }}
            aria-label={intl.formatMessage({
              id: 'pages.protection.sensitiveData.detectors.stateFilterAria',
              defaultMessage: '按状态筛选',
            })}
            options={[
              {
                value: 'all',
                label: intl.formatMessage({
                  id: 'pages.protection.sensitiveData.detectors.allStates',
                  defaultMessage: '全部状态',
                }),
              },
              {
                value: 'enabled',
                label: intl.formatMessage({
                  id: 'pages.protection.sensitiveData.detectors.enabled',
                  defaultMessage: '参与匹配',
                }),
              },
              {
                value: 'disabled',
                label: intl.formatMessage({
                  id: 'pages.protection.sensitiveData.detectors.disabled',
                  defaultMessage: '已停用',
                }),
              },
            ]}
          />
          <Typography.Text type="secondary">
            {intl.formatMessage(
              {
                id: 'pages.protection.sensitiveData.detectors.summary',
                defaultMessage: '共 {total} 个 · 参与匹配 {enabled}',
              },
              { total: detectors.length, enabled: enabledCount },
            )}
          </Typography.Text>
        </Space>
        <Button
          type="primary"
          icon={<PlusOutlined />}
          disabled={!canDraft}
          onClick={() => setDrawer({ open: true, detector: null })}
        >
          {intl.formatMessage({
            id: 'pages.protection.sensitiveData.detectors.create',
            defaultMessage: '新增自定义分类',
          })}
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
              description={intl.formatMessage({
                id: 'pages.protection.sensitiveData.detectors.noMatch',
                defaultMessage: '没有匹配的识别分类',
              })}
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
