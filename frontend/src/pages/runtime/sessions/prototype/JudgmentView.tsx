import {
  CheckCircleOutlined,
  ClockCircleOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import { Button, Card, Empty, Listy, Space, Tag, Typography } from 'antd';
import { useWorkbenchStyles } from './styles';
import type { Judgment, SessionDetail } from './types';
import {
  decisionActionLabel,
  formatDateTime,
  receiptColor,
  receiptLabel,
  SEVERITY_META,
} from './utils';

type Props = {
  detail: SessionDetail;
  onOpenJudgment: (judgment: Judgment) => void;
  onJumpToItem: (itemId: string) => void;
};

/** 安全研判：风险结论、关联行为、系统处置与执行回执。 */
export default function JudgmentView({
  detail,
  onOpenJudgment,
  onJumpToItem,
}: Props) {
  const { styles } = useWorkbenchStyles();

  if (!detail.judgments.length) {
    return (
      <div className={styles.detailBody}>
        <Empty description="本会话没有产生安全研判" />
      </div>
    );
  }

  return (
    <div className={styles.detailBody}>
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
                  <Tag color={SEVERITY_META[judgment.severity].color}>
                    {SEVERITY_META[judgment.severity].label}
                  </Tag>
                  <span>{judgment.title}</span>
                  <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                    {formatDateTime(judgment.observedAt)}
                  </Typography.Text>
                </Space>
              }
              extra={
                <Button size="small" onClick={() => onOpenJudgment(judgment)}>
                  查看证据
                </Button>
              }
            >
              <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                <Typography.Text>{judgment.summary}</Typography.Text>
                <Space size={6} wrap>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    关联行为
                  </Typography.Text>
                  {judgment.relatedItemIds.map((itemId) => (
                    <Button
                      key={itemId}
                      size="small"
                      type="link"
                      style={{ padding: 0, height: 20 }}
                      onClick={() => onJumpToItem(itemId)}
                    >
                      定位到回放
                    </Button>
                  ))}
                </Space>
                <Space size={6} wrap>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    引用上下文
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
                    系统处置
                  </Typography.Text>
                  {judgment.decision ? (
                    <Tag
                      color={
                        judgment.decision.action === 'block' ? 'red' : 'orange'
                      }
                    >
                      {decisionActionLabel(judgment.decision.action)} ·{' '}
                      {judgment.decision.ruleId}
                    </Tag>
                  ) : (
                    <Tag>无</Tag>
                  )}
                  {judgment.receipt?.state === 'confirmed' ? (
                    <Tag color="green" icon={<CheckCircleOutlined />}>
                      有执行回执
                    </Tag>
                  ) : judgment.receipt?.state === 'pending' ? (
                    <Tag color="orange" icon={<ClockCircleOutlined />}>
                      已下发 · 结果待确认
                    </Tag>
                  ) : (
                    <Tag color={receiptColor(judgment.receipt?.state)}>
                      {receiptLabel(judgment.receipt)}
                    </Tag>
                  )}
                </Space>
                {judgment.receipt ? (
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    回执：{judgment.receipt.detail}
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
