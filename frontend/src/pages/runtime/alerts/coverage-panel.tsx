import { getIntl, useIntl } from '@umijs/max';
import { Alert, Descriptions, Flex, Space, Tag, Typography } from 'antd';
import type { ReactNode } from 'react';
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
  passMode?: string;
  deltaEvents?: number;
  /** coverage-3 是否实际执行了分析；未执行不是覆盖缺口，而是另一种状态。 */
  analyzed?: boolean;
  skippedGate: boolean;
  skippedSampling: boolean;
  error?: string;
  budgetRoute: string[];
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
  const modelMissingAll =
    judgment.missing_context ?? strings(raw.model_missing_context);
  // coverage-3 的 missing_context 同时包含平台覆盖缺口与模型自报缺口；面板已
  // 单独展示平台缺口，这里只保留模型额外报告的项，避免把平台缺口标成“模型自报”。
  const platformGaps = new Set([...missing, ...truncationReasons]);
  const modelMissing =
    textOf(raw.schema_version) === 'coverage-3'
      ? modelMissingAll.filter((item) => !platformGaps.has(item))
      : modelMissingAll;
  const visibilityRaw = record(raw.content_visibility);
  const nestedFields = record(nested.fields);
  const visibility = Object.keys(visibilityRaw).length
    ? visibilityRaw
    : nestedFields;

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
    passMode: textOf(raw.pass_mode),
    deltaEvents: numberOf(raw.delta_events),
    analyzed: typeof raw.analyzed === 'boolean' ? raw.analyzed : undefined,
    skippedGate: raw.skipped_gate === true,
    skippedSampling: raw.skipped_sampling === true,
    error: textOf(raw.error),
    budgetRoute: strings(raw.budget_route),
    trigger: textOf(raw.trigger),
    selected: raw.events_selected ?? raw.event_window,
    total: raw.events_total,
    uncovered: raw.events_uncovered,
    promptHistory: record(raw.prompt_history),
    visibility,
    facts: numberOf(raw.facts),
    graphNodes: numberOf(raw.graph_nodes),
    graphEdges: numberOf(raw.graph_edges),
    flowSignals: numberOf(raw.flow_signals),
    findings: numberOf(raw.findings),
  };
}

function triggerText(trigger?: string): string {
  return trigger
    ? judgmentTriggerKindLabel(trigger)
    : msg('coverage.notReported', '未上报');
}

function scopeText(scope?: string): string {
  if (scope === 'semantic_facts')
    return msg('coverage.scopeSemanticFacts', '语义事实覆盖');
  return scope ?? msg('coverage.notReported', '未上报');
}

function passModeLabel(mode?: string): string | undefined {
  switch (mode) {
    case 'incremental':
      return msg('coverage.passModeIncremental', '增量分析');
    case 'full':
      return msg('coverage.passModeFull', '全量分析');
    default:
      return mode;
  }
}

/**
 * coverage-3 只在增量/全量区分存在时才写 pass_mode；同步路径同样是一次
 * 全量分析，缺失时按“全量分析”展示，而不是“未上报”。未执行分析是独立状态。
 */
function passModeText(view: CoverageView): string | undefined {
  const mode = passModeLabel(view.passMode);
  if (mode)
    return view.deltaEvents !== undefined
      ? `${mode}（${msg('coverage.deltaEvents', '增量事件 {count}', { count: view.deltaEvents })}）`
      : mode;
  if (view.version === 'coverage-3') {
    if (view.analyzed === false) return msg('coverage.notAnalyzed', '未执行');
    return msg('coverage.passModeFull', '全量分析');
  }
  return undefined;
}

function analysisTags(view: CoverageView): ReactNode[] {
  const tags: ReactNode[] = [];
  if (view.analyzed !== undefined) {
    tags.push(
      <Tag key="analyzed" color={view.analyzed ? 'green' : 'default'}>
        {view.analyzed
          ? msg('coverage.analyzed', '已分析')
          : msg('coverage.notAnalyzed', '未执行')}
      </Tag>,
    );
  }
  if (view.skippedGate)
    tags.push(
      <Tag key="gate" color="orange">
        {msg('coverage.skippedGate', '风险门控跳过')}
      </Tag>,
    );
  if (view.skippedSampling)
    tags.push(
      <Tag key="sampling" color="orange">
        {msg('coverage.skippedSampling', '采样跳过')}
      </Tag>,
    );
  if (view.error)
    tags.push(
      <Tag key="error" color="red">
        {msg('coverage.analysisError', '错误：{code}', { code: view.error })}
      </Tag>,
    );
  return tags;
}

function detectionScale(view: CoverageView): string {
  const parts: string[] = [];
  if (view.facts !== undefined)
    parts.push(msg('coverage.facts', '事实 {count}', { count: view.facts }));
  if (view.graphNodes !== undefined)
    parts.push(
      msg('coverage.graphNodes', '图节点 {count}', { count: view.graphNodes }),
    );
  if (view.graphEdges !== undefined)
    parts.push(
      msg('coverage.graphEdges', '图边 {count}', { count: view.graphEdges }),
    );
  if (view.flowSignals !== undefined)
    parts.push(
      msg('coverage.flowSignals', '流信号 {count}', {
        count: view.flowSignals,
      }),
    );
  if (view.findings !== undefined)
    parts.push(
      msg('coverage.findings', 'findings {count}', { count: view.findings }),
    );
  return parts.length
    ? parts.join(' · ')
    : msg('coverage.notReported', '未上报');
}

function incompletenessAlert(state?: string) {
  if (!state || state === 'complete') return null;
  return (
    <Alert
      type="warning"
      showIcon
      title={msg('coverage.incompleteTitle', '上下文覆盖不完整（{state}）', {
        state: coverageStateLabel(state),
      })}
      description={msg(
        'coverage.incompleteNote',
        '模型没有看到完整会话窗口；不能把“未发现风险”当成安全结论。',
      )}
    />
  );
}

/** 概览用紧凑摘要：覆盖状态、缺失、截断、dropped、检测 path/pass/trigger。 */
export function CoverageSummary({
  judgment,
}: {
  judgment?: RuntimeJudgment | null;
}) {
  const intl = useIntl();
  if (!judgment) {
    return (
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'pages.runtime.alerts.coverage.noJudgment',
          defaultMessage: '该告警尚未生成 AI 研判，无法展示上下文覆盖。',
        })}
      </Typography.Text>
    );
  }
  const view = coverageView(judgment);
  if (!view.reported && !view.modelMissing.length) {
    return (
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'pages.runtime.alerts.coverage.notReportedInfo',
          defaultMessage: '本次研判未上报上下文覆盖信息。',
        })}
      </Typography.Text>
    );
  }
  return (
    <Space orientation="vertical" size="small" style={{ width: '100%' }}>
      {incompletenessAlert(view.state)}
      <Space wrap>
        <Tag color={coverageStateColor(view.state)}>
          {intl.formatMessage(
            {
              id: 'pages.runtime.alerts.coverage.stateTag',
              defaultMessage: '覆盖状态：{state}',
            },
            { state: coverageStateLabel(view.state) },
          )}
        </Tag>
        <Tag color={view.missing.length ? 'orange' : 'default'}>
          {intl.formatMessage(
            {
              id: 'pages.runtime.alerts.coverage.missingTag',
              defaultMessage: '缺失：{items}',
            },
            {
              items: view.missing.length
                ? view.missing.join(
                    intl.formatMessage({
                      id: 'pages.runtime.alerts.coverage.listSeparator',
                      defaultMessage: '、',
                    }),
                  )
                : intl.formatMessage({
                    id: 'pages.runtime.alerts.coverage.none',
                    defaultMessage: '无',
                  }),
            },
          )}
        </Tag>
        <Tag color={view.truncationReasons.length ? 'gold' : 'default'}>
          {intl.formatMessage(
            {
              id: 'pages.runtime.alerts.coverage.truncatedTag',
              defaultMessage: '截断原因：{items}',
            },
            {
              items: view.truncationReasons.length
                ? view.truncationReasons.join(
                    intl.formatMessage({
                      id: 'pages.runtime.alerts.coverage.listSeparator',
                      defaultMessage: '、',
                    }),
                  )
                : intl.formatMessage({
                    id: 'pages.runtime.alerts.coverage.none',
                    defaultMessage: '无',
                  }),
            },
          )}
        </Tag>
        <Tag color={view.dropped ? 'volcano' : 'default'}>
          {intl.formatMessage(
            {
              id: 'pages.runtime.alerts.coverage.droppedTag',
              defaultMessage: '丢弃证据/结论：{value}',
            },
            {
              value:
                view.dropped !== undefined
                  ? intl.formatMessage(
                      {
                        id: 'pages.runtime.alerts.coverage.droppedCount',
                        defaultMessage: '{count} 条',
                      },
                      { count: view.dropped },
                    )
                  : intl.formatMessage({
                      id: 'pages.runtime.alerts.coverage.notReported',
                      defaultMessage: '未上报',
                    }),
            },
          )}
        </Tag>
        <Tag>
          {intl.formatMessage(
            {
              id: 'pages.runtime.alerts.coverage.pathTag',
              defaultMessage: '检测路径：{path}',
            },
            {
              path:
                view.path ??
                intl.formatMessage({
                  id: 'pages.runtime.alerts.coverage.notReported',
                  defaultMessage: '未上报',
                }),
            },
          )}
        </Tag>
        <Tag>
          {intl.formatMessage(
            {
              id: 'pages.runtime.alerts.coverage.passTag',
              defaultMessage: '检测通道：{pass}',
            },
            {
              pass:
                view.pass ??
                intl.formatMessage({
                  id: 'pages.runtime.alerts.coverage.notReported',
                  defaultMessage: '未上报',
                }),
            },
          )}
        </Tag>
        <Tag>
          {intl.formatMessage(
            {
              id: 'pages.runtime.alerts.coverage.triggerTag',
              defaultMessage: '触发来源：{trigger}',
            },
            { trigger: triggerText(view.trigger) },
          )}
        </Tag>
        {passModeText(view) ? (
          <Tag>
            {intl.formatMessage(
              {
                id: 'pages.runtime.alerts.coverage.passModeTag',
                defaultMessage: '分析模式：{mode}',
              },
              { mode: passModeText(view) },
            )}
          </Tag>
        ) : null}
        {view.budgetRoute.length ? (
          <Tag color="gold">
            {intl.formatMessage(
              {
                id: 'pages.runtime.alerts.coverage.budgetRouteTag',
                defaultMessage: '预算降载：{items}',
              },
              {
                items: view.budgetRoute.join(
                  intl.formatMessage({
                    id: 'pages.runtime.alerts.coverage.listSeparator',
                    defaultMessage: '、',
                  }),
                ),
              },
            )}
          </Tag>
        ) : null}
      </Space>
      {view.modelMissing.length ? (
        <Typography.Text type="warning">
          {intl.formatMessage(
            {
              id: 'pages.runtime.alerts.coverage.modelMissing',
              defaultMessage: '模型自报缺口：{items}',
            },
            {
              items: view.modelMissing.join(
                intl.formatMessage({
                  id: 'pages.runtime.alerts.coverage.listSeparator',
                  defaultMessage: '、',
                }),
              ),
            },
          )}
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
  const intl = useIntl();
  const notReported = intl.formatMessage({
    id: 'pages.runtime.alerts.coverage.notReported',
    defaultMessage: '未上报',
  });
  const none = intl.formatMessage({
    id: 'pages.runtime.alerts.coverage.none',
    defaultMessage: '无',
  });
  const separator = intl.formatMessage({
    id: 'pages.runtime.alerts.coverage.listSeparator',
    defaultMessage: '、',
  });
  const view = coverageView(judgment);

  if (!view.reported && !view.modelMissing.length) {
    return (
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'pages.runtime.alerts.coverage.noInfo',
          defaultMessage: '该研判没有上下文覆盖信息。',
        })}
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
            label: intl.formatMessage({
              id: 'pages.runtime.alerts.coverage.state',
              defaultMessage: '覆盖状态',
            }),
            children: (
              <Tag color={coverageStateColor(view.state)}>
                {coverageStateLabel(view.state)}
              </Tag>
            ),
          },
          {
            key: 'scope',
            label: intl.formatMessage({
              id: 'pages.runtime.alerts.coverage.scope',
              defaultMessage: '覆盖范围',
            }),
            children: scopeText(view.scope),
          },
          {
            key: 'version',
            label: intl.formatMessage({
              id: 'pages.runtime.alerts.coverage.version',
              defaultMessage: 'Coverage 版本',
            }),
            children:
              view.version ??
              intl.formatMessage({
                id: 'pages.runtime.alerts.coverage.legacyFormat',
                defaultMessage: '旧格式',
              }),
          },
          // coverage-3 使用事实级覆盖，没有 events_selected/total；按旧字段
          // 展示“未上报”会让人误以为数据缺失。
          ...(view.version === 'coverage-3' &&
          view.selected === undefined &&
          view.total === undefined
            ? []
            : [
                {
                  key: 'events',
                  label: intl.formatMessage({
                    id: 'pages.runtime.alerts.coverage.events',
                    defaultMessage: '事件覆盖',
                  }),
                  children:
                    view.selected !== undefined || view.total !== undefined
                      ? intl.formatMessage(
                          {
                            id: 'pages.runtime.alerts.coverage.eventsValue',
                            defaultMessage:
                              '{selected} / {total}，未覆盖 {uncovered}',
                          },
                          {
                            selected: valueText(view.selected),
                            total: valueText(view.total),
                            uncovered: valueText(view.uncovered),
                          },
                        )
                      : notReported,
                },
              ]),
          // 提示词历史是 coverage-2 字段；语义事实覆盖用“来源缺失”表达。
          ...(view.version === 'coverage-3' &&
          view.promptHistory.included === undefined
            ? []
            : [
                {
                  key: 'prompt',
                  label: intl.formatMessage({
                    id: 'pages.runtime.alerts.coverage.promptHistory',
                    defaultMessage: '提示词历史',
                  }),
                  children:
                    view.promptHistory.included !== undefined
                      ? intl.formatMessage(
                          {
                            id: 'pages.runtime.alerts.coverage.promptHistoryValue',
                            defaultMessage: '包含 {included}，省略 {omitted}',
                          },
                          {
                            included: String(view.promptHistory.included),
                            omitted: String(view.promptHistory.omitted ?? 0),
                          },
                        )
                      : notReported,
                },
              ]),
          ...(view.version !== 'coverage-3'
            ? []
            : [
                {
                  key: 'analysis',
                  label: intl.formatMessage({
                    id: 'pages.runtime.alerts.coverage.analysisState',
                    defaultMessage: '分析状态',
                  }),
                  children: <Space wrap>{analysisTags(view)}</Space>,
                },
              ]),
          {
            key: 'truncated',
            label: intl.formatMessage({
              id: 'pages.runtime.alerts.coverage.truncationReasons',
              defaultMessage: '截断原因',
            }),
            children: view.truncationReasons.length
              ? view.truncationReasons.join(separator)
              : none,
          },
          {
            key: 'path',
            label: intl.formatMessage({
              id: 'pages.runtime.alerts.coverage.path',
              defaultMessage: '检测路径',
            }),
            children: view.path ?? notReported,
          },
          {
            key: 'pass',
            label: intl.formatMessage({
              id: 'pages.runtime.alerts.coverage.pass',
              defaultMessage: '检测通道',
            }),
            children: view.pass ?? notReported,
          },
          {
            key: 'passMode',
            label: intl.formatMessage({
              id: 'pages.runtime.alerts.coverage.passMode',
              defaultMessage: '分析模式',
            }),
            children: passModeText(view) ?? notReported,
          },
          {
            key: 'budgetRoute',
            label: intl.formatMessage({
              id: 'pages.runtime.alerts.coverage.budgetRoute',
              defaultMessage: '预算降载',
            }),
            children: view.budgetRoute.length
              ? view.budgetRoute.join(separator)
              : none,
          },
          {
            key: 'trigger',
            label: intl.formatMessage({
              id: 'pages.runtime.alerts.coverage.trigger',
              defaultMessage: '触发来源',
            }),
            children: triggerText(view.trigger),
          },
          {
            key: 'dropped',
            label: intl.formatMessage({
              id: 'pages.runtime.alerts.coverage.dropped',
              defaultMessage: '丢弃证据/结论',
            }),
            children:
              view.dropped !== undefined
                ? intl.formatMessage(
                    {
                      id: 'pages.runtime.alerts.coverage.droppedCount',
                      defaultMessage: '{count} 条',
                    },
                    { count: view.dropped },
                  )
                : notReported,
          },
          {
            key: 'scale',
            label: intl.formatMessage({
              id: 'pages.runtime.alerts.coverage.scale',
              defaultMessage: '检测规模',
            }),
            span: 2,
            children: detectionScale(view),
          },
        ]}
      />
      {Object.keys(view.visibility).length ? (
        <Flex vertical gap={4}>
          <Typography.Text strong>
            {intl.formatMessage({
              id: 'pages.runtime.alerts.coverage.contentVisibility',
              defaultMessage: '内容可见性',
            })}
          </Typography.Text>
          <Space wrap>
            {Object.entries(view.visibility).map(([key, value]) => (
              <Tag
                key={key}
                color={String(value).includes('included') ? 'green' : 'default'}
              >
                {key}: {String(value)}
              </Tag>
            ))}
          </Space>
        </Flex>
      ) : null}
      {view.missing.length ? (
        <Flex vertical gap={4}>
          <Typography.Text strong>
            {intl.formatMessage({
              id: 'pages.runtime.alerts.coverage.sourcesMissing',
              defaultMessage: '来源缺失',
            })}
          </Typography.Text>
          <Space wrap>
            {view.missing.map((item) => (
              <Tag key={item}>{item}</Tag>
            ))}
          </Space>
        </Flex>
      ) : null}
      {view.modelMissing.length ? (
        <Flex vertical gap={4}>
          <Typography.Text strong>
            {intl.formatMessage({
              id: 'pages.runtime.alerts.coverage.modelMissingTitle',
              defaultMessage: '模型自报缺口',
            })}
          </Typography.Text>
          <Space wrap>
            {view.modelMissing.map((item) => (
              <Tag key={item} color="orange">
                {item}
              </Tag>
            ))}
          </Space>
        </Flex>
      ) : null}
    </Space>
  );
}

function msg(
  key: string,
  defaultMessage: string,
  values?: Record<string, string | number>,
) {
  return getIntl().formatMessage(
    { id: `pages.runtime.alerts.${key}`, defaultMessage },
    values,
  );
}
