import {
  ArrowRightOutlined,
  CheckCircleOutlined,
  DesktopOutlined,
  ExclamationCircleOutlined,
  FileSearchOutlined,
  LoadingOutlined,
} from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import { Button, Steps, Tag } from 'antd';
import { productName } from '@/components/AIInventory/model';
import type { Finding } from '@/services/ant-design-pro/api';
import type { SkillTask } from '@/services/axivow/assessments';
import type { Run } from './assessment-service';
import {
  aiExecutionDetail,
  categoryName,
  detectorName,
  isCoverageCategory,
  dispositionLabels,
  dispositionState,
  isTerminal,
  runTitle,
  severityColors,
  severityLabels,
  shortPath,
  stageResult,
  summarize,
} from './presentation';
import styles from './style.module.less';

const severityRank = ['critical', 'high', 'medium', 'low', 'info'];

export default function ReportSummary({
  run,
  findings,
  onStart,
  canStart,
  onOpenFindings,
}: {
  run?: Run;
  findings: Finding[];
  onStart: () => void;
  canStart: boolean;
  onOpenFindings?: (finding?: Finding) => void;
}) {
  const intl = useIntl();
  if (!run)
    return (
      <section className={styles.panel}>
        <div className={styles.empty}>
          <div className={styles.emptyIcon}>
            <FileSearchOutlined />
          </div>
          <h2>
            {intl.formatMessage({
              id: 'pages.skills.detail.emptyTitle',
              defaultMessage: '先了解这个 Skill 的安全风险',
            })}
          </h2>
          <p>
            {intl.formatMessage({
              id: 'pages.skills.detail.emptyDescription',
              defaultMessage:
                '规则检查识别危险命令与敏感信息，AI 分析进一步理解指令意图和代码行为。',
            })}
          </p>
          {canStart && (
            <Button type="primary" onClick={onStart}>
              {intl.formatMessage({
                id: 'pages.skills.detail.startFirstAssessment',
                defaultMessage: '发起首次检测',
              })}
            </Button>
          )}
        </div>
      </section>
    );
  const active = !isTerminal(run.state);
  const counts = summarize(findings);
  const incomplete = [
    'partial',
    'inconclusive',
    'failed',
    'cancelled',
  ].includes(run.state);
  const issue = run.detectors
    .map((detector) => ({ detector, ...stageResult(run, detector) }))
    .find((stage) => !stage.ok);
  const topFindings = findings
    .filter((finding) => !isCoverageCategory(finding.category))
    .sort(
      (a, b) =>
        severityRank.indexOf(a.severity) - severityRank.indexOf(b.severity),
    )
    .slice(0, 6);
  const aiEnabled = run.detectors.includes('ai');
  const aiStage = stageResult(run, 'ai');
  const aiDetail = aiExecutionDetail(run);
  const aiFindings = findings
    .filter(
      (finding) =>
        finding.detector === 'ai' && !isCoverageCategory(finding.category),
    )
    .sort(
      (a, b) =>
        severityRank.indexOf(a.severity) - severityRank.indexOf(b.severity),
    );
  const description = active
    ? intl.formatMessage({
        id: 'pages.skills.detail.status.active',
        defaultMessage: '检测将在后台继续运行，离开页面不会中断任务。',
      })
    : incomplete
      ? intl.formatMessage({
          id: 'pages.skills.detail.status.incomplete',
          defaultMessage: '查看各项检查的执行结果，或重新发起检测。',
        })
      : counts.total
        ? intl.formatMessage(
            {
              id: 'pages.skills.detail.status.findings',
              defaultMessage:
                '本次发现 {count} 项需要关注的风险，请优先处理高危问题。',
            },
            { count: counts.total },
          )
        : intl.formatMessage({
            id: 'pages.skills.detail.status.none',
            defaultMessage: '本次检测未发现风险。',
          });
  return (
    <section className={styles.panel}>
      <div className={styles.panelBody}>
        <div className={styles.statusLine}>
          <span className={styles.statusIcon}>
            {active ? (
              <LoadingOutlined />
            ) : incomplete ? (
              <ExclamationCircleOutlined />
            ) : (
              <CheckCircleOutlined />
            )}
          </span>
          <div>
            <h2>{runTitle(run)}</h2>
            <p>{description}</p>
          </div>
        </div>
        {active ? (
          <div className={styles.progress}>
            <Steps
              size="small"
              current={run.state === 'queued' ? 0 : 1}
              items={[
                {
                  title: intl.formatMessage({
                    id: 'pages.skills.detail.step.queued',
                    defaultMessage: '进入队列',
                  }),
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.skills.detail.step.analysis',
                    defaultMessage: '安全分析',
                  }),
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.skills.detail.step.report',
                    defaultMessage: '生成报告',
                  }),
                },
              ]}
            />
          </div>
        ) : (
          <div className={styles.metrics}>
            {[
              {
                label: intl.formatMessage({
                  id: 'pages.skills.detail.metric.total',
                  defaultMessage: '风险总数',
                }),
                value: counts.total,
              },
              {
                label: intl.formatMessage({
                  id: 'pages.skills.detail.metric.high',
                  defaultMessage: '严重 / 高危',
                }),
                value: counts.high,
                cls: styles.high,
              },
              {
                label: intl.formatMessage({
                  id: 'pages.skills.detail.metric.medium',
                  defaultMessage: '中危',
                }),
                value: counts.medium,
                cls: styles.medium,
              },
              {
                label: intl.formatMessage({
                  id: 'pages.skills.detail.metric.low',
                  defaultMessage: '低危 / 提示',
                }),
                value: counts.low,
              },
            ].map((metric) => (
              <div className={styles.metric} key={metric.label}>
                <span>{metric.label}</span>
                <strong className={metric.cls}>{metric.value}</strong>
              </div>
            ))}
          </div>
        )}
        {!active && counts.total > 0 && (
          <div className={styles.topRisks}>
            <div className={styles.topRisksHead}>
              <h3>
                {intl.formatMessage({
                  id: 'pages.skills.detail.topRisks',
                  defaultMessage: '主要风险',
                })}
              </h3>
              {onOpenFindings && (
                <Button
                  type="link"
                  size="small"
                  onClick={() => onOpenFindings()}
                >
                  {intl.formatMessage(
                    {
                      id: 'pages.skills.detail.viewAllFindings',
                      defaultMessage: '查看全部 {count} 项',
                    },
                    { count: counts.total },
                  )}{' '}
                  <ArrowRightOutlined />
                </Button>
              )}
            </div>
            <ul className={styles.topRiskList}>
              {topFindings.map((finding) => (
                <li key={finding.id}>
                  <button
                    type="button"
                    className={styles.topRiskRow}
                    onClick={() => onOpenFindings?.(finding)}
                  >
                    <Tag color={severityColors[finding.severity]}>
                      {severityLabels[finding.severity] ?? finding.severity}
                    </Tag>
                    <span className={styles.topRiskName}>
                      {categoryName(finding.category)}
                    </span>
                    <code className={styles.topRiskPath}>
                      {finding.file ||
                        intl.formatMessage({
                          id: 'pages.skills.detail.componentBehavior',
                          defaultMessage: '组件行为',
                        })}
                      {finding.line ? `:${finding.line}` : ''}
                    </code>
                    <ArrowRightOutlined className={styles.topRiskArrow} />
                  </button>
                </li>
              ))}
            </ul>
          </div>
        )}
        {!active && aiEnabled && (
          <div className={styles.aiReview}>
            <div className={styles.topRisksHead}>
              <h3>
                {intl.formatMessage({
                  id: 'pages.skills.detail.aiAnalysis',
                  defaultMessage: 'AI 分析',
                })}
              </h3>
              <Tag color={aiStage.ok ? 'success' : 'default'}>
                {aiStage.label}
              </Tag>
            </div>
            {aiStage.ok ? (
              <>
                <p className={styles.aiMeta}>
                  {aiDetail?.model
                    ? intl.formatMessage(
                        {
                          id: 'pages.skills.detail.modelName',
                          defaultMessage: '模型 {model}',
                        },
                        { model: aiDetail.model },
                      )
                    : intl.formatMessage({
                        id: 'pages.skills.detail.modelAnalysisDone',
                        defaultMessage: '模型分析已完成',
                      })}
                  {aiDetail?.chunks
                    ? intl.formatMessage(
                        {
                          id: 'pages.skills.detail.modelChunks',
                          defaultMessage: ' · {chunks} 个分块 / {calls} 次调用',
                        },
                        { chunks: aiDetail.chunks, calls: aiDetail.calls },
                      )
                    : ''}
                  {aiDetail && (aiDetail.inputTokens || aiDetail.outputTokens)
                    ? intl.formatMessage(
                        {
                          id: 'pages.skills.detail.modelTokens',
                          defaultMessage: ' · tokens {input}/{output}',
                        },
                        {
                          input: aiDetail.inputTokens,
                          output: aiDetail.outputTokens,
                        },
                      )
                    : ''}
                </p>
                {aiDetail && aiDetail.rejectedEvidence > 0 && (
                  <p className={styles.aiWarn}>
                    {intl.formatMessage(
                      {
                        id: 'pages.skills.detail.rejectedEvidence',
                        defaultMessage:
                          '部分模型证据未通过原文校验，已丢弃 {count} 条。',
                      },
                      { count: aiDetail.rejectedEvidence },
                    )}
                  </p>
                )}
                {aiFindings.length ? (
                  <>
                    <ul className={styles.aiFindingList}>
                      {aiFindings.slice(0, 5).map((finding) => (
                        <li key={finding.id}>
                          <button
                            type="button"
                            className={styles.aiFindingRow}
                            onClick={() => onOpenFindings?.(finding)}
                          >
                            <span className={styles.aiFindingHead}>
                              <Tag color={severityColors[finding.severity]}>
                                {severityLabels[finding.severity] ??
                                  finding.severity}
                              </Tag>
                              <strong>{categoryName(finding.category)}</strong>
                              <code>
                                {finding.file
                                  ? shortPath(finding.file)
                                  : intl.formatMessage({
                                      id: 'pages.skills.detail.componentBehavior',
                                      defaultMessage: '组件行为',
                                    })}
                                {finding.line ? `:${finding.line}` : ''}
                              </code>
                            </span>
                            <span className={styles.aiFindingReason}>
                              {finding.trigger ||
                                intl.formatMessage({
                                  id: 'pages.skills.detail.noTrigger',
                                  defaultMessage: '模型未提供判定说明',
                                })}
                            </span>
                          </button>
                        </li>
                      ))}
                    </ul>
                    {aiFindings.length > 5 && (
                      <Button
                        type="link"
                        size="small"
                        onClick={() => onOpenFindings?.()}
                      >
                        {intl.formatMessage(
                          {
                            id: 'pages.skills.detail.viewAllAiFindings',
                            defaultMessage: '查看全部 {count} 条 AI 结论',
                          },
                          { count: aiFindings.length },
                        )}{' '}
                        <ArrowRightOutlined />
                      </Button>
                    )}
                  </>
                ) : (
                  <p className={styles.aiMeta}>
                    {intl.formatMessage({
                      id: 'pages.skills.detail.aiNoExtraFindings',
                      defaultMessage: 'AI 未发现额外风险。',
                    })}
                  </p>
                )}
              </>
            ) : (
              <p className={styles.aiMeta}>{aiStage.detail}</p>
            )}
          </div>
        )}
        {incomplete && run.state !== 'cancelled' && (
          <div className={styles.reason}>
            <strong>
              {issue
                ? intl.formatMessage(
                    {
                      id: 'pages.skills.detail.stageIncomplete',
                      defaultMessage: '{detector}未完成',
                    },
                    { detector: detectorName(issue.detector) },
                  )
                : intl.formatMessage({
                    id: 'pages.skills.detail.assessmentIncomplete',
                    defaultMessage: '检测未完成',
                  })}
            </strong>{' '}
            ·{' '}
            {issue?.detail ||
              intl.formatMessage({
                id: 'pages.skills.detail.executionError',
                defaultMessage: '执行过程异常，请重新检测或联系管理员。',
              })}
            {canStart && (
              <Button type="link" size="small" onClick={onStart}>
                {intl.formatMessage({
                  id: 'pages.skills.detail.rescan',
                  defaultMessage: '重新检测',
                })}
              </Button>
            )}
          </div>
        )}
      </div>
    </section>
  );
}
export function SourceInfo({ task }: { task?: SkillTask }) {
  const intl = useIntl();
  if (!task) return null;
  const lastSeen = task.endpoint_last_seen_at
    ? new Date(task.endpoint_last_seen_at).toLocaleString(intl.locale, {
        hour12: false,
      })
    : '—';
  const extra = Math.max(0, (task.observation_count ?? 0) - 1);
  const disposition = dispositionState(task.disposition);
  const statusMessages: Record<string, { id: string; defaultMessage: string }> = {
    online: {
      id: 'pages.skills.detail.endpointStatus.online',
      defaultMessage: '在线',
    },
    offline: {
      id: 'pages.skills.detail.endpointStatus.offline',
      defaultMessage: '离线',
    },
    registered: {
      id: 'pages.skills.detail.endpointStatus.registered',
      defaultMessage: '已注册',
    },
  };
  const statusMessage = statusMessages[task.endpoint_status];
  const status = statusMessage
    ? intl.formatMessage(statusMessage)
    : task.endpoint_status || '—';
  return (
    <section className={styles.panel}>
      <div className={styles.panelHead}>
        <h2>
          {intl.formatMessage({
            id: 'pages.skills.detail.sourceAndDevice',
            defaultMessage: '来源与设备',
          })}
        </h2>
      </div>
      <div className={styles.panelBody}>
        <dl className={styles.sourceList}>
          <div>
            <dt>
              {intl.formatMessage({
                id: 'pages.skills.detail.endpoint',
                defaultMessage: '终端',
              })}
            </dt>
            <dd>
              <DesktopOutlined />{' '}
              {task.endpoint_hostname ||
                intl.formatMessage({
                  id: 'pages.skills.detail.unknownEndpoint',
                  defaultMessage: '未知终端',
                })}
            </dd>
          </div>
          <div>
            <dt>
              {intl.formatMessage({
                id: 'pages.skills.detail.os',
                defaultMessage: '系统',
              })}
            </dt>
            <dd>{task.endpoint_os || '—'}</dd>
          </div>
          <div>
            <dt>
              {intl.formatMessage({
                id: 'pages.skills.detail.status',
                defaultMessage: '状态',
              })}
            </dt>
            <dd>{status}</dd>
          </div>
          <div>
            <dt>Agent</dt>
            <dd>
              {task.agent_product ? productName(task.agent_product) : '—'}
            </dd>
          </div>
          <div>
            <dt>
              {intl.formatMessage({
                id: 'pages.skills.detail.skillPath',
                defaultMessage: 'Skill 路径',
              })}
            </dt>
            <dd>
              <code title={task.source_path}>
                {task.source_path ? shortPath(task.source_path) : '—'}
              </code>
            </dd>
          </div>
          <div>
            <dt>
              {intl.formatMessage({
                id: 'pages.skills.detail.lastObserved',
                defaultMessage: '最近观测',
              })}
            </dt>
            <dd>{lastSeen}</dd>
          </div>
          {disposition !== 'none' && (
            <div>
              <dt>
                {intl.formatMessage({
                  id: 'pages.skills.detail.dispositionStatus',
                  defaultMessage: '处置状态',
                })}
              </dt>
              <dd>
                {dispositionLabels[disposition]}
                {task.disposition?.created_at
                  ? ` · ${new Date(task.disposition.created_at).toLocaleString(intl.locale, { hour12: false })}`
                  : ''}
              </dd>
            </div>
          )}
          {extra > 0 && (
            <div>
              <dt>
                {intl.formatMessage({
                  id: 'pages.skills.detail.coveredEndpoints',
                  defaultMessage: '覆盖终端',
                })}
              </dt>
              <dd>
                {intl.formatMessage(
                  {
                    id: 'pages.skills.detail.coveredEndpointsSummary',
                    defaultMessage: '共 {count} 台，显示最近一次',
                  },
                  { count: task.observation_count },
                )}
              </dd>
            </div>
          )}
        </dl>
      </div>
    </section>
  );
}

export function Coverage({ run }: { run?: Run }) {
  const intl = useIntl();
  const detectors = run?.detectors ?? ['static', 'ai'];
  const ai = aiExecutionDetail(run);
  return (
    <section className={styles.panel}>
      <div className={styles.panelHead}>
        <h2>
          {intl.formatMessage({
            id: 'pages.skills.detail.coverage',
            defaultMessage: '检查覆盖',
          })}
        </h2>
      </div>
      <div className={styles.panelBody}>
        {detectors.map((detector) => {
          const status = run
            ? stageResult(run, detector)
            : {
                label: intl.formatMessage({
                  id: 'pages.skills.detail.pendingAssessment',
                  defaultMessage: '待检测',
                }),
                detail:
                  detector === 'static'
                    ? intl.formatMessage({
                        id: 'pages.skills.detail.staticCoverageDetail',
                        defaultMessage: '危险命令、敏感数据与指令规则',
                      })
                    : intl.formatMessage({
                        id: 'pages.skills.detail.aiCoverageDetail',
                        defaultMessage: '结合上下文理解指令与代码风险',
                      }),
                ok: false,
              };
          return (
            <div className={styles.stage} key={detector}>
              <div className={styles.stageTitle}>
                <span>{detectorName(detector)}</span>
                <Tag
                  color={
                    status.ok
                      ? 'success'
                      : run && !isTerminal(run.state)
                        ? 'processing'
                        : 'default'
                  }
                >
                  {status.label}
                </Tag>
              </div>
              <p className={styles.stageDetail}>{status.detail}</p>
              {detector === 'ai' && ai && ai.rejectedEvidence > 0 && (
                <div className={styles.stageNotice}>
                  <Tag color="warning">
                    {intl.formatMessage(
                      {
                        id: 'pages.skills.detail.rejectedEvidenceTag',
                        defaultMessage: '部分模型证据被丢弃（{count} 条）',
                      },
                      { count: ai.rejectedEvidence },
                    )}
                  </Tag>
                  <span>
                    {intl.formatMessage({
                      id: 'pages.skills.detail.rejectedEvidenceDetail',
                      defaultMessage:
                        '模型给出的引用未通过原文校验，已丢弃该条；其余有效结果已保留。',
                    })}
                  </span>
                </div>
              )}
            </div>
          );
        })}
      </div>
    </section>
  );
}
