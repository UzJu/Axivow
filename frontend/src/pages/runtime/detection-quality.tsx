import { ReloadOutlined } from '@ant-design/icons';
import {
  Alert,
  Button,
  Card,
  Col,
  Empty,
  Row,
  Statistic,
  Table,
  Tag,
  Typography,
} from 'antd';
import { useCallback, useEffect, useState } from 'react';
import {
  getDetectionQuality,
  listDetectionCampaigns,
  type DetectionCampaign,
  type DetectionQualityBucket,
  type DetectionQualityReport,
} from '@/services/axivow/detection';

function percent(value: number) {
  return `${Math.round((Number.isFinite(value) ? value : 0) * 100)}%`;
}

export default function DetectionQualityCard() {
  const [report, setReport] = useState<DetectionQualityReport>();
  const [campaigns, setCampaigns] = useState<DetectionCampaign[]>([]);
  const [error, setError] = useState<string>();
  const [loading, setLoading] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setError(undefined);
    try {
      const [quality, campaignResult] = await Promise.all([
        getDetectionQuality(30),
        listDetectionCampaigns(20),
      ]);
      setReport(quality);
      setCampaigns(campaignResult.campaigns ?? []);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '读取检测质量失败');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const familyRows = (report?.by_family ?? []).filter(
    (item) => item.family,
  );

  return (
    <Card
      title="检测质量与跨会话活动"
      size="small"
      extra={
        <Button icon={<ReloadOutlined />} size="small" onClick={() => void load()}>
          刷新
        </Button>
      }
    >
      {error ? <Alert type="error" showIcon title={error} style={{ marginBottom: 12 }} /> : null}
      <Row gutter={[16, 16]}>
        <Col xs={12} md={6}><Statistic title="近 30 天结论" value={report?.total ?? 0} loading={loading} /></Col>
        <Col xs={12} md={6}><Statistic title="正向结论" value={report?.positive ?? 0} loading={loading} /></Col>
        <Col xs={12} md={6}><Statistic title="需复核" value={report?.needs_review ?? 0} loading={loading} /></Col>
        <Col xs={12} md={6}><Statistic title="覆盖不足" value={report?.insufficient_context ?? 0} loading={loading} /></Col>
      </Row>
      <Table<DetectionQualityBucket>
        style={{ marginTop: 16 }}
        rowKey={(row) => `${row.family}-${row.verdict}-${row.status}`}
        size="small"
        loading={loading}
        dataSource={familyRows}
        pagination={false}
        locale={{ emptyText: <Empty description="尚无检测结论" /> }}
        columns={[
          {
            title: '家族',
            dataIndex: 'family_label',
            render: (_, row) => (
              <span>
                {row.family_label || row.family}{' '}
                <Tag>{row.verdict}</Tag>
              </span>
            ),
          },
          { title: '状态', dataIndex: 'status' },
          { title: '数量', dataIndex: 'count', width: 80 },
          {
            title: '平均风险',
            dataIndex: 'avg_risk_score',
            width: 100,
            render: (value: number) => Math.round(value ?? 0),
          },
          {
            title: '平均置信',
            dataIndex: 'avg_confidence',
            width: 100,
            render: (value: number) => percent(value ?? 0),
          },
        ]}
      />
      <Typography.Title level={5} style={{ marginTop: 20 }}>
        跨会话活动
      </Typography.Title>
      {campaigns.length === 0 ? (
        <Typography.Text type="secondary">尚未形成跨会话关联</Typography.Text>
      ) : (
        <Table<DetectionCampaign>
          rowKey="campaign_id"
          size="small"
          dataSource={campaigns}
          pagination={false}
          columns={[
            { title: '家族', dataIndex: 'family_label' },
            { title: '实体', dataIndex: 'dedup_key' },
            { title: '会话数', dataIndex: 'session_count', width: 90 },
            { title: '结论数', dataIndex: 'finding_count', width: 90 },
            { title: '风险', dataIndex: 'risk_score', width: 80 },
          ]}
        />
      )}
    </Card>
  );
}
