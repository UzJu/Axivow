import {
  ArrowRightOutlined,
  SafetyCertificateOutlined,
  ThunderboltOutlined,
  ToolOutlined,
} from '@ant-design/icons';
import { Button, Descriptions, Flex, Space, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import { getRuntimeJudgment } from '@/services/axivow/judgments';
import { evidenceTagColor } from './execution-evidence';
import { JudgmentTag } from './judgment-ui';
import {
  agentProductLabel,
  effectMeta,
  formatAlertTime,
  policyModeMeta,
  scopeValue,
} from './model';
import type { AlertEvidenceState } from './use-alert-evidence';

function textValue(value: unknown): string {
  return typeof value === 'string' ? value : '';
}

function clip(value: string, limit = 4000) {
  return value.length > limit ? `${value.slice(0, limit)}\n…（已截断）` : value;
}

const judgmentStatusLabels: Record<string, string> = {
  succeeded: '已完成',
  failed: '失败',
  undetermined: '不可判定',
  skipped_budget: '预算跳过',
};

/**
 * 告警详情首屏：发生了什么，以及 AI 研判、策略决策、实际结果三个独立状态。
 * 事件链与证据分别放在独立页签，避免首屏过长。
 */
export default function AlertOverview({
  alert,
  title,
  endpoint,
  canReadJudgment,
  canRunJudgment,
  evidenceState,
  onReview,
  onOpenEvidence,
  onRunJudgment,
}: {
  alert: RuntimeAlert;
  title: string;
  endpoint: string;
  canReadJudgment: boolean;
  canRunJudgment: boolean;
  evidenceState: AlertEvidenceState;
  onReview: () => void;
  onOpenEvidence: () => void;
  onRunJudgment: () => void;
}) {
  const { observation, evidence, traceLoading, traceFailed } = evidenceState;

  const [rationale, setRationale] = useState('');
  const [rationaleLoading, setRationaleLoading] = useState(false);
  const [rationaleFailed, setRationaleFailed] = useState(false);
  const judgmentId = alert.judgment?.judgment_id;

  // 列表摘要按契约不含 rationale；详情只对当前告警补一次完整研判请求。
  useEffect(() => {
    let cancelled = false;
    setRationale('');
    setRationaleFailed(false);
    setRationaleLoading(false);
    if (!canReadJudgment || !judgmentId) return;
    setRationaleLoading(true);
    getRuntimeJudgment(judgmentId)
      .then((value) => {
        if (!cancelled) setRationale(value.rationale?.trim() ?? '');
      })
      .catch(() => {
        if (!cancelled) setRationaleFailed(true);
      })
      .finally(() => {
        if (!cancelled) setRationaleLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [canReadJudgment, judgmentId]);

  const fields = observation?.normalized_fields ?? {};
  const input =
    fields.tool_input && typeof fields.tool_input === 'object'
      ? (fields.tool_input as Record<string, unknown>)
      : {};
  const command = textValue(input.command) || textValue(fields.command);
  const path =
    textValue(input.file_path) ||
    textValue(input.path) ||
    textValue(fields.file_path);
  const prompt = textValue(fields.prompt);
  const tool = textValue(fields.tool_name);
  const payload =
    command ||
    path ||
    prompt ||
    (Object.keys(input).length ? JSON.stringify(input, null, 2) : '');
  const agent =
    agentProductLabel(scopeValue(alert.scope, 'agent_product')) || '未知 Agent';
  const user = scopeValue(alert.scope, 'os_user_id');
  const detection = alert.detection;
  const policy = policyModeMeta(alert);
  const effect = effectMeta(alert.effect_status);
  const isPromptEvent = alert.control_point === 'UserPromptSubmit';

  const actionSummary = tool
    ? `调用 ${tool}${payload ? `（${clip(payload, 60)}）` : ''}`
    : isPromptEvent
      ? '提交用户输入'
      : '产生运行时行为';
  const narrative = detection?.explanation?.trim()
    ? `${agent} ${actionSummary}，${detection.explanation.trim()}`
    : `${agent} ${actionSummary}，命中「${title}」。后端未提供检测解释，请结合证据与会话核对。`;

  const judgment = alert.judgment;
  const stale = judgment?.stale === true;
  const shadow = alert.detection?.shadow === true || judgment?.shadow === true;

  return (
    <Flex vertical gap={16}>
      <Flex vertical gap={8}>
        <Flex align="center" justify="space-between" gap={12} wrap>
          <Space size={6}>
            <SafetyCertificateOutlined
              style={{ color: 'var(--ant-color-primary, #1677ff)' }}
            />
            <Typography.Text strong>告警概览</Typography.Text>
          </Space>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {formatAlertTime(alert.last_seen)}
          </Typography.Text>
        </Flex>
        <Typography.Paragraph style={{ margin: 0, fontSize: 15 }}>
          {narrative}
        </Typography.Paragraph>
        <Space size={12} wrap>
          <Typography.Text type="secondary">
            {endpoint || '未识别终端'}
          </Typography.Text>
          <Typography.Text type="secondary">
            {user ? `用户 ${user}` : '用户未上报'}
          </Typography.Text>
          <Typography.Text type="secondary">{agent}</Typography.Text>
          {alert.count > 1 ? (
            <Typography.Text type="secondary">
              累计命中 {alert.count} 次
            </Typography.Text>
          ) : null}
        </Space>
      </Flex>

      <Descriptions
        size="small"
        bordered
        layout="vertical"
        column={{ xs: 1, sm: 1, md: 3 }}
        items={[
          {
            key: 'judgment',
            label: (
              <Space size={4}>
                <SafetyCertificateOutlined /> AI 研判
              </Space>
            ),
            children: !canReadJudgment ? (
              <Flex vertical gap={4}>
                <Tag>无权限</Tag>
                <Typography.Text type="secondary">
                  当前账号缺少 runtime:judgment_read；不能把缺失当作未研判。
                </Typography.Text>
              </Flex>
            ) : judgment ? (
              <Flex vertical gap={4}>
                <Space size={4} wrap>
                  <JudgmentTag
                    judgment={judgment}
                    showScore={false}
                    showFlags={false}
                    showErrorCode={false}
                  />
                  <Tag>
                    {judgmentStatusLabels[judgment.status] ?? judgment.status}
                  </Tag>
                  {judgment.shadow ? <Tag color="purple">影子研判</Tag> : null}
                  {stale ? <Tag color="gold">最新命中待研判</Tag> : null}
                </Space>
                <Typography.Text type="secondary">
                  风险 {judgment.risk_score}/100 · 置信度{' '}
                  {judgment.confidence.toFixed(2)}
                </Typography.Text>
                <Typography.Text type="secondary">
                  研判时间：{formatAlertTime(judgment.created_at)} ·
                  适用范围：本次告警与会话窗口（
                  {alert.control_point || '控制点未上报'}）
                </Typography.Text>
                {stale ? (
                  <Typography.Text type="warning">
                    最新命中 {formatAlertTime(alert.last_seen)}{' '}
                    晚于该研判；结论可能已过期，请结合最近证据复核。
                  </Typography.Text>
                ) : null}
                {rationale ? (
                  <Typography.Paragraph
                    type="secondary"
                    ellipsis={{ rows: 3 }}
                    style={{ margin: 0 }}
                  >
                    {rationale}
                  </Typography.Paragraph>
                ) : rationaleLoading ? (
                  <Typography.Text type="secondary">
                    正在读取 AI 分析理由…
                  </Typography.Text>
                ) : rationaleFailed ? (
                  <Typography.Text type="secondary">
                    AI 分析理由读取失败；可在「证据与上下文」中查看完整记录。
                  </Typography.Text>
                ) : null}
              </Flex>
            ) : (
              <Flex vertical gap={4}>
                <Tag>未研判</Tag>
                <Typography.Text type="secondary">
                  尚未生成 AI 研判；未研判不代表没有风险。
                </Typography.Text>
                {canRunJudgment ? (
                  <Button
                    size="small"
                    style={{ alignSelf: 'flex-start' }}
                    onClick={onRunJudgment}
                  >
                    发起 AI 研判
                  </Button>
                ) : null}
              </Flex>
            ),
          },
          {
            key: 'policy',
            label: (
              <Space size={4}>
                <ThunderboltOutlined /> 策略决策
              </Space>
            ),
            children: (
              <Flex vertical gap={4}>
                <Space size={4} wrap>
                  <Tag
                    color={
                      policy.tone === 'success'
                        ? 'green'
                        : policy.tone === 'warning'
                          ? 'gold'
                          : 'default'
                    }
                  >
                    {policy.modeLabel}
                  </Tag>
                  <Tag variant="outlined">{policy.actionLabel}</Tag>
                  {shadow ? <Tag color="purple">影子</Tag> : null}
                </Space>
                <Typography.Text type="secondary">
                  {policy.note}
                </Typography.Text>
                <Typography.Text type="secondary">
                  端点回执：{effect.label}
                  {alert.policy_version
                    ? ` · 策略版本 ${alert.policy_version}`
                    : ' · 策略版本未上报'}
                </Typography.Text>
              </Flex>
            ),
          },
          {
            key: 'result',
            label: (
              <Space size={4}>
                <ToolOutlined /> 实际结果
              </Space>
            ),
            children: (
              <Flex vertical gap={4}>
                <Space size={4} wrap>
                  <Tag color={evidenceTagColor(evidence?.tone ?? 'default')}>
                    {evidence?.label ?? '证据尚未读取'}
                  </Tag>
                  {traceLoading ? <Tag color="blue">读取中</Tag> : null}
                  {traceFailed ? <Tag color="orange">读取失败</Tag> : null}
                </Space>
                <Typography.Text type="secondary">
                  {evidence?.description ??
                    '尚未读取工具返回；无法确认后续风险动作是否执行。'}
                </Typography.Text>
                {evidence?.resultEvent ? (
                  <Typography.Text type="secondary">
                    结果来源：{evidence.resultEvent.event_id} ·{' '}
                    {formatAlertTime(evidence.resultEvent.observed_at)}
                  </Typography.Text>
                ) : null}
                {evidence && evidence.kind !== 'not_applicable' ? (
                  <Button
                    size="small"
                    type={
                      evidence.kind === 'not_requested' ? 'primary' : 'default'
                    }
                    style={{ alignSelf: 'flex-start' }}
                    loading={traceLoading}
                    onClick={onReview}
                  >
                    {evidence.kind === 'not_requested'
                      ? '核查执行结果'
                      : '重新核查执行结果'}
                  </Button>
                ) : null}
              </Flex>
            ),
          },
        ]}
      />

      <Space wrap>
        <Button icon={<ArrowRightOutlined />} onClick={onOpenEvidence}>
          查看证据与上下文
        </Button>
      </Space>
    </Flex>
  );
}
