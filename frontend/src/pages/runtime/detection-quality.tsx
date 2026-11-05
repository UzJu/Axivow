import { ReloadOutlined } from '@ant-design/icons';
import {
  Alert,
  Button,
  Card,
  Col,
  Empty,
  Input,
  Row,
  Select,
  Space,
  Statistic,
  Table,
  Tag,
  Typography,
} from 'antd';
import { useCallback, useEffect, useState } from 'react';
import {
  type DetectionCampaign,
  listDetectionCampaigns,
} from '@/services/axivow/detection';
import {
  type DetectionQualityArmGroup,
  type DetectionQualityBucket,
  type DetectionQualityFilteredReport,
  type DetectionQualityParams,
  getDetectionQualityByArm,
} from '@/services/axivow/detection-quality';
import type { DetectionRolloutArm } from '@/services/axivow/detection-rollouts';
import { ROLLOUT_ARM_OPTIONS } from './detection-rollout-model';

function percent(value: number) {
  return `${Math.round((Number.isFinite(value) ? value : 0) * 100)}%`;
}

function formatRatio(value: number | null | undefined) {
  if (value === null || value === undefined) return '—';
  return `${(value * 100).toFixed(1)}%`;
}

type QualityFilters = {
  days: number;
  arm?: DetectionRolloutArm;
  experiment: string;
  product: string;
};

const DEFAULT_FILTERS: QualityFilters = {
  days: 30,
  experiment: '',
  product: '',
};

/**
 * 检测质量与跨会话活动。按实验/arm/产品分组的数据全部来自 Backend；
 * precision 是人工复核口径，recall/FPR 在缺少标注样本时后端返回 null，
 * 控制台显示“—”而不是 0。前端不推断 family/arm 的检测语义。
 */
export default function DetectionQualityCard() {
  const [draft, setDraft] = useState<QualityFilters>(DEFAULT_FILTERS);
  const [applied, setApplied] = useState<QualityFilters>(DEFAULT_FILTERS);
  const [report, setReport] = useState<DetectionQualityFilteredReport>();
  const [campaigns, setCampaigns] = useState<DetectionCampaign[]>([]);
  const [error, setError] = useState<string>();
  const [loading, setLoading] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setError(undefined);
    try {
      const params: DetectionQualityParams = { days: applied.days };
      if (applied.arm) params.arm = applied.arm;
      if (applied.experiment) params.experiment = applied.experiment;
      if (applied.product) params.product = applied.product;
      const [quality, campaignResult] = await Promise.all([
        getDetectionQualityByArm(params),
        listDetectionCampaigns(20),
      ]);
      setReport(quality);
      setCampaigns(campaignResult.campaigns ?? []);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '读取检测质量失败');
    } finally {
      setLoading(false);
    }
  }, [applied]);

  useEffect(() => {
    void load();
  }, [load]);

  const familyRows = (report?.by_family ?? []).filter((item) => item.family);
  const groupRows = report?.groups ?? [];
  const filtered = Boolean(
    applied.arm || applied.experiment || applied.product,
  );

  const applyFilters = () => {
    setApplied({
      days: draft.days,
      arm: draft.arm,
      experiment: draft.experiment.trim(),
      product: draft.product.trim(),
    });
  };

  const resetFilters = () => {
    setDraft(DEFAULT_FILTERS);
    setApplied(DEFAULT_FILTERS);
  };

  return (
    <Card
      size="small"
      title="检测质量与跨会话活动"
      extra={
        <Button
          icon={<ReloadOutlined />}
          size="small"
          onClick={() => void load()}
        >
          刷新
        </Button>
      }
    >
      {error ? (
        <Alert
          type="error"
          showIcon
          title={error}
          style={{ marginBottom: 12 }}
        />
      ) : null}
      <Space wrap size="middle" style={{ marginBottom: 16 }}>
        <span>
          时间范围{' '}
          <Select
            size="small"
            style={{ width: 110 }}
            value={draft.days}
            onChange={(days) => setDraft((value) => ({ ...value, days }))}
            options={[
              { value: 7, label: '近 7 天' },
              { value: 30, label: '近 30 天' },
              { value: 90, label: '近 90 天' },
              { value: 365, label: '近 365 天' },
            ]}
          />
        </span>
        <Select
          size="small"
          allowClear
          style={{ width: 320 }}
          placeholder="按 arm 过滤"
          value={draft.arm}
          onChange={(arm?: DetectionRolloutArm) =>
            setDraft((value) => ({ ...value, arm }))
          }
          options={ROLLOUT_ARM_OPTIONS}
        />
        <Input
          size="small"
          allowClear
          style={{ width: 200 }}
          placeholder="experiment_id"
          value={draft.experiment}
          onChange={(event) =>
            setDraft((value) => ({
              ...value,
              experiment: event.target.value,
            }))
          }
        />
        <Input
          size="small"
          allowClear
          style={{ width: 160 }}
          placeholder="agent product，如 claude-code"
          value={draft.product}
          onChange={(event) =>
            setDraft((value) => ({ ...value, product: event.target.value }))
          }
        />
        <Button size="small" type="primary" onClick={applyFilters}>
          查询
        </Button>
        <Button size="small" onClick={resetFilters}>
          重置
        </Button>
        {filtered ? <Tag color="blue">已按实验维度过滤</Tag> : null}
      </Space>
      <Row gutter={[16, 16]}>
        <Col xs={12} md={4}>
          <Statistic
            title="结论数"
            value={report?.total ?? 0}
            loading={loading}
          />
        </Col>
        <Col xs={12} md={4}>
          <Statistic
            title="正向结论"
            value={report?.positive ?? 0}
            loading={loading}
          />
        </Col>
        <Col xs={12} md={4}>
          <Statistic
            title="已确认"
            value={report?.confirmed ?? 0}
            loading={loading}
          />
        </Col>
        <Col xs={12} md={4}>
          <Statistic
            title="误报"
            value={report?.false_positive ?? 0}
            loading={loading}
          />
        </Col>
        <Col xs={12} md={4}>
          <Statistic
            title="告警数"
            value={report?.alerts ?? 0}
            loading={loading}
          />
        </Col>
        <Col xs={12} md={4}>
          <Statistic
            title="需复核"
            value={report?.needs_review ?? 0}
            loading={loading}
          />
        </Col>
      </Row>

      <Typography.Title level={5} style={{ marginTop: 20 }}>
        按实验 / arm / 产品
      </Typography.Title>
      <Table<DetectionQualityArmGroup>
        size="small"
        rowKey={(row) =>
          `${row.experiment_id}-${row.arm}-${row.agent_product ?? ''}`
        }
        loading={loading}
        dataSource={groupRows}
        pagination={false}
        scroll={{ x: 1200 }}
        locale={{
          emptyText: <Empty description="当前过滤条件下没有实验数据" />,
        }}
        columns={[
          {
            title: '实验',
            dataIndex: 'experiment_id',
            render: (value: string) => value || '（非实验）',
          },
          {
            title: 'Arm',
            dataIndex: 'arm',
            width: 140,
            render: (value: string) => <Tag>{value || '—'}</Tag>,
          },
          {
            title: '产品',
            dataIndex: 'agent_product',
            width: 130,
            render: (value?: string) => value || '—',
          },
          { title: '结论', dataIndex: 'findings', width: 80 },
          { title: '正向', dataIndex: 'positive', width: 80 },
          { title: '确认', dataIndex: 'confirmed', width: 80 },
          { title: '误报', dataIndex: 'false_positive', width: 80 },
          {
            title: 'Precision',
            dataIndex: 'precision',
            width: 100,
            render: (value: number | null) => formatRatio(value),
          },
          {
            title: 'Recall',
            dataIndex: 'recall',
            width: 90,
            render: (value: number | null) => (
              <span title="需要标注的正样本缺失数据；后端未提供时显示 —">
                {formatRatio(value)}
              </span>
            ),
          },
          {
            title: 'FPR',
            dataIndex: 'false_positive_rate',
            width: 90,
            render: (value: number | null) => (
              <span title="需要标注的负样本数据；后端未提供时显示 —">
                {formatRatio(value)}
              </span>
            ),
          },
          {
            title: 'Coverage',
            dataIndex: 'coverage',
            width: 100,
            render: (value: number | null) => formatRatio(value),
          },
          {
            title: '告警',
            dataIndex: 'alerts',
            width: 140,
            render: (value: number, row) => (
              <Space size={4}>
                <span>{value}</span>
                {row.arm === 'control_no_alert' && value > 0 ? (
                  <Tag color="red">对照组异常</Tag>
                ) : null}
              </Space>
            ),
          },
          {
            title: '告警率',
            dataIndex: 'alert_rate',
            width: 90,
            render: (value: number | null) => formatRatio(value),
          },
        ]}
      />
      {report?.metric_notes?.length ? (
        <Typography.Paragraph
          type="secondary"
          style={{ marginTop: 8, marginBottom: 0, fontSize: 12 }}
        >
          指标口径：{report.metric_notes.join('；')}
        </Typography.Paragraph>
      ) : null}

      {familyRows.length > 0 ? (
        <>
          <Typography.Title level={5} style={{ marginTop: 20 }}>
            按家族（未过滤口径）
          </Typography.Title>
          <Table<DetectionQualityBucket>
            rowKey={(row) => `${row.family}-${row.verdict}-${row.status}`}
            size="small"
            loading={loading}
            dataSource={familyRows}
            pagination={false}
            columns={[
              {
                title: '家族',
                dataIndex: 'family_label',
                render: (_, row) => (
                  <span>
                    {row.family_label || row.family} <Tag>{row.verdict}</Tag>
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
        </>
      ) : null}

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
