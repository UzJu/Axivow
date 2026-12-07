import {
  CheckCircleOutlined,
  ClockCircleOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Empty,
  Listy,
  Space,
  Tag,
  Typography,
} from 'antd';
import { useWorkbenchStyles } from './styles';
import type { Judgment, SessionDetail } from './types';
import {
  decisionActionLabel,
  formatDateTime,
  receiptColor,
  receiptLabel,
  SEVERITY_META,
  severityLabel,
} from './utils';

type Props = {
  detail: SessionDetail;
  onOpenJudgment: (judgment: Judgment) => void;
  onJumpToItem: (itemId: string) => void;
};

/** 安全研判：风险结论、关联行为、AI 建议动作与执行回执。 */
export default function JudgmentView({
  detail,
  onOpenJudgment,
  onJumpToItem,
}: Props) {
  const intl = useIntl();
  const { styles } = useWorkbenchStyles();
  const note = detail.judgmentNote ? (
    <Alert type="warning" showIcon title={detail.judgmentNote} />
  ) : null;

  if (!detail.judgments.length) {
    return (
      <div className={styles.detailBody}>
        {note}
        <Empty
          description={
            detail.judgmentNote
              ? intl.formatMessage({
                  id: 'pages.runtime.sessions.judgment.unavailable',
                  defaultMessage: '研判结果不可用，不能据此判断会话安全',
                })
              : intl.formatMessage({
                  id: 'pages.runtime.sessions.judgment.empty',
                  defaultMessage: '本会话没有产生安全研判',
                })
          }
        />
      </div>
    );
  }

  return (
    <div className={styles.detailBody}>
      {note}
      <Listy<Judgment>
        items={detail.judgments}
        rowKey="id"
        itemRender={(judgment) => (
          <div style={{ paddingBottom: 10 }}>
            <Card
              size="small"
              style={{ width: '100%' }}
              title={
                <Space size={6} wrap>
                  <SafetyCertificateOutlined />
                  {judgment.status === 'skipped_budget' ? (
                    <Tag>
                      {intl.formatMessage({
                        id: 'pages.runtime.sessions.judgment.notAnalyzed',
                        defaultMessage: '未分析',
                      })}
                    </Tag>
                  ) : judgment.status === 'failed' ? (
                    <Tag color="red">
                      {intl.formatMessage({
                        id: 'pages.runtime.sessions.judgment.failed',
                        defaultMessage: '研判失败',
                      })}
                    </Tag>
                  ) : judgment.status === 'undetermined' ||
                    judgment.verdict === 'undetermined' ? (
                    <Tag>
                      {intl.formatMessage({
                        id: 'pages.runtime.sessions.adapters.verdict.undetermined',
                        defaultMessage: '未定',
                      })}
                    </Tag>
                  ) : (
                    <Tag color={SEVERITY_META[judgment.severity].color}>
                      {severityLabel(judgment.severity)}
                    </Tag>
                  )}
                  {judgment.shadow ? (
                    <Tag color="purple">
                      {intl.formatMessage({
                        id: 'pages.runtime.sessions.judgment.shadow',
                        defaultMessage: '影子',
                      })}
                    </Tag>
                  ) : null}
                  <span>{judgment.title}</span>
                  <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                    {formatDateTime(judgment.observedAt)}
                  </Typography.Text>
                </Space>
              }
              extra={
                <Button size="small" onClick={() => onOpenJudgment(judgment)}>
                  {intl.formatMessage({
                    id: 'pages.runtime.sessions.judgment.viewEvidence',
                    defaultMessage: '查看证据',
                  })}
                </Button>
              }
            >
              <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                <Typography.Text>{judgment.summary}</Typography.Text>
                <Space size={6} wrap>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {intl.formatMessage({
                      id: 'pages.runtime.sessions.judgment.relatedBehavior',
                      defaultMessage: '关联行为',
                    })}
                  </Typography.Text>
                  {judgment.relatedItemIds.map((itemId) => (
                    <Button
                      key={itemId}
                      size="small"
                      type="link"
                      style={{ padding: 0, height: 20 }}
                      onClick={() => onJumpToItem(itemId)}
                    >
                      {intl.formatMessage({
                        id: 'pages.runtime.sessions.judgment.jumpToReplay',
                        defaultMessage: '定位到回放',
                      })}
                    </Button>
                  ))}
                </Space>
                <Space size={6} wrap>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {intl.formatMessage({
                      id: 'pages.runtime.sessions.judgment.referencedContext',
                      defaultMessage: '引用上下文',
                    })}
                  </Typography.Text>
                  {judgment.evidence.map((evidence) =>
                    evidence.itemId ? (
                      <Button
                        key={evidence.id}
                        size="small"
                        onClick={() => onJumpToItem(evidence.itemId as string)}
                      >
                        {evidence.label}
                      </Button>
                    ) : (
                      <Tag key={evidence.id}>{evidence.label}</Tag>
                    ),
                  )}
                </Space>
                <Space size={6} wrap>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {intl.formatMessage({
                      id: 'pages.runtime.sessions.judgment.suggestedAction',
                      defaultMessage: 'AI 建议动作',
                    })}
                  </Typography.Text>
                  {judgment.decision ? (
                    <>
                      <Tag
                        color={
                          judgment.decision.action === 'block'
                            ? 'red'
                            : 'orange'
                        }
                      >
                        {intl.formatMessage(
                          {
                            id: 'pages.runtime.sessions.judgment.suggestion',
                            defaultMessage: '建议{action} · {rule}',
                          },
                          {
                            action: decisionActionLabel(
                              judgment.decision.action,
                            ),
                            rule: judgment.decision.ruleId,
                          },
                        )}
                      </Tag>
                      {judgment.shadow ? (
                        <Tag color="purple">
                          {intl.formatMessage({
                            id: 'pages.runtime.sessions.judgment.shadowOnly',
                            defaultMessage: '影子模式，不执行',
                          })}
                        </Tag>
                      ) : null}
                    </>
                  ) : (
                    <Tag>
                      {judgment.shadow
                        ? intl.formatMessage({
                            id: 'pages.runtime.sessions.judgment.shadowNoAction',
                            defaultMessage: '影子模式不产生执行动作',
                          })
                        : intl.formatMessage({
                            id: 'pages.runtime.sessions.judgment.noAction',
                            defaultMessage: '未下发执行动作',
                          })}
                    </Tag>
                  )}
                  {judgment.receipt?.state === 'confirmed' ? (
                    <Tag color="green" icon={<CheckCircleOutlined />}>
                      {intl.formatMessage({
                        id: 'pages.runtime.sessions.judgment.hasReceipt',
                        defaultMessage: '有执行回执',
                      })}
                    </Tag>
                  ) : judgment.receipt?.state === 'pending' ? (
                    <Tag color="orange" icon={<ClockCircleOutlined />}>
                      {intl.formatMessage({
                        id: 'pages.runtime.sessions.judgment.receiptPending',
                        defaultMessage: '已下发 · 结果待确认',
                      })}
                    </Tag>
                  ) : judgment.receipt ? (
                    <Tag color={receiptColor(judgment.receipt.state)}>
                      {receiptLabel(judgment.receipt)}
                    </Tag>
                  ) : judgment.decision && !judgment.shadow ? (
                    <Tag>
                      {intl.formatMessage({
                        id: 'pages.runtime.sessions.judgment.receiptMissing',
                        defaultMessage: '执行回执未上报',
                      })}
                    </Tag>
                  ) : null}
                </Space>
                {judgment.receipt ? (
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {intl.formatMessage(
                      {
                        id: 'pages.runtime.sessions.judgment.receiptDetail',
                        defaultMessage: '回执：{detail}',
                      },
                      { detail: judgment.receipt.detail },
                    )}
                  </Typography.Text>
                ) : null}
              </Space>
            </Card>
          </div>
        )}
      />
    </div>
  );
}
