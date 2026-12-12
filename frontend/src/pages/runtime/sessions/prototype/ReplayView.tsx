import {
  ArrowRightOutlined,
  CheckCircleOutlined,
  ClockCircleOutlined,
  CodeOutlined,
  EllipsisOutlined,
  RobotOutlined,
  SafetyCertificateOutlined,
  StopOutlined,
  TeamOutlined,
  ToolOutlined,
  UserOutlined,
} from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Button,
  Collapse,
  Empty,
  Flex,
  Space,
  Tag,
  Timeline,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';
import { useWorkbenchStyles } from './styles';
import type { ReplayItem, ReplayTurn, SessionDetail } from './types';
import {
  decisionActionLabel,
  formatTime,
  receiptLabel,
  SEVERITY_META,
  severityLabel,
} from './utils';

type Props = {
  detail: SessionDetail;
  focusItemId?: string;
  onOpenItem: (item: ReplayItem, turnIndex: number) => void;
  onJumpToItem: (itemId: string) => void;
  onOpenCoverage: () => void;
};

function iconOf(item: ReplayItem) {
  switch (item.kind) {
    case 'user':
      return <UserOutlined />;
    case 'assistant':
      return <RobotOutlined />;
    case 'tool':
      return item.title.includes('shell') ? <CodeOutlined /> : <ToolOutlined />;
    case 'subagent':
      return <TeamOutlined />;
    case 'judgment':
      return <SafetyCertificateOutlined />;
    case 'policy':
      return <StopOutlined />;
    case 'receipt':
      return item.status === 'pending' ? (
        <ClockCircleOutlined />
      ) : (
        <CheckCircleOutlined />
      );
    default:
      return <EllipsisOutlined />;
  }
}

function dotColor(item: ReplayItem) {
  if (item.status === 'blocked') return 'red';
  if (item.kind === 'judgment') return 'orange';
  if (item.kind === 'policy') return 'red';
  if (item.kind === 'user') return 'blue';
  if (item.kind === 'receipt')
    return item.status === 'pending' ? 'orange' : 'green';
  return 'gray';
}

function DecisionFlow({ item }: { item: ReplayItem }) {
  const intl = useIntl();
  const { styles } = useWorkbenchStyles();
  if (!item.decision) return null;
  const action = item.decision.action;
  const receipt = item.receipt;
  return (
    <div className={styles.flow}>
      <span className={styles.flowStep}>
        {item.judgmentId
          ? intl.formatMessage({
              id: 'pages.runtime.sessions.replay.aiDetectedRisk',
              defaultMessage: 'AI 识别到风险行为',
            })
          : intl.formatMessage({
              id: 'pages.runtime.sessions.replay.aiDetectedAnomaly',
              defaultMessage: 'AI 识别到异常',
            })}
      </span>
      <ArrowRightOutlined className={styles.flowArrow} />
      <span
        className={`${styles.flowStep} ${
          action === 'block' ? styles.flowStepBlocked : ''
        }`}
      >
        {intl.formatMessage(
          {
            id: 'pages.runtime.sessions.replay.systemAction',
            defaultMessage: '系统{action}',
          },
          { action: decisionActionLabel(action) },
        )}
      </span>
      <ArrowRightOutlined className={styles.flowArrow} />
      <span
        className={`${styles.flowStep} ${
          receipt?.state === 'confirmed'
            ? styles.flowStepOk
            : receipt?.state === 'pending'
              ? styles.flowStepPending
              : ''
        }`}
      >
        {receipt?.state === 'confirmed'
          ? intl.formatMessage({
              id: 'pages.runtime.sessions.replay.blockSucceeded',
              defaultMessage: '阻断成功',
            })
          : receipt?.state === 'pending'
            ? intl.formatMessage({
                id: 'pages.runtime.sessions.replay.blockPending',
                defaultMessage: '已下发阻断 · 结果待确认',
              })
            : receiptLabel(receipt)}
      </span>
    </div>
  );
}

function EvidenceLinks({
  item,
  onJumpToItem,
}: {
  item: ReplayItem;
  onJumpToItem: (itemId: string) => void;
}) {
  const intl = useIntl();
  const { styles } = useWorkbenchStyles();
  if (!item.evidence?.length) return null;
  return (
    <div className={styles.evidenceLinks}>
      <Typography.Text type="secondary" style={{ fontSize: 11 }}>
        {intl.formatMessage({
          id: 'pages.runtime.sessions.replay.referencedEvidence',
          defaultMessage: '引用证据',
        })}
      </Typography.Text>
      {item.evidence.map((evidence) =>
        evidence.itemId ? (
          <Button
            key={evidence.id}
            className={styles.evidenceLink}
            size="small"
            onClick={(event) => {
              event.stopPropagation();
              onJumpToItem(evidence.itemId as string);
            }}
          >
            {evidence.label}
          </Button>
        ) : (
          <Tag key={evidence.id}>{evidence.label}</Tag>
        ),
      )}
    </div>
  );
}

function ReplayNode({
  item,
  onOpen,
  onJumpToItem,
  highlight,
}: {
  item: ReplayItem;
  onOpen: () => void;
  onJumpToItem: (itemId: string) => void;
  highlight: boolean;
}) {
  const intl = useIntl();
  const { styles } = useWorkbenchStyles();
  const isJudgment = item.kind === 'judgment';
  const isBlocked =
    item.status === 'blocked' ||
    item.receipt?.state === 'pending' ||
    item.status === 'pending';
  const className = [
    styles.eventNode,
    isJudgment ? styles.judgmentCard : '',
    isBlocked ? styles.eventNodeBlocked : '',
    !isJudgment && item.decision?.action === 'alert'
      ? styles.eventNodeRisk
      : '',
    highlight ? styles.highlight : '',
  ]
    .filter(Boolean)
    .join(' ');

  return (
    <div className={className} id={`replay-item-${item.id}`}>
      <button type="button" className={styles.nodeButton} onClick={onOpen}>
        <div className={styles.nodeHead}>
          <span className={styles.nodeIcon}>{iconOf(item)}</span>
          <span>{item.title}</span>
          {item.judgmentId ? (
            <Tag color={isBlocked ? 'red' : 'orange'}>{item.judgmentId}</Tag>
          ) : null}
          <span className={styles.nodeTime}>{formatTime(item.at)}</span>
        </div>
        {item.summary ? (
          <div className={styles.nodeSummary}>{item.summary}</div>
        ) : null}
        {item.target ? (
          <div className={styles.nodeFoot}>
            <span className={styles.mono}>{item.target}</span>
          </div>
        ) : null}
        {item.decision ? <DecisionFlow item={item} /> : null}
        <div className={styles.nodeFoot}>
          {item.status === 'blocked' ||
          item.status === 'pending' ||
          item.status === 'ok' ||
          item.status === 'error' ? (
            <Tag
              color={
                item.status === 'blocked'
                  ? 'red'
                  : item.status === 'pending'
                    ? 'orange'
                    : item.status === 'ok'
                      ? 'green'
                      : 'default'
              }
            >
              {item.status === 'blocked'
                ? intl.formatMessage({
                    id: 'pages.runtime.sessions.replay.status.blocked',
                    defaultMessage: '已阻断',
                  })
                : item.status === 'pending'
                  ? intl.formatMessage({
                      id: 'pages.runtime.sessions.replay.status.pending',
                      defaultMessage: '待回执',
                    })
                  : item.status === 'ok'
                    ? intl.formatMessage({
                        id: 'pages.runtime.sessions.replay.status.ok',
                        defaultMessage: '完成',
                      })
                    : intl.formatMessage({
                        id: 'pages.runtime.sessions.replay.status.error',
                        defaultMessage: '失败',
                      })}
            </Tag>
          ) : null}
          <span>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.replay.clickForDetails',
              defaultMessage: '点击查看参数与原始事件',
            })}
          </span>
        </div>
      </button>
      <EvidenceLinks item={item} onJumpToItem={onJumpToItem} />
    </div>
  );
}

function TurnLabel({
  turn,
  blockedCount,
}: {
  turn: ReplayTurn;
  blockedCount: number;
}) {
  const intl = useIntl();
  const { styles } = useWorkbenchStyles();
  return (
    <div className={styles.turnHeader}>
      <strong>
        {intl.formatMessage(
          {
            id: 'pages.runtime.sessions.replay.turn',
            defaultMessage: '第 {index} 轮',
          },
          { index: turn.index },
        )}
      </strong>
      <span className={styles.turnPrompt}>{turn.prompt}</span>
      <span className={styles.turnMeta}>
        {formatTime(turn.startedAt)} – {formatTime(turn.endedAt)}
      </span>
      {turn.riskLevel ? (
        <Tag color={SEVERITY_META[turn.riskLevel].color}>
          {severityLabel(turn.riskLevel)}
        </Tag>
      ) : null}
      {blockedCount > 0 ? (
        <Tag color="red">
          {intl.formatMessage(
            {
              id: 'pages.runtime.sessions.replay.blockedTimes',
              defaultMessage: '{count} 次阻断',
            },
            { count: blockedCount },
          )}
        </Tag>
      ) : null}
      <Tag>
        {intl.formatMessage(
          {
            id: 'pages.runtime.sessions.replay.behaviorCount',
            defaultMessage: '{count} 个行为',
          },
          { count: turn.items.length },
        )}
      </Tag>
    </div>
  );
}

/** 会话回放：按轮次组织用户输入、Agent 行为、AI 研判与执行回执。 */
export default function ReplayView({
  detail,
  focusItemId,
  onOpenItem,
  onJumpToItem,
  onOpenCoverage,
}: Props) {
  const intl = useIntl();
  const { styles } = useWorkbenchStyles();
  const [openTurns, setOpenTurns] = useState<string[]>([]);
  const [highlight, setHighlight] = useState<string | undefined>();

  useEffect(() => {
    setOpenTurns(detail.turns.slice(0, 2).map((turn) => turn.id));
    setHighlight(undefined);
  }, [detail.session.id, detail.turns]);

  useEffect(() => {
    if (!focusItemId) return;
    const turn = detail.turns.find((candidate) =>
      candidate.items.some((item) => item.id === focusItemId),
    );
    if (turn) {
      setOpenTurns((keys) =>
        keys.includes(turn.id) ? keys : [...keys, turn.id],
      );
    }
    setHighlight(focusItemId);
    const scrollTimer = window.setTimeout(() => {
      document
        .getElementById(`replay-item-${focusItemId}`)
        ?.scrollIntoView({ behavior: 'smooth', block: 'center' });
    }, 180);
    const clearTimer = window.setTimeout(() => setHighlight(undefined), 2600);
    return () => {
      window.clearTimeout(scrollTimer);
      window.clearTimeout(clearTimer);
    };
  }, [focusItemId, detail.turns]);

  const collapseItems = detail.turns.map((turn) => {
    const telemetry = turn.items.filter((item) => item.kind === 'telemetry');
    const main = turn.items.filter((item) => item.kind !== 'telemetry');
    const blockedCount = turn.items.filter(
      (item) => item.status === 'blocked' || item.status === 'pending',
    ).length;
    return {
      key: turn.id,
      label: <TurnLabel turn={turn} blockedCount={blockedCount} />,
      children: (
        <Space orientation="vertical" size={8} style={{ width: '100%' }}>
          <Timeline
            items={main.map((item) => ({
              key: item.id,
              color: dotColor(item),
              content: (
                <ReplayNode
                  item={item}
                  onOpen={() => onOpenItem(item, turn.index)}
                  onJumpToItem={onJumpToItem}
                  highlight={highlight === item.id}
                />
              ),
              title: (
                <span
                  style={{ fontSize: 11, fontVariantNumeric: 'tabular-nums' }}
                >
                  {formatTime(item.at)}
                </span>
              ),
            }))}
          />
          {telemetry.length ? (
            <Collapse
              ghost
              size="small"
              className={styles.telemetryCollapse}
              items={[
                {
                  key: `${turn.id}-telemetry`,
                  label: intl.formatMessage(
                    {
                      id: 'pages.runtime.sessions.replay.telemetryGroup',
                      defaultMessage: '一般遥测事件 · {count} 条',
                    },
                    { count: telemetry.length },
                  ),
                  children: (
                    <Space
                      orientation="vertical"
                      size={4}
                      style={{ width: '100%' }}
                    >
                      {telemetry.map((item) => (
                        <button
                          key={item.id}
                          type="button"
                          className={styles.eventNode}
                          onClick={() => onOpenItem(item, turn.index)}
                          style={{ padding: '5px 8px' }}
                        >
                          <div className={styles.nodeHead}>
                            <span className={styles.nodeIcon}>
                              <EllipsisOutlined />
                            </span>
                            <span>{item.title}</span>
                            <span className={styles.nodeTime}>
                              {formatTime(item.at)}
                            </span>
                          </div>
                          {item.summary ? (
                            <div className={styles.nodeSummary}>
                              {item.summary}
                            </div>
                          ) : null}
                        </button>
                      ))}
                    </Space>
                  ),
                },
              ]}
            />
          ) : null}
        </Space>
      ),
    };
  });

  return (
    <div className={styles.detailBody}>
      {detail.collectionNote ? (
        <Flex align="center" gap={8} wrap>
          <Typography.Text type="secondary">
            {detail.collectionNote}
          </Typography.Text>
          <Button size="small" type="link" onClick={onOpenCoverage}>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.replay.viewCoverage',
              defaultMessage: '查看采集详情',
            })}
          </Button>
        </Flex>
      ) : null}

      {collapseItems.length ? (
        <Collapse
          activeKey={openTurns}
          onChange={(keys) => setOpenTurns(keys as string[])}
          items={collapseItems}
        />
      ) : (
        <Empty
          description={intl.formatMessage({
            id: 'pages.runtime.sessions.replay.noTurns',
            defaultMessage: '没有可回放的轮次',
          })}
        />
      )}
    </div>
  );
}
