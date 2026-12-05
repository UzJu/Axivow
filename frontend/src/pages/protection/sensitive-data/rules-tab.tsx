import {
  DeleteOutlined,
  EditOutlined,
  PlusOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { getIntl, useIntl } from '@umijs/max';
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
import HelpTip from '@/components/HelpTip';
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
  const intl = getIntl();
  if (!published) {
    return {
      label: intl.formatMessage({
        id: 'pages.protection.sensitiveData.behavior.unpublished',
        defaultMessage: '未发布',
      }),
      color: 'default',
      note: intl.formatMessage({
        id: 'pages.protection.sensitiveData.behavior.unpublishedNote',
        defaultMessage: '策略尚未发布，规则不会生效。',
      }),
    };
  }
  const active = published.rules.find((candidate) => candidate.id === rule.id);
  const draftOnly = !active;
  const issue = blockIssueOf(rule, published.mode);
  if (issue) {
    return {
      label: intl.formatMessage({
        id: 'pages.protection.sensitiveData.behavior.blockNotExecutable',
        defaultMessage: '拦截模式下不可执行',
      }),
      color: 'warning',
      note: draftOnly
        ? intl.formatMessage(
            {
              id: 'pages.protection.sensitiveData.behavior.issueWithDraft',
              defaultMessage: '{issue}；发布前需修改。',
            },
            { issue },
          )
        : intl.formatMessage(
            {
              id: 'pages.protection.sensitiveData.behavior.issueSuffix',
              defaultMessage: '{issue}；',
            },
            { issue },
          ),
    };
  }
  const changed = active ? diffRules([active], [rule]).length > 0 : false;
  const suffix = changed
    ? intl.formatMessage({
        id: 'pages.protection.sensitiveData.behavior.publishedSuffix',
        defaultMessage: '（按已发布版本）',
      })
    : '';
  const effectiveMode =
    published.mode === 'observe'
      ? 'observe'
      : active?.mode || rule.mode || 'block';
  if (effectiveMode === 'observe') {
    return {
      label: intl.formatMessage({
        id: 'pages.protection.sensitiveData.behavior.recordOnly',
        defaultMessage: '仅记录',
      }),
      color: 'blue',
      note: draftOnly
        ? intl.formatMessage({
            id: 'pages.protection.sensitiveData.behavior.draftRecordOnly',
            defaultMessage: '草稿规则，发布后只记录。',
          })
        : intl.formatMessage(
            {
              id: 'pages.protection.sensitiveData.behavior.recordOnlyNote',
              defaultMessage: '仅记录，不拦截{suffix}。',
            },
            { suffix },
          ),
    };
  }
  const action = active?.action ?? rule.action;
  if (action === 'deny') {
    return {
      label: intl.formatMessage({
        id: 'pages.protection.sensitiveData.behavior.gatewayBlock',
        defaultMessage: 'Gateway 拦截',
      }),
      color: 'red',
      note: draftOnly
        ? intl.formatMessage({
            id: 'pages.protection.sensitiveData.behavior.draftBlock',
            defaultMessage: '草稿规则，发布后拦截。',
          })
        : intl.formatMessage(
            {
              id: 'pages.protection.sensitiveData.behavior.blockNote',
              defaultMessage: '命中即拒绝{suffix}。',
            },
            { suffix },
          ),
    };
  }
  return {
    label: intl.formatMessage({
      id: 'pages.protection.sensitiveData.behavior.gatewayRedact',
      defaultMessage: 'Gateway 脱敏',
    }),
    color: 'orange',
    note: draftOnly
      ? intl.formatMessage({
          id: 'pages.protection.sensitiveData.behavior.draftRedact',
          defaultMessage: '草稿规则，发布后脱敏。',
        })
      : intl.formatMessage(
          {
            id: 'pages.protection.sensitiveData.behavior.redactNote',
            defaultMessage: '命中后替换转发{suffix}。',
          },
          { suffix },
        ),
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
  const intl = useIntl();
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
      title: intl.formatMessage({
        id: 'pages.protection.sensitiveData.rules.priority',
        defaultMessage: '优先级',
      }),
      dataIndex: 'priority',
      width: 78,
      render: (priority: number) => (
        <Tooltip
          title={intl.formatMessage({
            id: 'pages.protection.sensitiveData.rules.priorityHint',
            defaultMessage:
              '用于列表排序与治理；Gateway 对同一字段按动作强度（阻断 > 改写 > 记录）执行。',
          })}
        >
          <Tag style={{ fontVariantNumeric: 'tabular-nums' }}>P{priority}</Tag>
        </Tooltip>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.sensitiveData.rules.name',
        defaultMessage: '规则名称',
      }),
      dataIndex: 'id',
      width: 180,
      render: (id: string) => <Typography.Text strong>{id}</Typography.Text>,
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.sensitiveData.rules.eventAndField',
        defaultMessage: '事件与字段',
      }),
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
            {intl.formatMessage(
              isSyncEvent(rule.event)
                ? {
                    id: 'pages.protection.sensitiveData.rules.syncPoint',
                    defaultMessage: '同步控制点',
                  }
                : {
                    id: 'pages.protection.sensitiveData.rules.observeOnly',
                    defaultMessage: '仅观察',
                  },
            )}
          </Tag>
        </Space>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.sensitiveData.rules.detector',
        defaultMessage: '识别分类',
      }),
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
      title: intl.formatMessage({
        id: 'pages.protection.sensitiveData.rules.action',
        defaultMessage: '配置动作',
      }),
      dataIndex: 'action',
      width: 116,
      render: (action: SensitiveRule['action'], rule) => (
        <Space orientation="vertical" size={2}>
          <Tag color={ruleActionTone(action)}>{ruleActionLabel(action)}</Tag>
          {rule.mode ? (
            <Tag color={rule.mode === 'block' ? 'red' : 'blue'}>
              {intl.formatMessage(
                rule.mode === 'block'
                  ? {
                      id: 'pages.protection.sensitiveData.rules.ruleLevelBlock',
                      defaultMessage: '规则级拦截',
                    }
                  : {
                      id: 'pages.protection.sensitiveData.rules.ruleLevelObserve',
                      defaultMessage: '规则级观察',
                    },
              )}
            </Tag>
          ) : null}
        </Space>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.sensitiveData.rules.currentBehavior',
        defaultMessage: '当前行为',
      }),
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
      title: intl.formatMessage({
        id: 'pages.protection.sensitiveData.rules.enabled',
        defaultMessage: '启用状态',
      }),
      key: 'enabled',
      width: 96,
      render: () => (
        <Tooltip
          title={intl.formatMessage({
            id: 'pages.protection.sensitiveData.rules.enabledHint',
            defaultMessage:
              '运行规则没有独立启停字段；删除规则即停止在后续发布中生效。',
          })}
        >
          <Tag color="green">
            {intl.formatMessage({
              id: 'pages.protection.sensitiveData.rules.enabledTag',
              defaultMessage: '启用',
            })}
          </Tag>
        </Tooltip>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.sensitiveData.rules.ops',
        defaultMessage: '操作',
      }),
      key: 'ops',
      width: 96,
      render: (_, rule) => (
        <Space size={2}>
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.protection.sensitiveData.rules.edit',
              defaultMessage: '编辑',
            })}
          >
            <Button
              type="text"
              size="small"
              icon={<EditOutlined />}
              aria-label={intl.formatMessage(
                {
                  id: 'pages.protection.sensitiveData.rules.editAria',
                  defaultMessage: '编辑规则 {id}',
                },
                { id: rule.id },
              )}
              disabled={!canDraft}
              onClick={() => openEdit(rule)}
            />
          </Tooltip>
          <Popconfirm
            title={intl.formatMessage({
              id: 'pages.protection.sensitiveData.rules.deleteTitle',
              defaultMessage: '删除该运行规则？',
            })}
            description={intl.formatMessage({
              id: 'pages.protection.sensitiveData.rules.deleteDescription',
              defaultMessage:
                '保存并发布后停止生效；当前已发布版本在重新发布前不变。',
            })}
            onConfirm={() => onRemove(rule.id)}
            disabled={!canDraft}
          >
            <Tooltip
              title={intl.formatMessage({
                id: 'pages.protection.sensitiveData.rules.deleteTooltip',
                defaultMessage: '删除（停用）',
              })}
            >
              <Button
                type="text"
                size="small"
                danger
                icon={<DeleteOutlined />}
                aria-label={intl.formatMessage(
                  {
                    id: 'pages.protection.sensitiveData.rules.deleteAria',
                    defaultMessage: '删除规则 {id}',
                  },
                  { id: rule.id },
                )}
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
      <Space size={4} align="center" style={{ marginBottom: 12 }}>
        <Typography.Text strong>
          {intl.formatMessage({
            id: 'pages.protection.sensitiveData.tab.rulesTitle',
            defaultMessage: '运行规则',
          })}
        </Typography.Text>
        <HelpTip
          title={intl.formatMessage({
            id: 'pages.protection.sensitiveData.boundary',
            defaultMessage: 'AI Gateway 执行运行规则；端点检测后脱敏上报。',
          })}
          label={intl.formatMessage({
            id: 'pages.protection.sensitiveData.preview.rulesHelpLabel',
            defaultMessage: '运行规则执行方式',
          })}
        />
      </Space>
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
            placeholder={intl.formatMessage({
              id: 'pages.protection.sensitiveData.rules.searchPlaceholder',
              defaultMessage: '搜索规则名称、分类或事件',
            })}
            value={keyword}
            onChange={(event) => setKeyword(event.target.value)}
            style={{ width: 260 }}
            aria-label={intl.formatMessage({
              id: 'pages.protection.sensitiveData.rules.searchAria',
              defaultMessage: '搜索运行规则',
            })}
          />
          <Select
            allowClear
            showSearch
            placeholder={intl.formatMessage({
              id: 'pages.protection.sensitiveData.rules.eventPlaceholder',
              defaultMessage: '事件',
            })}
            value={eventFilter}
            onChange={setEventFilter}
            options={eventOptions}
            style={{ width: 180 }}
            aria-label={intl.formatMessage({
              id: 'pages.protection.sensitiveData.rules.eventFilterAria',
              defaultMessage: '按事件筛选',
            })}
          />
          <Select
            allowClear
            placeholder={intl.formatMessage({
              id: 'pages.protection.sensitiveData.rules.actionPlaceholder',
              defaultMessage: '动作',
            })}
            value={actionFilter}
            onChange={setActionFilter}
            options={[
              {
                value: 'deny',
                label: intl.formatMessage({
                  id: 'pages.protection.sensitiveData.action.block',
                  defaultMessage: '阻断',
                }),
              },
              {
                value: 'redact',
                label: intl.formatMessage({
                  id: 'pages.protection.sensitiveData.action.redact',
                  defaultMessage: '改写',
                }),
              },
            ]}
            style={{ width: 120 }}
            aria-label={intl.formatMessage({
              id: 'pages.protection.sensitiveData.rules.actionFilterAria',
              defaultMessage: '按动作筛选',
            })}
          />
          <Typography.Text type="secondary">
            {intl.formatMessage(
              {
                id: 'pages.protection.sensitiveData.rules.total',
                defaultMessage: '共 {count} 条',
              },
              { count: rules.length },
            )}
          </Typography.Text>
        </Space>
        <Button
          type="primary"
          icon={<PlusOutlined />}
          disabled={!canDraft}
          onClick={openCreate}
        >
          {intl.formatMessage({
            id: 'pages.protection.sensitiveData.rules.create',
            defaultMessage: '新增运行规则',
          })}
        </Button>
      </Flex>

      {rules.length === 0 ? (
        <Empty
          image={Empty.PRESENTED_IMAGE_SIMPLE}
          description={
            <Space orientation="vertical" size={4}>
              <Space size={4} align="center">
                <Typography.Text strong>
                  {intl.formatMessage({
                    id: 'pages.protection.sensitiveData.rules.emptyTitle',
                    defaultMessage: '暂无运行规则',
                  })}
                </Typography.Text>
                <HelpTip
                  title={intl.formatMessage({
                    id: 'pages.protection.sensitiveData.rules.emptyHelp',
                    defaultMessage:
                      '未配置规则时由 Gateway 按发布模式执行，端点只检测并脱敏上报，不会拦截。',
                  })}
                  label={intl.formatMessage({
                    id: 'pages.protection.sensitiveData.rules.emptyHelpLabel',
                    defaultMessage: '空规则说明',
                  })}
                />
              </Space>
              <Typography.Text type="secondary">
                {intl.formatMessage(
                  {
                    id: 'pages.protection.sensitiveData.rules.emptyDescription',
                    defaultMessage:
                      '当前有 {builtin} 个内置分类、{enabled} 个参与匹配。',
                  },
                  { builtin: builtinCount, enabled: enabledCount },
                )}
              </Typography.Text>
            </Space>
          }
          style={{ padding: '36px 0' }}
        >
          <Space wrap>
            <Button type="primary" disabled={!canDraft} onClick={openCreate}>
              {intl.formatMessage({
                id: 'pages.protection.sensitiveData.rules.createEmpty',
                defaultMessage: '新建运行规则',
              })}
            </Button>
            <Button onClick={onOpenDetectors}>
              {intl.formatMessage({
                id: 'pages.protection.sensitiveData.rules.viewDetectors',
                defaultMessage: '查看识别分类',
              })}
            </Button>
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
                description={intl.formatMessage({
                  id: 'pages.protection.sensitiveData.rules.noMatch',
                  defaultMessage: '没有匹配的运行规则',
                })}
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
