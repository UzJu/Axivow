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
  changeKindLabel,
  type ChangeKind,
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
  return mode === 'block' ? '拦截 · 执行动作' : '观察 · 仅记录';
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
  const stats = counts(changes);
  if (!changes.length) return <Tag>无变化</Tag>;
  return (
    <Space size={4} wrap>
      {stats.added ? <Tag color="green">新增 {stats.added}</Tag> : null}
      {stats.modified ? <Tag color="blue">修改 {stats.modified}</Tag> : null}
      {stats.stopped ? <Tag color="red">停用 {stats.stopped}</Tag> : null}
    </Space>
  );
}

type ChangeGroup<T> = { key: string; label: string; items: T[] };

function groupChanges<T extends { kind: ChangeKind }>(
  changes: T[],
): ChangeGroup<T>[] {
  const groups: ChangeGroup<T>[] = [
    {
      key: 'added',
      label: '新增',
      items: changes.filter((change) => change.kind === 'added'),
    },
    {
      key: 'modified',
      label: '修改',
      items: changes.filter((change) => change.kind === 'modified'),
    },
    {
      key: 'stopped',
      label: '停用',
      items: changes.filter(
        (change) => change.kind === 'removed' || change.kind === 'disabled',
      ),
    },
  ];
  return groups.filter((group) => group.items.length > 0);
}

type FieldDiff = { label: string; before: string; after: string };

const RULE_FIELD_LABELS: Record<string, string> = {
  priority: '优先级',
  event: '事件',
  field: '字段',
  detector: '识别分类',
  action: '配置动作',
  replacement: '替换占位符',
  mode: '规则级模式',
};

function ruleFieldValues(rule: SensitiveRule): Record<string, string> {
  return {
    priority: `P${rule.priority}`,
    event: rule.event,
    field: ruleFieldLabel(rule),
    detector: rule.detector,
    action: ruleActionLabel(rule.action),
    replacement: rule.replacement?.trim() ? rule.replacement : '未设置',
    mode: rule.mode
      ? rule.mode === 'block'
        ? '规则级拦截'
        : '规则级观察'
      : '继承发布模式',
  };
}

function diffRuleFields(
  before: SensitiveRule,
  after: SensitiveRule,
): FieldDiff[] {
  const oldValues = ruleFieldValues(before);
  const newValues = ruleFieldValues(after);
  return Object.keys(RULE_FIELD_LABELS)
    .filter((key) => oldValues[key] !== newValues[key])
    .map((key) => ({
      label: RULE_FIELD_LABELS[key],
      before: oldValues[key],
      after: newValues[key],
    }));
}

const DETECTOR_FIELD_LABELS: Record<string, string> = {
  name: '名称',
  description: '说明',
  pattern: '匹配模式',
  validator: '校验器',
  enabled: '启用状态',
  sample: '正例',
  counter_example: '反例',
};

function detectorFieldValues(
  detector: SensitiveDetector,
): Record<string, string> {
  return {
    name: detector.name?.trim() || '未命名',
    description: detector.description?.trim() || '未填写',
    pattern: detector.pattern || '未设置',
    validator: detector.validator || 'none',
    enabled: detector.enabled ? '启用' : '停用',
    sample: detector.sample?.trim() || '未设置',
    counter_example: detector.counter_example?.trim() || '未设置',
  };
}

function diffDetectorFields(
  before: SensitiveDetector,
  after: SensitiveDetector,
): FieldDiff[] {
  const oldValues = detectorFieldValues(before);
  const newValues = detectorFieldValues(after);
  return Object.keys(DETECTOR_FIELD_LABELS)
    .filter((key) => oldValues[key] !== newValues[key])
    .map((key) => ({
      label: DETECTOR_FIELD_LABELS[key],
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
  // Gateway 的实际语义：发布模式观察时一律只告警；规则级观察
  // 在拦截策略下也只告警。规则级拦截不会提升观察策略的执行强度。
  if (draftMode === 'observe') {
    return {
      label: '仅记录（would_*）',
      color: 'blue',
      note: '发布模式观察',
    };
  }
  if (rule.mode === 'observe') {
    return {
      label: '仅记录（would_*）',
      color: 'blue',
      note: '规则级观察',
    };
  }
  if (rule.action === 'deny') {
    return {
      label: 'AI Gateway 拦截',
      color: 'red',
      note: rule.mode === 'block' ? '规则级拦截' : '继承发布模式',
    };
  }
  return {
    label: 'AI Gateway 脱敏',
    color: 'orange',
    note: rule.mode === 'block' ? '规则级拦截' : '继承发布模式',
  };
}

function RuleListItem({
  change,
  draftMode,
}: {
  change: RuleChange;
  draftMode: 'observe' | 'block';
}) {
  const rule = change.draft ?? change.published;
  if (!rule) return null;
  const issue = change.kind === 'removed' ? null : blockIssueOf(rule, draftMode);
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
            {isSyncEvent(rule.event) ? '同步控制点' : '仅观察'}
          </Tag>
          {rule.action === 'redact' ? (
            <Tag color={isRedactableEvent(rule.event) ? 'orange' : 'default'}>
              {isRedactableEvent(rule.event) ? '可改写' : '不可改写'}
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
            发布后不再生效；端点仍按分类检测。
          </Typography.Text>
        ) : issue ? (
          <Space size={6} wrap>
            <Tag color="warning">拦截模式下不可执行</Tag>
            <Typography.Text type="secondary">
              {issue}；保存拦截策略会被后端拒绝。
            </Typography.Text>
          </Space>
        ) : execution ? (
          <Space size={6} wrap>
            <Tag color={execution.color}>{execution.label}</Tag>
            <Typography.Text type="secondary">
              {execution.note}；端点只检测并脱敏上报。
            </Typography.Text>
          </Space>
        ) : null}
      </Flex>
    </Card>
  );
}

function detectorEffect(change: DetectorChange): string {
  const detector = change.draft ?? change.published;
  if (!detector) return '';
  if (change.kind === 'added') return '新增并参与匹配。';
  if (change.kind === 'removed') return '移除，不再参与匹配。';
  if (change.kind === 'disabled') {
    return '停止参与匹配；引用它的规则必须同步删除。';
  }
  return detector.enabled ? '配置更新，继续参与匹配。' : '配置更新，但当前停用。';
}

function DetectorListItem({ change }: { change: DetectorChange }) {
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
            {detector.builtin ? '内置' : '自定义'}
          </Tag>
          <Tag color={detector.enabled ? 'green' : 'default'}>
            {detector.enabled ? '启用' : '停用'}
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
      title={`检查并发布 · ${modeLabel(draftMode)}`}
      width={980}
      destroyOnHidden
      styles={{ body: { maxHeight: '64vh', overflowY: 'auto' } }}
      onCancel={publishing ? undefined : onClose}
      footer={
        <Space>
          <Button onClick={onClose} disabled={publishing}>
            取消
          </Button>
          <Button
            type="primary"
            danger={draftMode === 'block'}
            loading={publishing}
            disabled={!canPublish || blockIssues.length > 0}
            onClick={onPublish}
          >
            保存并发布为{draftMode === 'block' ? '拦截' : '观察'}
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
              label: '已发布',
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
                    原文采集 {published.capture_original ? '开启' : '关闭'}
                  </Tag>
                </Space>
              ) : (
                <Tag>未发布</Tag>
              ),
            },
            {
              key: 'next',
              label: '本次发布',
              children: (
                <Space size={4} wrap>
                  <Typography.Text strong>
                    {currentRevision > 0
                      ? `v${currentRevision}`
                      : '保存时生成'}
                  </Typography.Text>
                  <Tag color={draftMode === 'block' ? 'red' : 'blue'}>
                    {modeLabel(draftMode)}
                  </Tag>
                  <Tag color={draftCapture ? 'orange' : 'default'}>
                    原文采集 {draftCapture ? '开启' : '关闭'}
                  </Tag>
                </Space>
              ),
            },
          ]}
        />

        {!hasChanges ? (
          <Typography.Text type="secondary">
            本次无配置变更。继续发布会重新发布当前修订。
          </Typography.Text>
        ) : null}

        {publishError ? (
          <Alert
            type="error"
            showIcon
            title="发布失败"
            description={
              <Space orientation="vertical" size={2}>
                <Typography.Text>{publishError}</Typography.Text>
                <Typography.Text type="secondary">
                  草稿已保留；已发布版本与终端当前配置未被修改。
                </Typography.Text>
              </Space>
            }
          />
        ) : null}

        {!canPublish ? (
          <Alert
            type="warning"
            showIcon
            title={`没有发布${draftMode === 'block' ? '拦截' : '观察'}的权限`}
            description={permissionHint}
          />
        ) : null}

        <Card
          size="small"
          title={
            <Space size={4}>
              运行规则
              <HelpTip
                title="AI Gateway 执行运行规则；端点检测后脱敏上报。"
                label="运行规则执行方式"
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
                title={`${blockIssues.length} 条规则在拦截模式下不满足同步控制条件`}
                description={
                  <Space orientation="vertical" size={2}>
                    <Typography.Text>
                      {blockIssues.map((entry) => entry.rule.id).join('、')}
                    </Typography.Text>
                    <Typography.Text type="secondary">
                      后端会拒绝保存包含这些规则的拦截策略。请修改事件/动作，或把发布模式切回观察。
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
                无变化，沿用已发布的 {published?.rules.length ?? 0} 条运行规则。
              </Typography.Text>
            )}
          </Flex>
        </Card>

        <Card
          size="small"
          title={
            <Space size={4}>
              识别分类
              <HelpTip
                title="分类决定什么算敏感；端点按分类检测并脱敏上报。"
                label="识别分类执行方式"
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
                无变化，沿用已发布的 {published?.detectors.length ?? 0}{' '}
                个识别分类。
              </Typography.Text>
            )}
          </Flex>
        </Card>

        <Card
          size="small"
          title={
            <Space size={4}>
              原文采集
              <HelpTip
                title="原文采集开关属于发布内容；保存草稿不会改变已发布版本，发布后端点才按新设置采集。"
                label="原文采集说明"
              />
            </Space>
          }
          extra={
            <Tag color={captureChanged ? 'orange' : 'default'}>
              {captureChanged ? '有变更' : '无变化'}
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
                  label: '已发布',
                  children: (
                    <Tag
                      color={
                        published?.capture_original ? 'orange' : 'default'
                      }
                    >
                      {published
                        ? published.capture_original
                          ? '开启'
                          : '关闭'
                        : '未发布'}
                    </Tag>
                  ),
                },
                {
                  key: 'next',
                  label: '本次',
                  children: (
                    <Tag color={draftCapture ? 'orange' : 'default'}>
                      {draftCapture ? '开启' : '关闭'}
                    </Tag>
                  ),
                },
              ]}
            />
            <Typography.Text type="secondary">
              {captureChanged
                ? draftCapture
                  ? '发布后端点对命中敏感字段最多采集 512 字节原文，并以明文写入事件存储；仅具备 dlp:reveal 权限的用户可查看，查看会写审计。历史事件无法补采。'
                  : '发布后端点停止上报新的命中原文样本；历史样本仍按事件存储的保留期限存在。'
                : `原文采集开关无变化（当前草稿：${draftCapture ? '开启' : '关闭'}）。`}
            </Typography.Text>
            {captureChanged && draftCapture ? (
              <Typography.Text type="warning">
                开启原文采集会将命中内容的明文写入事件存储，请确认权限与保留策略。
              </Typography.Text>
            ) : null}
          </Flex>
        </Card>

        <Card
          size="small"
          title={
            <Space size={4}>
              下发范围与生效时机
              <HelpTip
                title="控制台发布成功、终端下发成功和实际执行是三种不同状态。"
                label="下发与生效说明"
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
                  label: 'Gateway 生效',
                  children:
                    '发布后 Gateway 重新加载已发布策略；运行规则只作用于经过 Gateway 的模型请求/响应。',
                },
                {
                  key: 'agent',
                  label: 'Agent 同步',
                  children:
                    '组织内所有 Agent 在下次策略同步（连接建立或 bundle 版本变化）时接收新的签名快照。',
                },
                {
                  key: 'receipt',
                  label: '终端回执',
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
                        发布成功不等于终端已确认应用；回执只根据终端心跳展示。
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
