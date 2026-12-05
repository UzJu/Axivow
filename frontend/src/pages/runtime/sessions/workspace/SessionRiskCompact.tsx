import { AlertOutlined, RadarChartOutlined } from '@ant-design/icons';
import { getLocale, useIntl } from '@umijs/max';
import { Button, Drawer, Flex, Space, Tag, Typography } from 'antd';
import { useState } from 'react';
import SessionAiRisk from '@/pages/runtime/session-detail/ai-risk';
import type { PolicyDecision, SessionTrace } from '@/services/axivow/runtime';
import type { SessionPageItem } from '../types';

type Props = {
  trace: SessionTrace;
  session?: SessionPageItem;
  canReadJudgment: boolean;
  onNavigatePolicy?: () => void;
};

function compactTime(value?: string) {
  if (!value) return '—';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleString(getLocale(), {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  });
}

function actionColor(action: string) {
  if (action === 'denied' || action === 'blocked') return 'red';
  if (action === 'redacted' || action === 'would_redact') return 'orange';
  if (action === 'would_block') return 'gold';
  return 'default';
}

function PolicyRow({ decision }: { decision: PolicyDecision }) {
  const intl = useIntl();
  return (
    <div className="session-risk-compact__policy">
      <Tag color={actionColor(decision.action)}>{decision.action}</Tag>
      <div className="session-risk-compact__policy-main">
        <b>
          {decision.rule_id ||
            intl.formatMessage({
              id: 'pages.runtime.sessions.riskCompact.ruleNotReported',
              defaultMessage: '未上报规则',
            })}
        </b>
        <span>
          {decision.control_point ||
            intl.formatMessage({
              id: 'pages.runtime.sessions.riskCompact.controlPointNotReported',
              defaultMessage: '控制点未上报',
            })}
          {decision.execution_status ? ` · ${decision.execution_status}` : ''}
        </span>
      </div>
      <span className="session-risk-compact__time">
        {compactTime(decision.observed_at)}
      </span>
    </div>
  );
}

/**
 * 侧栏风险摘要。只展示计数和最近几条策略判定；完整策略表在主区“策略”
 * 页签，AI 研判放进抽屉，避免宽表格撑破 400px 面板。
 */
export default function SessionRiskCompact({
  trace,
  session,
  canReadJudgment,
  onNavigatePolicy,
}: Props) {
  const intl = useIntl();
  const [aiOpen, setAiOpen] = useState(false);
  const decisions = trace.policy_decisions.slice(0, 5);
  const total = trace.policy_decisions.length;

  return (
    <Flex vertical gap={10} className="session-risk-compact">
      <div className="session-risk-compact__stats">
        <div className="session-risk-compact__stat">
          <span>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.riskCompact.runtimeRisk',
              defaultMessage: '运行时风险',
            })}
          </span>
          <strong>{session?.risk_count ?? '—'}</strong>
        </div>
        <div className="session-risk-compact__stat">
          <span>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.riskCompact.actualBlocked',
              defaultMessage: '实际阻断',
            })}
          </span>
          <strong>{session?.blocked_count ?? '—'}</strong>
        </div>
        <div className="session-risk-compact__stat">
          <span>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.riskCompact.coverageGaps',
              defaultMessage: '覆盖缺口',
            })}
          </span>
          <strong>{session?.coverage_gap_count ?? '—'}</strong>
        </div>
        <div className="session-risk-compact__stat">
          <span>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.riskCompact.policyJudgments',
              defaultMessage: '策略判定',
            })}
          </span>
          <strong>{total}</strong>
        </div>
      </div>

      <div>
        <div className="session-risk-compact__head">
          <Typography.Text
            type="secondary"
            className="session-risk-compact__label"
          >
            {intl.formatMessage({
              id: 'pages.runtime.sessions.riskCompact.recentJudgments',
              defaultMessage: '最近策略判定',
            })}
          </Typography.Text>
          <Space size={4}>
            {onNavigatePolicy ? (
              <Button size="small" type="link" onClick={onNavigatePolicy}>
                {intl.formatMessage({
                  id: 'pages.runtime.sessions.riskCompact.allPolicies',
                  defaultMessage: '全部策略',
                })}
              </Button>
            ) : null}
            {canReadJudgment ? (
              <Button
                icon={<RadarChartOutlined />}
                size="small"
                type="link"
                onClick={() => setAiOpen(true)}
              >
                {intl.formatMessage({
                  id: 'pages.runtime.sessions.riskCompact.aiJudgment',
                  defaultMessage: 'AI 研判',
                })}
              </Button>
            ) : null}
          </Space>
        </div>
        {decisions.length ? (
          <div className="session-risk-compact__policies">
            {decisions.map((decision) => (
              <PolicyRow
                key={`${decision.event_id}-${decision.rule_id ?? ''}-${decision.observed_at}`}
                decision={decision}
              />
            ))}
          </div>
        ) : (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.sessions.riskCompact.noJudgments',
              defaultMessage: '该会话没有策略判定记录。',
            })}
          </Typography.Text>
        )}
      </div>

      {!canReadJudgment ? (
        <div className="session-risk-compact__permission">
          <AlertOutlined />{' '}
          {intl.formatMessage({
            id: 'pages.runtime.sessions.riskCompact.noJudgmentPermission',
            defaultMessage: '没有 AI 研判权限（runtime:judgment_read）',
          })}
        </div>
      ) : null}

      <Drawer
        title={intl.formatMessage({
          id: 'pages.runtime.sessions.riskCompact.aiJudgment',
          defaultMessage: 'AI 研判',
        })}
        open={aiOpen}
        onClose={() => setAiOpen(false)}
        size={720}
        destroyOnHidden
      >
        <SessionAiRisk sessionId={trace.session.id} canRead={canReadJudgment} />
      </Drawer>
    </Flex>
  );
}
