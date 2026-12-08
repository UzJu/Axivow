import { getIntl, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Flex,
  Modal,
  Space,
  Tag,
  Typography,
} from 'antd';
import { useMemo } from 'react';
import HelpTip from '@/components/HelpTip';
import type {
  SensitiveDetector,
  SensitiveProtectionSnapshot,
  SensitiveRule,
} from '@/services/axivow/sensitive-protection';
import {
  blockIssueOf,
  groupTitleOf,
  isRedactableEvent,
  isSyncEvent,
  ruleActionLabel,
  ruleActionTone,
  ruleFieldLabel,
} from './catalog';
import {
  type ChangeKind,
  changeKindLabel,
  type DetectorChange,
  diffDetectors,
  diffRules,
  type RuleChange,
} from './diff';
import type { SyncSummary } from './sync';
import SyncStatus from './sync-status';

type Props = {
  open: boolean;
  draftMode: 'observe' | 'block';
  draftDetectors: SensitiveDetector[];
  draftRules: SensitiveRule[];
  draftCapture: boolean;
  published: SensitiveProtectionSnapshot | null;
  currentRevision: number;
  canPublish: boolean;
  permissionHint: string;
  publishing: boolean;
  publishError: string | null;
  syncSummary: SyncSummary;
  syncLoading: boolean;
  onRefreshSync: () => void;
  onClose: () => void;
  onPublish: () => void;
};

function modeLabel(mode: 'observe' | 'block'): string {
  return getIntl().formatMessage(
    mode === 'block'
      ? {
          id: 'pages.protection.sensitiveData.mode.blockAction',
          defaultMessage: '拦截 · 执行动作',
        }
      : {
          id: 'pages.protection.sensitiveData.mode.observeOnly',
          defaultMessage: '观察 · 仅记录',
        },
  );
}

function changeColor(kind: ChangeKind): string {
  if (kind === 'added') return 'green';
  if (kind === 'modified') return 'blue';
  return 'red';
}

function counts(changes: { kind: ChangeKind }[]) {
  return {
    added: changes.filter((change) => change.kind === 'added').length,
    modified: changes.filter((change) => change.kind === 'modified').length,
    stopped: changes.filter(
      (change) => change.kind === 'removed' || change.kind === 'disabled',
    ).length,
  };
}

function ChangeTags({ changes }: { changes: { kind: ChangeKind }[] }) {
  const intl = useIntl();
  const stats = counts(changes);
  if (!changes.length) {
    return (
      <Tag>
        {intl.formatMessage({
          id: 'pages.protection.sensitiveData.change.none',
          defaultMessage: '无变化',
        })}
      </Tag>
    );
  }
  return (
    <Space size={4} wrap>
      {stats.added ? (
        <Tag color="green">
          {intl.formatMessage(
            {
              id: 'pages.protection.sensitiveData.change.addedCount',
              defaultMessage: '新增 {count}',
            },
            { count: stats.added },
          )}
        </Tag>
      ) : null}
      {stats.modified ? (
        <Tag color="blue">
          {intl.formatMessage(
            {
              id: 'pages.protection.sensitiveData.change.modifiedCount',
              defaultMessage: '修改 {count}',
            },
            { count: stats.modified },
          )}
        </Tag>
      ) : null}
      {stats.stopped ? (
        <Tag color="red">
          {intl.formatMessage(
            {
              id: 'pages.protection.sensitiveData.change.stoppedCount',
              defaultMessage: '停用 {count}',
            },
            { count: stats.stopped },
          )}
        </Tag>
      ) : null}
    </Space>
  );
}

type ChangeGroup<T> = { key: string; label: string; items: T[] };

function groupChanges<T extends { kind: ChangeKind }>(
  changes: T[],
): ChangeGroup<T>[] {
  const intl = getIntl();
  const groups: ChangeGroup<T>[] = [
    {
      key: 'added',
      label: intl.formatMessage({
        id: 'pages.protection.sensitiveData.change.added',
        defaultMessage: '新增',
      }),
      items: changes.filter((change) => change.kind === 'added'),
    },
    {
      key: 'modified',
      label: intl.formatMessage({
        id: 'pages.protection.sensitiveData.change.modified',
        defaultMessage: '修改',
      }),
      items: changes.filter((change) => change.kind === 'modified'),
    },
    {
      key: 'stopped',
      label: intl.formatMessage({
        id: 'pages.protection.sensitiveData.change.disabled',
        defaultMessage: '停用',
      }),
      items: changes.filter(
        (change) => change.kind === 'removed' || change.kind === 'disabled',
      ),
    },
  ];
  return groups.filter((group) => group.items.length > 0);
}

type FieldDiff = { label: string; before: string; after: string };

const RULE_FIELD_LABELS: Record<
  string,
  { id: string; defaultMessage: string }
> = {
  priority: {
    id: 'pages.protection.sensitiveData.rules.priority',
    defaultMessage: '优先级',
  },
  event: {
    id: 'pages.protection.sensitiveData.rule.event',
    defaultMessage: '事件',
  },
  field: {
    id: 'pages.protection.sensitiveData.rule.field',
    defaultMessage: '字段',
  },
  detector: {
    id: 'pages.protection.sensitiveData.rules.detector',
    defaultMessage: '识别分类',
  },
  action: {
    id: 'pages.protection.sensitiveData.rules.action',
    defaultMessage: '配置动作',
  },
  replacement: {
    id: 'pages.protection.sensitiveData.rule.replacement',
    defaultMessage: '替换占位符',
  },
  mode: {
    id: 'pages.protection.sensitiveData.preview.ruleMode',
    defaultMessage: '规则级模式',
  },
};

function ruleFieldValues(rule: SensitiveRule): Record<string, string> {
  const intl = getIntl();
  return {
    priority: `P${rule.priority}`,
    event: rule.event,
    field: ruleFieldLabel(rule),
    detector: rule.detector,
    action: ruleActionLabel(rule.action),
    replacement: rule.replacement?.trim()
      ? rule.replacement
      : intl.formatMessage({
          id: 'pages.protection.sensitiveData.preview.notSet',
          defaultMessage: '未设置',
        }),
    mode: rule.mode
      ? rule.mode === 'block'
        ? intl.formatMessage({
            id: 'pages.protection.sensitiveData.rules.ruleLevelBlock',
            defaultMessage: '规则级拦截',
          })
        : intl.formatMessage({
            id: 'pages.protection.sensitiveData.rules.ruleLevelObserve',
            defaultMessage: '规则级观察',
          })
      : intl.formatMessage({
          id: 'pages.protection.sensitiveData.rule.inheritModeShort',
          defaultMessage: '继承发布模式',
        }),
  };
}

function diffRuleFields(
  before: SensitiveRule,
  after: SensitiveRule,
): FieldDiff[] {
  const intl = getIntl();
  const oldValues = ruleFieldValues(before);
  const newValues = ruleFieldValues(after);
  return Object.keys(RULE_FIELD_LABELS)
    .filter((key) => oldValues[key] !== newValues[key])
    .map((key) => ({
      label: intl.formatMessage(RULE_FIELD_LABELS[key]),
      before: oldValues[key],
      after: newValues[key],
    }));
}

const DETECTOR_FIELD_LABELS: Record<
  string,
  { id: string; defaultMessage: string }
> = {
  name: {
    id: 'pages.protection.sensitiveData.detectors.name',
    defaultMessage: '名称',
  },
  description: {
    id: 'pages.protection.sensitiveData.preview.description',
    defaultMessage: '说明',
  },
  pattern: {
    id: 'pages.protection.sensitiveData.preview.pattern',
    defaultMessage: '匹配模式',
  },
  validator: {
    id: 'pages.protection.sensitiveData.preview.validator',
    defaultMessage: '校验器',
  },
  enabled: {
    id: 'pages.protection.sensitiveData.preview.enabledState',
    defaultMessage: '启用状态',
  },
  sample: {
    id: 'pages.protection.sensitiveData.preview.sample',
    defaultMessage: '正例',
  },
  counter_example: {
    id: 'pages.protection.sensitiveData.preview.counterExample',
    defaultMessage: '反例',
  },
};

function detectorFieldValues(
  detector: SensitiveDetector,
): Record<string, string> {
  const intl = getIntl();
  const notSet = intl.formatMessage({
    id: 'pages.protection.sensitiveData.preview.notSet',
    defaultMessage: '未设置',
  });
  return {
    name:
      detector.name?.trim() ||
      intl.formatMessage({
        id: 'pages.protection.sensitiveData.preview.unnamed',
        defaultMessage: '未命名',
      }),
    description:
      detector.description?.trim() ||
      intl.formatMessage({
        id: 'pages.protection.sensitiveData.preview.noDescription',
        defaultMessage: '未填写',
      }),
    pattern: detector.pattern || notSet,
    validator: detector.validator || 'none',
    enabled: intl.formatMessage(
      detector.enabled
        ? {
            id: 'pages.protection.sensitiveData.preview.enabled',
            defaultMessage: '启用',
          }
        : {
            id: 'pages.protection.sensitiveData.change.disabled',
            defaultMessage: '停用',
          },
    ),
    sample: detector.sample?.trim() || notSet,
    counter_example: detector.counter_example?.trim() || notSet,
  };
}

function diffDetectorFields(
  before: SensitiveDetector,
  after: SensitiveDetector,
): FieldDiff[] {
  const intl = getIntl();
  const oldValues = detectorFieldValues(before);
  const newValues = detectorFieldValues(after);
  return Object.keys(DETECTOR_FIELD_LABELS)
    .filter((key) => oldValues[key] !== newValues[key])
    .map((key) => ({
      label: intl.formatMessage(DETECTOR_FIELD_LABELS[key]),
      before: oldValues[key],
      after: newValues[key],
    }));
}

function FieldDiffs({ diffs }: { diffs: FieldDiff[] }) {
  if (!diffs.length) return null;
  return (
    <Descriptions
      size="small"
      bordered
      column={3}
      items={diffs.map((diff) => ({
        key: diff.label,
        label: diff.label,
        children: (
          <Space size={6} wrap>
            <Typography.Text type="secondary" delete>
              {diff.before}
            </Typography.Text>
            <Typography.Text type="secondary">→</Typography.Text>
            <Typography.Text>{diff.after}</Typography.Text>
          </Space>
        ),
      }))}
    />
  );
}

function ruleExecution(rule: SensitiveRule, draftMode: 'observe' | 'block') {
  const intl = getIntl();
  const recordOnly = intl.formatMessage({
    id: 'pages.protection.sensitiveData.preview.recordOnly',
    defaultMessage: '仅记录（would_*）',
  });
  // Gateway 的实际语义：发布模式观察时一律只告警；规则级观察
  // 在拦截策略下也只告警。规则级拦截不会提升观察策略的执行强度。
  if (draftMode === 'observe') {
    return {
      label: recordOnly,
      color: 'blue',
      note: intl.formatMessage({
        id: 'pages.protection.sensitiveData.preview.policyObserve',
        defaultMessage: '发布模式观察',
      }),
    };
  }
  if (rule.mode === 'observe') {
    return {
      label: recordOnly,
      color: 'blue',
      note: intl.formatMessage({
        id: 'pages.protection.sensitiveData.preview.ruleLevelObserve',
        defaultMessage: '规则级观察',
      }),
    };
  }
  const note = intl.formatMessage(
    rule.mode === 'block'
      ? {
          id: 'pages.protection.sensitiveData.preview.ruleLevelBlock',
          defaultMessage: '规则级拦截',
        }
      : {
          id: 'pages.protection.sensitiveData.rule.inheritModeShort',
          defaultMessage: '继承发布模式',
        },
  );
  if (rule.action === 'deny') {
    return {
      label: intl.formatMessage({
        id: 'pages.protection.sensitiveData.preview.gatewayBlock',
        defaultMessage: 'AI Gateway 拦截',
      }),
      color: 'red',
      note,
    };
  }
  return {
    label: intl.formatMessage({
      id: 'pages.protection.sensitiveData.preview.gatewayRedact',
      defaultMessage: 'AI Gateway 脱敏',
    }),
    color: 'orange',
    note,
  };
}

function RuleListItem({
  change,
  draftMode,
}: {
  change: RuleChange;
  draftMode: 'observe' | 'block';
}) {
  const intl = useIntl();
  const rule = change.draft ?? change.published;
  if (!rule) return null;
  const issue =
    change.kind === 'removed' ? null : blockIssueOf(rule, draftMode);
  const execution =
    change.kind === 'removed' || issue ? null : ruleExecution(rule, draftMode);
  const fieldDiffs =
    change.kind === 'modified' && change.draft && change.published
      ? diffRuleFields(change.published, change.draft)
      : [];

  return (
    <Card type="inner" size="small">
      <Flex vertical gap={6}>
        <Space size={4} wrap>
          <Tag color={changeColor(change.kind)}>
            {changeKindLabel(change.kind)}
          </Tag>
          <Typography.Text strong>{rule.id}</Typography.Text>
          <Tag color={ruleActionTone(rule.action)}>
            {ruleActionLabel(rule.action)}
          </Tag>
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
          {rule.action === 'redact' ? (
            <Tag color={isRedactableEvent(rule.event) ? 'orange' : 'default'}>
              {intl.formatMessage(
                isRedactableEvent(rule.event)
                  ? {
                      id: 'pages.protection.sensitiveData.preview.redactable',
                      defaultMessage: '可改写',
                    }
                  : {
                      id: 'pages.protection.sensitiveData.preview.notRedactable',
                      defaultMessage: '不可改写',
                    },
              )}
            </Tag>
          ) : null}
        </Space>
        <Typography.Text type="secondary">
          P{rule.priority} · {rule.event} → {ruleFieldLabel(rule)} ·{' '}
          {rule.detector}
        </Typography.Text>
        <FieldDiffs diffs={fieldDiffs} />
        {change.kind === 'removed' ? (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.protection.sensitiveData.preview.removedNote',
              defaultMessage: '发布后不再生效；端点仍按分类检测。',
            })}
          </Typography.Text>
        ) : issue ? (
          <Space size={6} wrap>
            <Tag color="warning">
              {intl.formatMessage({
                id: 'pages.protection.sensitiveData.behavior.blockNotExecutable',
                defaultMessage: '拦截模式下不可执行',
              })}
            </Tag>
            <Typography.Text type="secondary">
              {intl.formatMessage(
                {
                  id: 'pages.protection.sensitiveData.preview.issueBlocked',
                  defaultMessage: '{issue}；保存拦截策略会被后端拒绝。',
                },
                { issue },
              )}
            </Typography.Text>
          </Space>
        ) : execution ? (
          <Space size={6} wrap>
            <Tag color={execution.color}>{execution.label}</Tag>
            <Typography.Text type="secondary">
              {intl.formatMessage(
                {
                  id: 'pages.protection.sensitiveData.preview.executionNote',
                  defaultMessage: '{note}；端点只检测并脱敏上报。',
                },
                { note: execution.note },
              )}
            </Typography.Text>
          </Space>
        ) : null}
      </Flex>
    </Card>
  );
}

function detectorEffect(change: DetectorChange): string {
  const intl = getIntl();
  const detector = change.draft ?? change.published;
  if (!detector) return '';
  if (change.kind === 'added') {
    return intl.formatMessage({
      id: 'pages.protection.sensitiveData.preview.detectorAdded',
      defaultMessage: '新增并参与匹配。',
    });
  }
  if (change.kind === 'removed') {
    return intl.formatMessage({
      id: 'pages.protection.sensitiveData.preview.detectorRemoved',
      defaultMessage: '移除，不再参与匹配。',
    });
  }
  if (change.kind === 'disabled') {
    return intl.formatMessage({
      id: 'pages.protection.sensitiveData.preview.detectorDisabled',
      defaultMessage: '停止参与匹配；引用它的规则必须同步删除。',
    });
  }
  return intl.formatMessage(
    detector.enabled
      ? {
          id: 'pages.protection.sensitiveData.preview.detectorUpdated',
          defaultMessage: '配置更新，继续参与匹配。',
        }
      : {
          id: 'pages.protection.sensitiveData.preview.detectorUpdatedDisabled',
          defaultMessage: '配置更新，但当前停用。',
        },
  );
}

function DetectorListItem({ change }: { change: DetectorChange }) {
  const intl = useIntl();
  const detector = change.draft ?? change.published;
  if (!detector) return null;
  const fieldDiffs =
    change.kind === 'modified' && change.draft && change.published
      ? diffDetectorFields(change.published, change.draft)
      : [];

  return (
    <Card type="inner" size="small">
      <Flex vertical gap={6}>
        <Space size={4} wrap>
          <Tag color={changeColor(change.kind)}>
            {changeKindLabel(change.kind)}
          </Tag>
          <Typography.Text strong>
            {detector.name || detector.category}
          </Typography.Text>
          <Typography.Text code>{detector.category}</Typography.Text>
          <Tag color={detector.builtin ? 'default' : 'purple'}>
            {intl.formatMessage(
              detector.builtin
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
          <Tag color={detector.enabled ? 'green' : 'default'}>
            {intl.formatMessage(
              detector.enabled
                ? {
                    id: 'pages.protection.sensitiveData.preview.enabled',
                    defaultMessage: '启用',
                  }
                : {
                    id: 'pages.protection.sensitiveData.change.disabled',
                    defaultMessage: '停用',
                  },
            )}
          </Tag>
        </Space>
        <Typography.Text type="secondary">
          {groupTitleOf(detector.category)}
        </Typography.Text>
        <FieldDiffs diffs={fieldDiffs} />
        <Typography.Text type="secondary">
          {detectorEffect(change)}
        </Typography.Text>
      </Flex>
    </Card>
  );
}

/**
 * 发布前检查：以 diff 视图对比已发布快照与草稿。先给出发布前后的版本摘要，
 * 再按运行规则、识别分类、原文采集分组展示变更，最后说明下发范围与终端回执。
 */
export default function PublishPreview({
  open,
  draftMode,
  draftDetectors,
  draftRules,
  draftCapture,
  published,
  currentRevision,
  canPublish,
  permissionHint,
  publishing,
  publishError,
  syncSummary,
  syncLoading,
  onRefreshSync,
  onClose,
  onPublish,
}: Props) {
  const intl = useIntl();
  const ruleChanges = useMemo(
    () => diffRules(published?.rules ?? [], draftRules),
    [published, draftRules],
  );
  const detectorChanges = useMemo(
    () => diffDetectors(published?.detectors ?? [], draftDetectors),
    [published, draftDetectors],
  );
  const captureChanged = published
    ? published.capture_original !== draftCapture
    : draftCapture;
  const modeChanged = !published || published.mode !== draftMode;
  const groupedRules = useMemo(() => groupChanges(ruleChanges), [ruleChanges]);
  const groupedDetectors = useMemo(
    () => groupChanges(detectorChanges),
    [detectorChanges],
  );
  const blockIssues = draftRules
    .map((rule) => ({ rule, issue: blockIssueOf(rule, draftMode) }))
    .filter((entry): entry is { rule: SensitiveRule; issue: string } =>
      Boolean(entry.issue),
    );
  const hasChanges =
    ruleChanges.length > 0 ||
    detectorChanges.length > 0 ||
    captureChanged ||
    modeChanged;

  return (
    <Modal
      open={open}
      title={intl.formatMessage(
        {
          id: 'pages.protection.sensitiveData.preview.title',
          defaultMessage: '检查并发布 · {mode}',
        },
        { mode: modeLabel(draftMode) },
      )}
      width={980}
      destroyOnHidden
      styles={{ body: { maxHeight: '64vh', overflowY: 'auto' } }}
      onCancel={publishing ? undefined : onClose}
      footer={
        <Space>
          <Button onClick={onClose} disabled={publishing}>
            {intl.formatMessage({
              id: 'pages.protection.sensitiveData.cancel',
              defaultMessage: '取消',
            })}
          </Button>
          <Button
            type="primary"
            danger={draftMode === 'block'}
            loading={publishing}
            disabled={!canPublish || blockIssues.length > 0}
            onClick={onPublish}
          >
            {intl.formatMessage(
              draftMode === 'block'
                ? {
                    id: 'pages.protection.sensitiveData.preview.publishBlock',
                    defaultMessage: '保存并发布为拦截',
                  }
                : {
                    id: 'pages.protection.sensitiveData.preview.publishObserve',
                    defaultMessage: '保存并发布为观察',
                  },
            )}
          </Button>
        </Space>
      }
    >
      <Flex vertical gap={16}>
        <Descriptions
          size="small"
          bordered
          column={2}
          items={[
            {
              key: 'published',
              label: intl.formatMessage({
                id: 'pages.protection.sensitiveData.preview.published',
                defaultMessage: '已发布',
              }),
              children: published ? (
                <Space size={4} wrap>
                  <Typography.Text strong>
                    v{published.revision}
                  </Typography.Text>
                  <Tag color={published.mode === 'block' ? 'red' : 'blue'}>
                    {modeLabel(published.mode)}
                  </Tag>
                  <Tag
                    color={published.capture_original ? 'orange' : 'default'}
                  >
                    {intl.formatMessage(
                      {
                        id: 'pages.protection.sensitiveData.preview.captureState',
                        defaultMessage: '原文采集 {state}',
                      },
                      {
                        state: intl.formatMessage(
                          published.capture_original
                            ? {
                                id: 'pages.protection.sensitiveData.capture.on',
                                defaultMessage: '开启',
                              }
                            : {
                                id: 'pages.protection.sensitiveData.capture.off',
                                defaultMessage: '关闭',
                              },
                        ),
                      },
                    )}
                  </Tag>
                </Space>
              ) : (
                <Tag>
                  {intl.formatMessage({
                    id: 'pages.protection.sensitiveData.unpublished',
                    defaultMessage: '未发布',
                  })}
                </Tag>
              ),
            },
            {
              key: 'next',
              label: intl.formatMessage({
                id: 'pages.protection.sensitiveData.preview.nextPublish',
                defaultMessage: '本次发布',
              }),
              children: (
                <Space size={4} wrap>
                  <Typography.Text strong>
                    {currentRevision > 0
                      ? `v${currentRevision}`
                      : intl.formatMessage({
                          id: 'pages.protection.sensitiveData.preview.generatedOnSave',
                          defaultMessage: '保存时生成',
                        })}
                  </Typography.Text>
                  <Tag color={draftMode === 'block' ? 'red' : 'blue'}>
                    {modeLabel(draftMode)}
                  </Tag>
                  <Tag color={draftCapture ? 'orange' : 'default'}>
                    {intl.formatMessage(
                      {
                        id: 'pages.protection.sensitiveData.preview.captureState',
                        defaultMessage: '原文采集 {state}',
                      },
                      {
                        state: intl.formatMessage(
                          draftCapture
                            ? {
                                id: 'pages.protection.sensitiveData.capture.on',
                                defaultMessage: '开启',
                              }
                            : {
                                id: 'pages.protection.sensitiveData.capture.off',
                                defaultMessage: '关闭',
                              },
                        ),
                      },
                    )}
                  </Tag>
                </Space>
              ),
            },
          ]}
        />

        {!hasChanges ? (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.protection.sensitiveData.preview.noChanges',
              defaultMessage: '本次无配置变更。继续发布会重新发布当前修订。',
            })}
          </Typography.Text>
        ) : null}

        {publishError ? (
          <Alert
            type="error"
            showIcon
            title={intl.formatMessage({
              id: 'pages.protection.sensitiveData.publishFailed',
              defaultMessage: '发布失败',
            })}
            description={
              <Space orientation="vertical" size={2}>
                <Typography.Text>{publishError}</Typography.Text>
                <Typography.Text type="secondary">
                  {intl.formatMessage({
                    id: 'pages.protection.sensitiveData.preview.publishFailedNote',
                    defaultMessage:
                      '草稿已保留；已发布版本与终端当前配置未被修改。',
                  })}
                </Typography.Text>
              </Space>
            }
          />
        ) : null}

        {!canPublish ? (
          <Alert
            type="warning"
            showIcon
            title={intl.formatMessage(
              draftMode === 'block'
                ? {
                    id: 'pages.protection.sensitiveData.preview.noPublishBlockPermission',
                    defaultMessage: '没有发布拦截的权限',
                  }
                : {
                    id: 'pages.protection.sensitiveData.preview.noPublishObservePermission',
                    defaultMessage: '没有发布观察的权限',
                  },
            )}
            description={permissionHint}
          />
        ) : null}

        <Card
          size="small"
          title={
            <Space size={4}>
              {intl.formatMessage({
                id: 'pages.protection.sensitiveData.tab.rulesTitle',
                defaultMessage: '运行规则',
              })}
              <HelpTip
                title={intl.formatMessage({
                  id: 'pages.protection.sensitiveData.boundary',
                  defaultMessage:
                    'AI Gateway 执行运行规则；端点检测后脱敏上报。',
                })}
                label={intl.formatMessage({
                  id: 'pages.protection.sensitiveData.preview.rulesHelpLabel',
                  defaultMessage: '运行规则执行方式',
                })}
              />
            </Space>
          }
          extra={<ChangeTags changes={ruleChanges} />}
        >
          <Flex vertical gap={8}>
            {blockIssues.length > 0 ? (
              <Alert
                type="warning"
                showIcon
                title={intl.formatMessage(
                  {
                    id: 'pages.protection.sensitiveData.preview.blockIssues',
                    defaultMessage:
                      '{count} 条规则在拦截模式下不满足同步控制条件',
                  },
                  { count: blockIssues.length },
                )}
                description={
                  <Space orientation="vertical" size={2}>
                    <Typography.Text>
                      {blockIssues
                        .map((entry) => entry.rule.id)
                        .join(
                          intl.formatMessage({
                            id: 'pages.protection.sensitiveData.enumSeparator',
                            defaultMessage: '、',
                          }),
                        )}
                    </Typography.Text>
                    <Typography.Text type="secondary">
                      {intl.formatMessage({
                        id: 'pages.protection.sensitiveData.preview.blockIssuesNote',
                        defaultMessage:
                          '后端会拒绝保存包含这些规则的拦截策略。请修改事件/动作，或把发布模式切回观察。',
                      })}
                    </Typography.Text>
                  </Space>
                }
              />
            ) : null}
            {ruleChanges.length ? (
              <Flex vertical gap={12}>
                {groupedRules.map((group) => (
                  <Flex vertical gap={4} key={group.key}>
                    <Typography.Text strong>
                      {group.label} {group.items.length}
                    </Typography.Text>
                    <Flex vertical gap={6}>
                      {group.items.map((change) => (
                        <RuleListItem
                          key={`${change.kind}-${change.id}`}
                          change={change}
                          draftMode={draftMode}
                        />
                      ))}
                    </Flex>
                  </Flex>
                ))}
              </Flex>
            ) : (
              <Typography.Text type="secondary">
                {intl.formatMessage(
                  {
                    id: 'pages.protection.sensitiveData.preview.rulesNoChange',
                    defaultMessage: '无变化，沿用已发布的 {count} 条运行规则。',
                  },
                  { count: published?.rules.length ?? 0 },
                )}
              </Typography.Text>
            )}
          </Flex>
        </Card>

        <Card
          size="small"
          title={
            <Space size={4}>
              {intl.formatMessage({
                id: 'pages.protection.sensitiveData.preview.detectorsTitle',
                defaultMessage: '识别分类',
              })}
              <HelpTip
                title={intl.formatMessage({
                  id: 'pages.protection.sensitiveData.preview.detectorsHelp',
                  defaultMessage:
                    '分类决定什么算敏感；端点按分类检测并脱敏上报。',
                })}
                label={intl.formatMessage({
                  id: 'pages.protection.sensitiveData.preview.detectorsHelpLabel',
                  defaultMessage: '识别分类执行方式',
                })}
              />
            </Space>
          }
          extra={<ChangeTags changes={detectorChanges} />}
        >
          <Flex vertical gap={8}>
            {detectorChanges.length ? (
              <Flex vertical gap={12}>
                {groupedDetectors.map((group) => (
                  <Flex vertical gap={4} key={group.key}>
                    <Typography.Text strong>
                      {group.label} {group.items.length}
                    </Typography.Text>
                    <Flex vertical gap={6}>
                      {group.items.map((change) => (
                        <DetectorListItem
                          key={`${change.kind}-${change.category}`}
                          change={change}
                        />
                      ))}
                    </Flex>
                  </Flex>
                ))}
              </Flex>
            ) : (
              <Typography.Text type="secondary">
                {intl.formatMessage(
                  {
                    id: 'pages.protection.sensitiveData.preview.detectorsNoChange',
                    defaultMessage: '无变化，沿用已发布的 {count} 个识别分类。',
                  },
                  { count: published?.detectors.length ?? 0 },
                )}
              </Typography.Text>
            )}
          </Flex>
        </Card>

        <Card
          size="small"
          title={
            <Space size={4}>
              {intl.formatMessage({
                id: 'pages.protection.sensitiveData.preview.captureTitle',
                defaultMessage: '原文采集',
              })}
              <HelpTip
                title={intl.formatMessage({
                  id: 'pages.protection.sensitiveData.preview.captureHelp',
                  defaultMessage:
                    '原文采集开关属于发布内容；保存草稿不会改变已发布版本，发布后端点才按新设置采集。',
                })}
                label={intl.formatMessage({
                  id: 'pages.protection.sensitiveData.preview.captureHelpLabel',
                  defaultMessage: '原文采集说明',
                })}
              />
            </Space>
          }
          extra={
            <Tag color={captureChanged ? 'orange' : 'default'}>
              {intl.formatMessage(
                captureChanged
                  ? {
                      id: 'pages.protection.sensitiveData.preview.changed',
                      defaultMessage: '有变更',
                    }
                  : {
                      id: 'pages.protection.sensitiveData.change.none',
                      defaultMessage: '无变化',
                    },
              )}
            </Tag>
          }
        >
          <Flex vertical gap={8}>
            <Descriptions
              size="small"
              bordered
              column={2}
              items={[
                {
                  key: 'published',
                  label: intl.formatMessage({
                    id: 'pages.protection.sensitiveData.preview.published',
                    defaultMessage: '已发布',
                  }),
                  children: (
                    <Tag
                      color={published?.capture_original ? 'orange' : 'default'}
                    >
                      {intl.formatMessage(
                        published
                          ? published.capture_original
                            ? {
                                id: 'pages.protection.sensitiveData.capture.on',
                                defaultMessage: '开启',
                              }
                            : {
                                id: 'pages.protection.sensitiveData.capture.off',
                                defaultMessage: '关闭',
                              }
                          : {
                              id: 'pages.protection.sensitiveData.unpublished',
                              defaultMessage: '未发布',
                            },
                      )}
                    </Tag>
                  ),
                },
                {
                  key: 'next',
                  label: intl.formatMessage({
                    id: 'pages.protection.sensitiveData.preview.thisTime',
                    defaultMessage: '本次',
                  }),
                  children: (
                    <Tag color={draftCapture ? 'orange' : 'default'}>
                      {intl.formatMessage(
                        draftCapture
                          ? {
                              id: 'pages.protection.sensitiveData.capture.on',
                              defaultMessage: '开启',
                            }
                          : {
                              id: 'pages.protection.sensitiveData.capture.off',
                              defaultMessage: '关闭',
                            },
                      )}
                    </Tag>
                  ),
                },
              ]}
            />
            <Typography.Text type="secondary">
              {captureChanged
                ? draftCapture
                  ? intl.formatMessage({
                      id: 'pages.protection.sensitiveData.preview.captureEnabled',
                      defaultMessage:
                        '发布后端点对命中敏感字段最多采集 512 字节原文，并以明文写入事件存储；仅具备 dlp:reveal 权限的用户可查看，查看会写审计。历史事件无法补采。',
                    })
                  : intl.formatMessage({
                      id: 'pages.protection.sensitiveData.preview.captureDisabled',
                      defaultMessage:
                        '发布后端点停止上报新的命中原文样本；历史样本仍按事件存储的保留期限存在。',
                    })
                : intl.formatMessage(
                    {
                      id: 'pages.protection.sensitiveData.preview.captureUnchanged',
                      defaultMessage:
                        '原文采集开关无变化（当前草稿：{state}）。',
                    },
                    {
                      state: intl.formatMessage(
                        draftCapture
                          ? {
                              id: 'pages.protection.sensitiveData.capture.on',
                              defaultMessage: '开启',
                            }
                          : {
                              id: 'pages.protection.sensitiveData.capture.off',
                              defaultMessage: '关闭',
                            },
                      ),
                    },
                  )}
            </Typography.Text>
            {captureChanged && draftCapture ? (
              <Typography.Text type="warning">
                {intl.formatMessage({
                  id: 'pages.protection.sensitiveData.preview.captureWarning',
                  defaultMessage:
                    '开启原文采集会将命中内容的明文写入事件存储，请确认权限与保留策略。',
                })}
              </Typography.Text>
            ) : null}
          </Flex>
        </Card>

        <Card
          size="small"
          title={
            <Space size={4}>
              {intl.formatMessage({
                id: 'pages.protection.sensitiveData.preview.scopeTitle',
                defaultMessage: '下发范围与生效时机',
              })}
              <HelpTip
                title={intl.formatMessage({
                  id: 'pages.protection.sensitiveData.preview.scopeHelp',
                  defaultMessage:
                    '控制台发布成功、终端下发成功和实际执行是三种不同状态。',
                })}
                label={intl.formatMessage({
                  id: 'pages.protection.sensitiveData.preview.scopeHelpLabel',
                  defaultMessage: '下发与生效说明',
                })}
              />
            </Space>
          }
        >
          <Flex vertical gap={8}>
            <Descriptions
              size="small"
              bordered
              column={1}
              items={[
                {
                  key: 'gateway',
                  label: intl.formatMessage({
                    id: 'pages.protection.sensitiveData.preview.gatewayEffective',
                    defaultMessage: 'Gateway 生效',
                  }),
                  children: intl.formatMessage({
                    id: 'pages.protection.sensitiveData.preview.gatewayEffectiveNote',
                    defaultMessage:
                      '运行规则只作用于经过 Gateway 的模型请求/响应；发布策略后需在「AI Gateway → 模型与路由」发布配置，Gateway 才会加载新的检测规则。',
                  }),
                },
                {
                  key: 'agent',
                  label: intl.formatMessage({
                    id: 'pages.protection.sensitiveData.sync.label',
                    defaultMessage: 'Agent 同步',
                  }),
                  children: intl.formatMessage({
                    id: 'pages.protection.sensitiveData.preview.agentSyncNote',
                    defaultMessage:
                      '组织内所有 Agent 在下次策略同步（连接建立或 bundle 版本变化）时接收新的签名快照。',
                  }),
                },
                {
                  key: 'receipt',
                  label: intl.formatMessage({
                    id: 'pages.protection.sensitiveData.preview.receipt',
                    defaultMessage: '终端回执',
                  }),
                  children: (
                    <Space size={8} wrap>
                      <SyncStatus
                        summary={syncSummary}
                        loading={syncLoading}
                        publishedRevision={published?.revision ?? null}
                        onRefresh={onRefreshSync}
                      />
                      <Typography.Text
                        type="secondary"
                        style={{ fontSize: 12 }}
                      >
                        {intl.formatMessage({
                          id: 'pages.protection.sensitiveData.preview.receiptNote',
                          defaultMessage:
                            '发布成功不等于终端已确认应用；回执只根据终端心跳展示。',
                        })}
                      </Typography.Text>
                    </Space>
                  ),
                },
              ]}
            />
          </Flex>
        </Card>
      </Flex>
    </Modal>
  );
}
