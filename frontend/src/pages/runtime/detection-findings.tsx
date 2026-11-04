import { ReloadOutlined } from '@ant-design/icons';
import {
  Alert,
  App,
  Button,
  Card,
  Empty,
  Flex,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  listDetectionFindings,
  triageDetectionFinding,
  type RuntimeDetectionFinding,
} from '@/services/axivow/detection';
import { formatAlertTime } from '@/pages/runtime/alerts/model';

type Props = {
  sessionId?: string;
  canRead?: boolean;
  canTriage?: boolean;
  title?: string;
  maxRows?: number;
};

const verdictLabels: Record<string, { label: string; color: string }> = {
  malicious: { label: '恶意', color: 'red' },
  suspicious: { label: '可疑', color: 'orange' },
  benign: { label: '未见风险', color: 'green' },
  undetermined: { label: '无法确定', color: 'default' },
};

const statusLabels: Record<string, { label: string; color: string }> = {
  open: { label: '待复核', color: 'blue' },
  needs_review: { label: '需人工复核', color: 'gold' },
  confirmed: { label: '已确认', color: 'red' },
  false_positive: { label: '误报', color: 'default' },
  insufficient_context: { label: '覆盖不足', color: 'purple' },
  conflict: { label: '结论冲突', color: 'volcano' },
};

const coverageLabels: Record<string, string> = {
  complete: '完整',
  partial: '部分缺失',
  not_collected: '未采集',
  not_supported: '产品不支持',
};

function evidenceCount(finding: RuntimeDetectionFinding) {
  return finding.evidence?.length ?? 0;
}

export default function DetectionFindings({
  sessionId,
  canRead = true,
  canTriage = false,
  title = 'AI 语义检测结论',
  maxRows,
}: Props) {
  const { message } = App.useApp();
  const [items, setItems] = useState<RuntimeDetectionFinding[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string>();

  const load = useCallback(async () => {
    if (!sessionId || !canRead) {
      setItems([]);
      return;
    }
    setLoading(true);
    setError(undefined);
    try {
      const result = await listDetectionFindings({
        session_id: sessionId,
        limit: 200,
      });
      setItems(result.findings ?? []);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '读取检测结论失败');
    } finally {
      setLoading(false);
    }
  }, [sessionId, canRead]);

  useEffect(() => {
    void load();
  }, [load]);

  const data = useMemo(
    () => (maxRows ? items.slice(0, maxRows) : items),
    [items, maxRows],
  );

  const triage = async (
    finding: RuntimeDetectionFinding,
    status: 'confirmed' | 'false_positive',
  ) => {
    try {
      const updated = await triageDetectionFinding(finding.detection_id, status);
      setItems((current) =>
        current.map((item) =>
          item.detection_id === updated.detection_id ? updated : item,
        ),
      );
      message.success(status === 'confirmed' ? '已标记确认' : '已标记误报');
    } catch (cause) {
      message.error(cause instanceof Error ? cause.message : '处置失败');
    }
  };

  if (!canRead) {
    return null;
  }

  if (!sessionId) {
    return (
      <Card title={title} size="small">
        <Empty description="当前范围没有可用的运行时会话 ID" />
      </Card>
    );
  }

  return (
    <Card
      title={title}
      size="small"
      extra={
        <Button icon={<ReloadOutlined />} size="small" onClick={() => void load()}>
          刷新
        </Button>
      }
    >
      {error ? (
        <Alert type="error" showIcon title={error} style={{ marginBottom: 12 }} />
      ) : null}
      <Table<RuntimeDetectionFinding>
        rowKey="detection_id"
        size="small"
        loading={loading}
        dataSource={data}
        pagination={false}
        locale={{ emptyText: <Empty description="尚无家族级检测结论" /> }}
        expandable={{
          expandedRowRender: (finding) => (
            <Flex vertical gap="small">
              {finding.summary ? (
                <Typography.Paragraph style={{ marginBottom: 0 }}>
                  {finding.summary}
                </Typography.Paragraph>
              ) : null}
              {finding.rationale ? (
                <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>
                  {finding.rationale}
                </Typography.Paragraph>
              ) : null}
              <Space wrap>
                <Tag>覆盖：{coverageLabels[finding.coverage?.state ?? ''] ?? finding.coverage?.state ?? '未知'}</Tag>
                <Tag>置信度：{Math.round((finding.confidence ?? 0) * 100)}%</Tag>
                <Tag>版本：{finding.version}</Tag>
              </Space>
              {finding.coverage?.missing?.length ? (
                <Typography.Text type="warning">
                  缺失字段：{finding.coverage.missing.join('、')}
                </Typography.Text>
              ) : null}
              {finding.evidence?.length ? (
                <div>
                  <Typography.Text strong>原始证据</Typography.Text>
                  <ul>
                    {finding.evidence.map((item) => (
                      <li key={`${item.event_id}-${item.quote}`}>
                        <Typography.Text code>{item.event_id}</Typography.Text>{' '}
                        <Typography.Text>{item.quote}</Typography.Text>{' '}
                        <Tag>{item.integrity}</Tag>
                      </li>
                    ))}
                  </ul>
                </div>
              ) : (
                <Typography.Text type="secondary">没有可引用的原始证据</Typography.Text>
              )}
            </Flex>
          ),
        }}
        columns={[
          {
            title: '检测结论',
            dataIndex: 'detection_name',
            render: (_, finding) => (
              <Flex vertical>
                <Typography.Text strong>
                  {finding.detection_name || finding.family_label || finding.family}
                </Typography.Text>
                <Typography.Text type="secondary">
                  {finding.family_label || finding.family}
                </Typography.Text>
              </Flex>
            ),
          },
          {
            title: '结论',
            dataIndex: 'verdict',
            width: 96,
            render: (value: string) => {
              const meta = verdictLabels[value] ?? { label: value, color: 'default' };
              return <Tag color={meta.color}>{meta.label}</Tag>;
            },
          },
          {
            title: '状态',
            dataIndex: 'status',
            width: 120,
            render: (value: string) => {
              const meta = statusLabels[value] ?? { label: value, color: 'default' };
              return <Tag color={meta.color}>{meta.label}</Tag>;
            },
          },
          {
            title: '风险',
            dataIndex: 'risk_score',
            width: 90,
            render: (value: number, finding) => (
              <Flex vertical>
                <Typography.Text strong>{value}</Typography.Text>
                <Typography.Text type="secondary">
                  {Math.round((finding.confidence ?? 0) * 100)}%
                </Typography.Text>
              </Flex>
            ),
          },
          {
            title: '证据',
            width: 70,
            render: (_, finding) => `${evidenceCount(finding)} 条`,
          },
          {
            title: '最近',
            dataIndex: 'last_seen',
            width: 160,
            render: (value: string) => formatAlertTime(value),
          },
          ...(canTriage
            ? [
                {
                  title: '处置',
                  width: 150,
                  render: (_: unknown, finding: RuntimeDetectionFinding) => (
                    <Space size={0}>
                      <Button
                        type="link"
                        size="small"
                        disabled={finding.status === 'confirmed'}
                        onClick={() => void triage(finding, 'confirmed')}
                      >
                        确认
                      </Button>
                      <Button
                        type="link"
                        size="small"
                        disabled={finding.status === 'false_positive'}
                        onClick={() => void triage(finding, 'false_positive')}
                      >
                        误报
                      </Button>
                    </Space>
                  ),
                },
              ]
            : []),
        ]}
      />
    </Card>
  );
}
