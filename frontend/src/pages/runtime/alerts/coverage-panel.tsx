import { Alert, Descriptions, Space, Tag, Typography } from 'antd';
import type { RuntimeJudgment } from '@/services/axivow/judgments';
import { judgmentTriggerKindLabel } from '@/services/axivow/judgments';
import { coverageStateColor, coverageStateLabel } from './judgment-ui';

function record(value: unknown): Record<string, unknown> {
  return value && typeof value === 'object'
    ? (value as Record<string, unknown>)
    : {};
}

function strings(value: unknown): string[] {
  return Array.isArray(value)
    ? value.filter((item): item is string => typeof item === 'string')
    : [];
}

function unique(values: string[]): string[] {
  return [...new Set(values.filter(Boolean))];
}

function numberOf(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isFinite(value)
    ? value
    : undefined;
}

function textOf(value: unknown): string | undefined {
  return typeof value === 'string' && value.trim() ? value : undefined;
}

function valueText(value: unknown): string {
  if (value === undefined || value === null || value === '') return '?';
  return String(value);
}

/**
 * 归一化后的上下文覆盖视图。
 *
 * coverage-3 把状态放在 `coverage.coverage` 嵌套结构里，旧格式则直接放在
 * 顶层（coverage_complete/events_total/missing）。两者都必须兼容；没有
 * coverage 时 reported=false，页面显示“未上报”而不是报错。
 */
export type CoverageView = {
  reported: boolean;
  version?: string;
  scope?: string;
  /** 归一化后的覆盖状态；undefined 表示未上报。 */
  state?: string;
  /** 只有状态明确为 complete 才对完整覆盖。 */
  complete: boolean;
  missing: string[];
  truncationReasons: string[];
  modelMissing: string[];
  dropped?: number;
  path?: string;
  pass?: string;
  trigger?: string;
  selected?: unknown;
  total?: unknown;
  uncovered?: unknown;
  promptHistory: Record<string, unknown>;
  visibility: Record<string, unknown>;
  facts?: number;
  graphNodes?: number;
  graphEdges?: number;
  flowSignals?: number;
  findings?: number;
};

export function coverageView(judgment: RuntimeJudgment): CoverageView {
  const raw = record(judgment.context_coverage);
  const nested = record(raw.coverage);
  const nestedState = textOf(nested.state);
  const legacyState = textOf(raw.coverage_state);
  const state =
    nestedState ??
    legacyState ??
    (raw.coverage_complete === true
      ? 'complete'
      : raw.coverage_complete === false
        ? 'partial'
        : undefined);
  const missing = unique([
    ...strings(nested.missing),
    ...strings(raw.missing),
    ...strings(raw.missing_fields),
  ]);
  const truncationReasons = unique([
    ...strings(nested.truncation_reasons),
    ...strings(raw.truncation_reasons),
  ]);
  const modelMissing =
    judgment.missing_context ?? strings(raw.model_missing_context);

  return {
    reported: Object.keys(raw).length > 0,
    version: textOf(raw.schema_version),
    scope: textOf(raw.scope),
    state,
    complete: state === 'complete',
    missing,
    truncationReasons,
    modelMissing,
    dropped: numberOf(raw.dropped_evidence_or_findings),
    path: textOf(raw.path),
    pass: textOf(raw.pass),
    trigger: textOf(raw.trigger),
    selected: raw.events_selected ?? raw.event_window,
    total: raw.events_total,
    uncovered: raw.events_uncovered,
    promptHistory: record(raw.prompt_history),
    visibility: record(raw.content_visibility),
    facts: numberOf(raw.facts),
    graphNodes: numberOf(raw.graph_nodes),
    graphEdges: numberOf(raw.graph_edges),
    flowSignals: numberOf(raw.flow_signals),
    findings: numberOf(raw.findings),
  };
}

function triggerText(trigger?: string): string {
  return trigger ? judgmentTriggerKindLabel(trigger) : '未上报';
}

function detectionScale(view: CoverageView): string {
  const parts: string[] = [];
  if (view.facts !== undefined) parts.push(`事实 ${view.facts}`);
  if (view.graphNodes !== undefined) parts.push(`图节点 ${view.graphNodes}`);
  if (view.graphEdges !== undefined) parts.push(`图边 ${view.graphEdges}`);
  if (view.flowSignals !== undefined) parts.push(`流信号 ${view.flowSignals}`);
  if (view.findings !== undefined) parts.push(`findings ${view.findings}`);
  return parts.length ? parts.join(' · ') : '未上报';
}

function incompletenessAlert(state?: string) {
  if (!state || state === 'complete') return null;
  return (
    <Alert
      type="warning"
      showIcon
      title={`上下文覆盖不完整（${coverageStateLabel(state)}）`}
      description="模型没有看到完整会话窗口；不能把“未发现风险”当成安全结论。"
    />
  );
}

/** 概览用紧凑摘要：覆盖状态、缺失、截断、dropped、检测 path/pass/trigger。 */
export function CoverageSummary({
  judgment,
}: {
  judgment?: RuntimeJudgment | null;
}) {
  if (!judgment) {
    return (
      <Typography.Text type="secondary">
        该告警尚未生成 AI 研判，无法展示上下文覆盖。
      </Typography.Text>
    );
  }
  const view = coverageView(judgment);
  if (!view.reported && !view.modelMissing.length) {
    return (
      <Typography.Text type="secondary">
        本次研判未上报上下文覆盖信息。
      </Typography.Text>
    );
  }
  return (
    <Space orientation="vertical" size="small" style={{ width: '100%' }}>
      {incompletenessAlert(view.state)}
      <Space wrap>
        <Tag color={coverageStateColor(view.state)}>
          覆盖状态：{coverageStateLabel(view.state)}
        </Tag>
        <Tag color={view.missing.length ? 'orange' : 'default'}>
          缺失：
          {view.missing.length ? view.missing.join('、') : '无'}
        </Tag>
        <Tag color={view.truncationReasons.length ? 'gold' : 'default'}>
          截断原因：
          {view.truncationReasons.length
            ? view.truncationReasons.join('、')
            : '无'}
        </Tag>
        <Tag color={view.dropped ? 'volcano' : 'default'}>
          丢弃证据/结论：
          {view.dropped !== undefined ? `${view.dropped} 条` : '未上报'}
        </Tag>
        <Tag>检测路径：{view.path ?? '未上报'}</Tag>
        <Tag>检测通道：{view.pass ?? '未上报'}</Tag>
        <Tag>触发来源：{triggerText(view.trigger)}</Tag>
      </Space>
      {view.modelMissing.length ? (
        <Typography.Text type="warning">
          模型自报缺口：{view.modelMissing.join('、')}
        </Typography.Text>
      ) : null}
    </Space>
  );
}

/** 展示平台 coverage 与模型自报缺口；两者不能混为一谈。 */
export default function CoveragePanel({
  judgment,
}: {
  judgment: RuntimeJudgment;
}) {
  const view = coverageView(judgment);

  if (!view.reported && !view.modelMissing.length) {
    return (
      <Typography.Text type="secondary">
        该研判没有上下文覆盖信息。
      </Typography.Text>
    );
  }

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      {incompletenessAlert(view.state)}
      <Descriptions
        size="small"
        bordered
        column={{ xs: 1, sm: 2 }}
        items={[
          {
            key: 'state',
            label: '覆盖状态',
            children: (
              <Tag color={coverageStateColor(view.state)}>
                {coverageStateLabel(view.state)}
              </Tag>
            ),
          },
          {
            key: 'scope',
            label: '覆盖范围',
            children: view.scope ?? '未上报',
          },
          {
            key: 'version',
            label: 'Coverage 版本',
            children: view.version ?? '旧格式',
          },
          {
            key: 'events',
            label: '事件覆盖',
            children:
              view.selected !== undefined || view.total !== undefined
                ? `${valueText(view.selected)} / ${valueText(view.total)}，未覆盖 ${valueText(view.uncovered)}`
                : '未上报',
          },
          {
            key: 'prompt',
            label: '提示词历史',
            children:
              view.promptHistory.included !== undefined
                ? `包含 ${String(view.promptHistory.included)}，省略 ${String(view.promptHistory.omitted ?? 0)}`
                : '未上报',
          },
          {
            key: 'truncated',
            label: '截断原因',
            children: view.truncationReasons.length
              ? view.truncationReasons.join('、')
              : '无',
          },
          {
            key: 'path',
            label: '检测路径',
            children: view.path ?? '未上报',
          },
          {
            key: 'pass',
            label: '检测通道',
            children: view.pass ?? '未上报',
          },
          {
            key: 'trigger',
            label: '触发来源',
            children: triggerText(view.trigger),
          },
          {
            key: 'dropped',
            label: '丢弃证据/结论',
            children:
              view.dropped !== undefined ? `${view.dropped} 条` : '未上报',
          },
          {
            key: 'scale',
            label: '检测规模',
            span: 2,
            children: detectionScale(view),
          },
        ]}
      />
      {Object.keys(view.visibility).length ? (
        <div>
          <Typography.Text strong>内容可见性</Typography.Text>
          <div style={{ marginTop: 8 }}>
            <Space wrap>
              {Object.entries(view.visibility).map(([key, value]) => (
                <Tag
                  key={key}
                  color={
                    String(value).includes('included') ? 'green' : 'default'
                  }
                >
                  {key}: {String(value)}
                </Tag>
              ))}
            </Space>
          </div>
        </div>
      ) : null}
      {view.missing.length ? (
        <div>
          <Typography.Text strong>来源缺失</Typography.Text>
          <div style={{ marginTop: 8 }}>
            <Space wrap>
              {view.missing.map((item) => (
                <Tag key={item}>{item}</Tag>
              ))}
            </Space>
          </div>
        </div>
      ) : null}
      {view.modelMissing.length ? (
        <div>
          <Typography.Text strong>模型自报缺口</Typography.Text>
          <div style={{ marginTop: 8 }}>
            <Space wrap>
              {view.modelMissing.map((item) => (
                <Tag key={item} color="orange">
                  {item}
                </Tag>
              ))}
            </Space>
          </div>
        </div>
      ) : null}
    </Space>
  );
}
