import {
  ExperimentOutlined,
  ReloadOutlined,
  WarningFilled,
} from '@ant-design/icons';
import {
  Alert,
  Button,
  Col,
  Flex,
  Input,
  Row,
  Segmented,
  Select,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
  theme,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  EmptyState,
  MetricCard,
  SectionCard,
  StatusTag,
} from '@/components/SecurityPage';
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
  if (value === null || value === undefined || !Number.isFinite(value)) {
    return '—';
  }
  return `${(value * 100).toFixed(1)}%`;
}

const DAY_OPTIONS = [
  { label: '7 天', value: 7 },
  { label: '30 天', value: 30 },
  { label: '90 天', value: 90 },
  { label: '365 天', value: 365 },
];

const ARM_ORDER = new Map(
  ROLLOUT_ARM_OPTIONS.map((option, index) => [option.value, index]),
);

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
  const { token } = theme.useToken();
  const [draft, setDraft] = useState<QualityFilters>(DEFAULT_FILTERS);
  const [applied, setApplied] = useState<QualityFilters>(DEFAULT_FILTERS);
  const [report, setReport] = useState<DetectionQualityFilteredReport>();
  const [campaigns, setCampaigns] = useState<DetectionCampaign[]>([]);
  const [error, setError] = useState<string>();
  const [campaignError, setCampaignError] = useState<string>();
  const [loading, setLoading] = useState(false);
  const requestSeq = useRef(0);

  const load = useCallback(async () => {
    const seq = ++requestSeq.current;
    setLoading(true);
    setError(undefined);
    setCampaignError(undefined);
    const params: DetectionQualityParams = { days: applied.days };
    if (applied.arm) params.arm = applied.arm;
    if (applied.experiment) params.experiment = applied.experiment;
    if (applied.product) params.product = applied.product;
    const [qualityResult, campaignResult] = await Promise.allSettled([
      getDetectionQualityByArm(params),
      listDetectionCampaigns(20),
    ]);
    if (seq !== requestSeq.current) return;
    if (qualityResult.status === 'fulfilled') {
      setReport(qualityResult.value);
    } else {
      setError(
        qualityResult.reason instanceof Error
          ? qualityResult.reason.message
          : '读取检测质量失败',
      );
    }
    if (campaignResult.status === 'fulfilled') {
      setCampaigns(campaignResult.value.campaigns ?? []);
    } else {
      setCampaignError(
        campaignResult.reason instanceof Error
          ? campaignResult.reason.message
          : '读取跨会话活动失败',
      );
    }
    setLoading(false);
  }, [applied]);

  useEffect(() => {
    void load();
  }, [load]);

  const familyRows = (report?.by_family ?? []).filter((item) => item.family);
  const groupRows = useMemo(() => report?.groups ?? [], [report]);
  const filtered = Boolean(
    applied.arm || applied.experiment || applied.product,
  );

  const orderedGroups = useMemo(() => {
    return [...groupRows].sort((a, b) => {
      const byExperiment = a.experiment_id.localeCompare(b.experiment_id);
      if (byExperiment !== 0) return byExperiment;
      const armDelta =
        (ARM_ORDER.get(a.arm as DetectionRolloutArm) ?? 99) -
        (ARM_ORDER.get(b.arm as DetectionRolloutArm) ?? 99);
      if (armDelta !== 0) return armDelta;
      return (a.agent_product ?? '').localeCompare(b.agent_product ?? '');
    });
  }, [groupRows]);

  const experimentSpans = useMemo(() => {
    const spans = new Map<string, { start: number; count: number }>();
    orderedGroups.forEach((row, index) => {
      const existing = spans.get(row.experiment_id);
      if (existing) {
        existing.count += 1;
      } else {
        spans.set(row.experiment_id, { start: index, count: 1 });
      }
    });
    return spans;
  }, [orderedGroups]);

  const findings = report?.total ?? 0;
  const confirmed = report?.confirmed ?? 0;
  const falsePositive = report?.false_positive ?? 0;
  const reviewed = confirmed + falsePositive;
  const precision = reviewed > 0 ? confirmed / reviewed : null;
  const insufficient = report?.insufficient_context ?? 0;
  const coverage = findings > 0 ? (findings - insufficient) / findings : null;
  const alerts = report?.alerts ?? 0;
  const alertRate = findings > 0 ? alerts / findings : null;

  const controlAlerts = groupRows.filter(
    (row) => row.arm === 'control_no_alert' && row.alerts > 0,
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

  const familyColumns: ColumnsType<DetectionQualityBucket> = [
    {
      title: '家族',
      dataIndex: 'family_label',
      width: 240,
      render: (_, row) => (
        <span>
          {row.family_label || row.family}
          {row.verdict ? (
            <Tag style={{ marginInlineStart: 6 }}>{row.verdict}</Tag>
          ) : null}
        </span>
      ),
    },
    ...(familyRows.some((row) => row.status)
      ? [{ title: '状态', dataIndex: 'status', width: 120 }]
      : []),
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
  ];

  return (
    <SectionCard
      title="检测质量与跨会话活动"
      subtitle="precision 为人工复核口径；recall/FPR 缺少标注样本时显示 —，不代表 0。"
      extra={
        <Button
          icon={<ReloadOutlined />}
          loading={loading}
          onClick={() => void load()}
        >
          刷新
        </Button>
      }
      loading={loading && !report && !error}
    >
      {error ? (
        <Alert
          type="error"
          showIcon
          title="读取检测质量失败"
          description={`${error}。当前展示的可能是旧数据，请重试。`}
          action={
            <Button size="small" onClick={() => void load()}>
              重试
            </Button>
          }
        />
      ) : null}

      <Flex
        wrap
        gap={12}
        align="center"
        role="group"
        aria-label="检测质量过滤条件"
      >
        <Space size={6}>
          <Typography.Text type="secondary">时间范围</Typography.Text>
          <Segmented
            size="small"
            value={draft.days}
            onChange={(value) =>
              setDraft((current) => ({ ...current, days: Number(value) }))
            }
            options={DAY_OPTIONS}
            aria-label="时间范围"
          />
        </Space>
        <Space size={6}>
          <Typography.Text type="secondary">arm</Typography.Text>
          <Select
            size="small"
            allowClear
            style={{ width: 260 }}
            placeholder="全部 arm"
            value={draft.arm}
            aria-label="按 arm 过滤"
            onChange={(arm?: DetectionRolloutArm) =>
              setDraft((current) => ({ ...current, arm }))
            }
            options={ROLLOUT_ARM_OPTIONS}
          />
        </Space>
        <Space size={6}>
          <Typography.Text type="secondary">实验</Typography.Text>
          <Input
            size="small"
            allowClear
            style={{ width: 190 }}
            placeholder="experiment_id"
            aria-label="按 experiment_id 过滤"
            value={draft.experiment}
            onChange={(event) =>
              setDraft((current) => ({
                ...current,
                experiment: event.target.value,
              }))
            }
          />
        </Space>
        <Space size={6}>
          <Typography.Text type="secondary">产品</Typography.Text>
          <Input
            size="small"
            allowClear
            style={{ width: 170 }}
            placeholder="agent product，如 claude-code"
            aria-label="按 agent product 过滤"
            value={draft.product}
            onChange={(event) =>
              setDraft((current) => ({
                ...current,
                product: event.target.value,
              }))
            }
          />
        </Space>
        <Button size="small" type="primary" onClick={applyFilters}>
          查询
        </Button>
        <Button size="small" onClick={resetFilters}>
          重置
        </Button>
        {filtered ? <Tag color="blue">已按实验维度过滤</Tag> : null}
      </Flex>

      <Row gutter={[16, 16]}>
        <Col xs={24} sm={12} xl={6}>
          <MetricCard
            title="Precision"
            icon={<ExperimentOutlined />}
            color={token.colorPrimary}
            value={formatRatio(precision)}
            loading={loading && !report}
            error={error && !report ? error : undefined}
            footer={
              <span>
                {reviewed > 0
                  ? `${confirmed} 确认 / ${reviewed} 已复核`
                  : '缺少复核样本（confirmed + false_positive = 0）'}
              </span>
            }
          />
        </Col>
        <Col xs={24} sm={12} xl={6}>
          <MetricCard
            title="Coverage"
            icon={<ExperimentOutlined />}
            color={token.colorSuccess}
            value={formatRatio(coverage)}
            loading={loading && !report}
            error={error && !report ? error : undefined}
            footer={
              <span>
                (findings − insufficient_context) / findings · 未覆盖{' '}
                {insufficient} 条
              </span>
            }
          />
        </Col>
        <Col xs={24} sm={12} xl={6}>
          <MetricCard
            title="告警"
            icon={<WarningFilled />}
            color={token.colorWarning}
            value={alerts}
            unit="条"
            loading={loading && !report}
            error={error && !report ? error : undefined}
            footer={<span>告警率 {formatRatio(alertRate)}</span>}
          />
        </Col>
        <Col xs={24} sm={12} xl={6}>
          <MetricCard
            title="Findings"
            icon={<ExperimentOutlined />}
            color="#3155d9"
            value={findings}
            unit="条"
            loading={loading && !report}
            error={error && !report ? error : undefined}
            footer={
              <span>
                正向 {report?.positive ?? 0} · 需复核{' '}
                {report?.needs_review ?? 0}
              </span>
            }
          />
        </Col>
      </Row>

      <Alert
        type="info"
        showIcon
        title="recall 与 FPR 缺少标注样本"
        description="后端在没有标注正/负样本时返回 null，表格显示 —，不代表 0% 或安全；precision 为人工复核口径，coverage 来自后端聚合。"
      />

      {controlAlerts.length > 0 ? (
        <Alert
          type="error"
          showIcon
          title="对照组出现告警"
          description={controlAlerts
            .map(
              (row) =>
                `${row.experiment_id || '（非实验）'}${
                  row.agent_product ? ` / ${row.agent_product}` : ''
                }：${row.alerts} 条告警`,
            )
            .join('；')}
        />
      ) : null}

      {report?.metric_notes?.length ? (
        <Typography.Paragraph
          type="secondary"
          style={{ margin: 0, fontSize: 12 }}
        >
          指标口径：{report.metric_notes.join('；')}
        </Typography.Paragraph>
      ) : null}

      <Typography.Title level={5} style={{ margin: 0 }}>
        按实验 / arm / 产品
      </Typography.Title>
      <Table<DetectionQualityArmGroup>
        size="small"
        rowKey={(row) =>
          `${row.experiment_id}-${row.arm}-${row.agent_product ?? ''}`
        }
        loading={loading}
        dataSource={orderedGroups}
        pagination={false}
        scroll={{ x: 1050 }}
        locale={{
          emptyText: (
            <EmptyState description="当前过滤条件下没有检测质量数据；请调整时间范围或过滤条件。" />
          ),
        }}
        columns={[
          {
            title: '实验',
            dataIndex: 'experiment_id',
            width: 150,
            onCell: (_, index) => {
              if (index === undefined) return { rowSpan: 1 };
              const row = orderedGroups[index];
              const span = row
                ? experimentSpans.get(row.experiment_id)
                : undefined;
              return span && index === span.start
                ? { rowSpan: span.count }
                : { rowSpan: 0 };
            },
            render: (value: string) => value || '（非实验）',
          },
          {
            title: 'Arm',
            dataIndex: 'arm',
            width: 120,
            render: (value: string) => <Tag>{value || '—'}</Tag>,
          },
          {
            title: '产品',
            dataIndex: 'agent_product',
            width: 110,
            render: (value?: string) => value || '—',
          },
          { title: '结论', dataIndex: 'findings', width: 70 },
          { title: '确认', dataIndex: 'confirmed', width: 70 },
          { title: '误报', dataIndex: 'false_positive', width: 70 },
          {
            title: 'Precision',
            dataIndex: 'precision',
            width: 90,
            render: (value: number | null) =>
              value === null ? (
                <Tooltip title="缺少复核样本（confirmed + false_positive = 0）">
                  <span>—</span>
                </Tooltip>
              ) : (
                formatRatio(value)
              ),
          },
          {
            title: 'Recall',
            dataIndex: 'recall',
            width: 80,
            render: (value: number | null) =>
              value === null ? (
                <Tooltip title="缺少标注的正样本；后端返回 null，不代表 0%">
                  <span>—</span>
                </Tooltip>
              ) : (
                formatRatio(value)
              ),
          },
          {
            title: 'FPR',
            dataIndex: 'false_positive_rate',
            width: 80,
            render: (value: number | null) =>
              value === null ? (
                <Tooltip title="缺少标注的负样本；后端返回 null，不代表 0%">
                  <span>—</span>
                </Tooltip>
              ) : (
                formatRatio(value)
              ),
          },
          {
            title: 'Coverage',
            dataIndex: 'coverage',
            width: 90,
            render: (value: number | null) =>
              value === null ? (
                <Tooltip title="该分组没有结论数据，coverage 不可计算">
                  <span>—</span>
                </Tooltip>
              ) : (
                formatRatio(value)
              ),
          },
          {
            title: '告警（率）',
            dataIndex: 'alerts',
            width: 120,
            render: (value: number, row) => (
              <Space orientation="vertical" size={2}>
                <span>
                  {value} · {formatRatio(row.alert_rate)}
                </span>
                {row.arm === 'control_no_alert' && value > 0 ? (
                  <StatusTag status="error" label="对照组告警异常" />
                ) : null}
              </Space>
            ),
          },
        ]}
      />

      {familyRows.length > 0 ? (
        <>
          <Typography.Title level={5} style={{ margin: 0 }}>
            按家族（未过滤口径）
          </Typography.Title>
          <Table<DetectionQualityBucket>
            rowKey={(row) => `${row.family}-${row.verdict}-${row.status}`}
            size="small"
            loading={loading}
            dataSource={familyRows}
            pagination={false}
            scroll={{ x: 720 }}
            columns={familyColumns}
          />
        </>
      ) : null}

      <Typography.Title level={5} style={{ margin: 0 }}>
        跨会话活动
      </Typography.Title>
      {campaignError ? (
        <Alert
          type="warning"
          showIcon
          title="读取跨会话活动失败"
          description={`${campaignError}。检测质量指标不受影响。`}
          action={
            <Button size="small" onClick={() => void load()}>
              重试
            </Button>
          }
        />
      ) : null}
      <Table<DetectionCampaign>
        rowKey="campaign_id"
        size="small"
        loading={loading}
        dataSource={campaigns}
        pagination={false}
        scroll={{ x: 720 }}
        locale={{
          emptyText: (
            <EmptyState
              description={
                campaignError
                  ? '跨会话活动暂不可用；请重试或检查 Backend 聚合服务。'
                  : '尚未形成跨会话关联；告警/结论积累后由 Backend 聚合展示。'
              }
            />
          ),
        }}
        columns={[
          { title: '家族', dataIndex: 'family_label' },
          { title: '实体', dataIndex: 'dedup_key' },
          { title: '会话数', dataIndex: 'session_count', width: 90 },
          { title: '结论数', dataIndex: 'finding_count', width: 90 },
          { title: '风险', dataIndex: 'risk_score', width: 80 },
        ]}
      />
    </SectionCard>
  );
}
