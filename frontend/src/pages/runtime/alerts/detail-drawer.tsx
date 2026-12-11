import {
  ArrowRightOutlined,
  FullscreenExitOutlined,
  FullscreenOutlined,
} from '@ant-design/icons';
import { Link, useIntl, useModel } from '@umijs/max';
import {
  Button,
  Drawer,
  Flex,
  Space,
  Tabs,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import { endpointOwnerText } from '@/components/EndpointIdentity';
import AlertDispositionModal from './disposition-modal';
import AlertDispositionRecord from './disposition-record';
import AlertEventChain from './event-chain';
import AlertEvidenceContext from './evidence-context';
import { DetectionSourceTag } from './judgment-ui';
import {
  agentProductLabel,
  executionReviewMeta,
  formatAlertTime,
  scopeValue,
  severityMeta,
  statusMeta,
  traceLink,
} from './model';
import AlertOverview from './overview';
import { useAlertEvidence } from './use-alert-evidence';
import './style.less';

/**
 * 告警详情抽屉：单列阅读布局，头部与底部操作固定，内容纵向滚动。
 * 首屏分开呈现 AI 研判、策略决策和实际结果；执行结果只在用户核查后读取。
 */
export default function AlertDetailDrawer({
  alert,
  canTriage,
  canRunJudgment,
  canReadJudgment,
  endpointNames,
  onClose,
  onUpdated,
}: {
  alert: RuntimeAlert | null;
  canTriage: boolean;
  canRunJudgment: boolean;
  /** 缺少 runtime:judgment_read 时不渲染 AI 研判列/摘要/Tab。 */
  canReadJudgment: boolean;
  /** endpoint_id → hostname；加载失败时为空映射，页面回退展示 ID。 */
  endpointNames?: ReadonlyMap<string, string>;
  onClose: () => void;
  onUpdated: (alert: RuntimeAlert) => void;
}) {
  const intl = useIntl();
  const { initialState } = useModel('@@initialState');
  const canReadSensitive =
    initialState?.currentUser?.permissions?.includes(
      'runtime:read_sensitive',
    ) ?? false;
  const [expanded, setExpanded] = useState(false);
  const [activeTab, setActiveTab] = useState('overview');
  const [dispositionOpen, setDispositionOpen] = useState(false);
  const [judgmentRun, setJudgmentRun] = useState<{
    alertId?: string;
    nonce: number;
  }>({ nonce: 0 });
  // 只有仍然属于当前告警的触发才生效，避免切换告警后误触发新告警的研判。
  const judgmentRunNonce =
    judgmentRun.alertId === alert?.alert_id ? judgmentRun.nonce : 0;

  const evidenceState = useAlertEvidence(alert, canReadSensitive);

  useEffect(() => {
    setExpanded(false);
    setActiveTab('overview');
    setDispositionOpen(false);
    setJudgmentRun({ alertId: alert?.alert_id, nonce: 0 });
  }, [alert?.alert_id]);

  const severity = severityMeta(alert?.severity);
  const status = statusMeta(alert?.status);
  const title =
    alert?.detection?.display_title ||
    alert?.detection?.basis_title ||
    intl.formatMessage({
      id: 'pages.runtime.alerts.detail.title',
      defaultMessage: '告警详情',
    });
  const shadow =
    alert?.detection?.shadow === true || alert?.judgment?.shadow === true;
  const endpointId = scopeValue(alert?.scope, 'endpoint_id');
  const endpointHostname = endpointId
    ? (endpointNames?.get(endpointId) ?? '')
    : '';
  const endpointText = endpointId
    ? endpointHostname
      ? `${endpointHostname}（${endpointId}）`
      : endpointId
    : intl.formatMessage({
        id: 'pages.runtime.alerts.detail.endpointNotProvided',
        defaultMessage: '终端未提供',
      });
  const user =
    scopeValue(alert?.scope, 'os_user_id') ||
    intl.formatMessage({
      id: 'pages.runtime.alerts.detail.userNotReported',
      defaultMessage: '用户未上报',
    });
  const agent =
    agentProductLabel(scopeValue(alert?.scope, 'agent_product')) ||
    intl.formatMessage({
      id: 'pages.runtime.alerts.detail.agentNotProvided',
      defaultMessage: 'Agent 未提供',
    });

  const baseLink = traceLink(alert?.scope);
  const anchorEvent =
    evidenceState.observation?.event_id || alert?.evidence_event_ids?.[0] || '';
  const sessionHref = baseLink
    ? `${baseLink.to}${
        anchorEvent
          ? `${baseLink.to.includes('?') ? '&' : '?'}event=${encodeURIComponent(anchorEvent)}`
          : ''
      }`
    : undefined;

  const evidence = evidenceState.evidence;
  const reviewable = alert ? executionReviewMeta(alert).reviewable : false;
  const needsReview = Boolean(
    evidence &&
      reviewable &&
      (evidence.kind === 'not_requested' ||
        evidence.kind === 'trace_failed' ||
        evidence.kind === 'loading'),
  );

  const startJudgment = () => {
    setActiveTab('evidence');
    setJudgmentRun((prev) => ({
      alertId: alert?.alert_id,
      nonce: prev.alertId === alert?.alert_id ? prev.nonce + 1 : 1,
    }));
  };

  const review = () => {
    evidenceState.review();
    setActiveTab('overview');
  };

  return (
    <Drawer
      open={Boolean(alert)}
      size={expanded ? '100vw' : 'min(960px, 100vw)'}
      title={
        alert ? (
          <Flex vertical gap={2}>
            <Space size={4} wrap>
              <Typography.Text strong style={{ fontSize: 16 }}>
                {title}
              </Typography.Text>
              <Tag color={severity.color}>{severity.label}</Tag>
              <Tag color={status.color} variant="outlined">
                {status.label}
              </Tag>
              <DetectionSourceTag detection={alert.detection} />
              {shadow ? (
                <Tag color="purple">
                  {intl.formatMessage({
                    id: 'pages.runtime.alerts.detail.shadow',
                    defaultMessage: '影子',
                  })}
                </Tag>
              ) : null}
            </Space>
            <Space size={12} wrap>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {endpointText}
              </Typography.Text>
              {endpointId ? (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {endpointOwnerText(alert?.endpoint_owner)
                    ? intl.formatMessage(
                        {
                          id: 'component.endpointIdentity.owner',
                          defaultMessage: '归属：{owner}',
                        },
                        { owner: endpointOwnerText(alert?.endpoint_owner) },
                      )
                    : intl.formatMessage({
                        id: 'component.endpointIdentity.unregistered',
                        defaultMessage: '归属：未登记',
                      })}
                </Typography.Text>
              ) : null}
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {user}
              </Typography.Text>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {agent}
              </Typography.Text>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {intl.formatMessage(
                  {
                    id: 'pages.runtime.alerts.detail.lastSeen',
                    defaultMessage: '最近命中 {time}',
                  },
                  { time: formatAlertTime(alert.last_seen) },
                )}
              </Typography.Text>
            </Space>
          </Flex>
        ) : (
          intl.formatMessage({
            id: 'pages.runtime.alerts.detail.title',
            defaultMessage: '告警详情',
          })
        )
      }
      extra={
        <Space size={8}>
          {sessionHref ? (
            <Link to={sessionHref}>
              <Button icon={<ArrowRightOutlined />}>
                {intl.formatMessage({
                  id: 'pages.runtime.alerts.detail.openSession',
                  defaultMessage: '打开 Agent 会话',
                })}
              </Button>
            </Link>
          ) : (
            <Tooltip
              title={intl.formatMessage({
                id: 'pages.runtime.alerts.detail.noSessionTooltip',
                defaultMessage: '未关联内部会话 ID，无法打开会话回放',
              })}
            >
              <Button icon={<ArrowRightOutlined />} disabled>
                {intl.formatMessage({
                  id: 'pages.runtime.alerts.detail.openSession',
                  defaultMessage: '打开 Agent 会话',
                })}
              </Button>
            </Tooltip>
          )}
          <Button
            aria-label={
              expanded
                ? intl.formatMessage({
                    id: 'pages.runtime.alerts.detail.collapse',
                    defaultMessage: '收起详情',
                  })
                : intl.formatMessage({
                    id: 'pages.runtime.alerts.detail.expand',
                    defaultMessage: '展开完整详情',
                  })
            }
            icon={
              expanded ? <FullscreenExitOutlined /> : <FullscreenOutlined />
            }
            onClick={() => setExpanded(!expanded)}
          >
            {expanded
              ? intl.formatMessage({
                  id: 'pages.runtime.alerts.detail.collapse',
                  defaultMessage: '收起详情',
                })
              : intl.formatMessage({
                  id: 'pages.runtime.alerts.detail.expand',
                  defaultMessage: '展开完整详情',
                })}
          </Button>
        </Space>
      }
      footer={
        <Flex justify="space-between" align="center" gap={16} wrap>
          <Typography.Text type="secondary">
            {alert
              ? intl.formatMessage(
                  {
                    id: 'pages.runtime.alerts.detail.alertId',
                    defaultMessage: '告警 {id}',
                  },
                  { id: alert.alert_id },
                )
              : ''}
            {evidence ? ` · ${evidence.label}` : ''}
          </Typography.Text>
          <Space wrap>
            <Button onClick={onClose}>
              {intl.formatMessage({
                id: 'pages.runtime.alerts.detail.backToList',
                defaultMessage: '返回列表',
              })}
            </Button>
            {canTriage ? (
              <Button
                type={needsReview ? 'default' : 'primary'}
                onClick={() => setDispositionOpen(true)}
              >
                {intl.formatMessage({
                  id: 'pages.runtime.alerts.detail.recordDisposition',
                  defaultMessage: '记录处置结论',
                })}
              </Button>
            ) : null}
            {needsReview ? (
              <Button
                type="primary"
                loading={evidenceState.traceLoading}
                onClick={review}
              >
                {intl.formatMessage({
                  id: 'pages.runtime.alerts.detail.reviewExecution',
                  defaultMessage: '核查执行结果',
                })}
              </Button>
            ) : null}
          </Space>
        </Flex>
      }
      onClose={onClose}
    >
      {alert ? (
        <Tabs
          activeKey={activeTab}
          onChange={setActiveTab}
          items={[
            {
              key: 'overview',
              label: intl.formatMessage({
                id: 'pages.runtime.alerts.detail.tabOverview',
                defaultMessage: '概览',
              }),
              children: (
                <Flex vertical gap={16}>
                  <AlertOverview
                    key={alert.alert_id}
                    alert={alert}
                    title={title}
                    endpoint={endpointHostname || endpointId}
                    canReadJudgment={canReadJudgment}
                    canRunJudgment={canRunJudgment}
                    evidenceState={evidenceState}
                    onReview={review}
                    onOpenEvidence={() => setActiveTab('evidence')}
                    onRunJudgment={startJudgment}
                  />
                  <AlertEventChain
                    key={`${alert.alert_id}-chain`}
                    alert={alert}
                    evidenceState={evidenceState}
                    canReadJudgment={canReadJudgment}
                    sessionHref={sessionHref}
                    compact
                  />
                </Flex>
              ),
            },
            {
              key: 'evidence',
              label: intl.formatMessage({
                id: 'pages.runtime.alerts.detail.tabEvidence',
                defaultMessage: '证据与上下文',
              }),
              children: (
                <AlertEvidenceContext
                  key={alert.alert_id}
                  alert={alert}
                  canReadJudgment={canReadJudgment}
                  canRunJudgment={canRunJudgment}
                  canTriage={canTriage}
                  evidenceState={evidenceState}
                  sessionHref={sessionHref}
                  toolUseId={evidence?.toolUseId}
                  judgmentRunNonce={judgmentRunNonce}
                  onReview={review}
                />
              ),
            },
            {
              key: 'disposition',
              label: intl.formatMessage({
                id: 'pages.runtime.alerts.detail.tabDisposition',
                defaultMessage: '处置记录',
              }),
              children: (
                <AlertDispositionRecord
                  key={alert.alert_id}
                  alert={alert}
                  canTriage={canTriage}
                  canReadJudgment={canReadJudgment}
                  onRecord={() => setDispositionOpen(true)}
                />
              ),
            },
          ]}
        />
      ) : null}

      <AlertDispositionModal
        open={dispositionOpen}
        alert={alert}
        canTriage={canTriage}
        canReadJudgment={canReadJudgment}
        onCancel={() => setDispositionOpen(false)}
        onSaved={(updated) => {
          setDispositionOpen(false);
          onUpdated(updated);
        }}
      />
    </Drawer>
  );
}
