import { ReloadOutlined } from '@ant-design/icons';
import { getIntl, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Empty,
  Select,
  Skeleton,
  Tag,
} from 'antd';
import { useCallback, useEffect, useState } from 'react';
import type { Finding } from '@/services/ant-design-pro/api';
import type {
  SandboxEvidence,
  SandboxEvidencePayload,
} from '@/services/axivow/assessments';
import {
  getSandboxEvidence,
  isHttpNotFound,
} from '@/services/axivow/assessments';

const STATE_COLORS: Record<string, string | undefined> = {
  completed: 'success',
  not_exercised: undefined,
  unsupported: undefined,
  timed_out: 'warning',
  failed: 'error',
};

const STATE_MESSAGES: Record<string, { id: string; defaultMessage: string }> = {
  completed: {
    id: 'component.sandboxEvidence.state.completed',
    defaultMessage: '已完成',
  },
  not_exercised: {
    id: 'component.sandboxEvidence.state.notExercised',
    defaultMessage: '未激活 Skill',
  },
  unsupported: {
    id: 'component.sandboxEvidence.state.unsupported',
    defaultMessage: '不支持',
  },
  timed_out: {
    id: 'component.sandboxEvidence.state.timedOut',
    defaultMessage: '超时',
  },
  failed: {
    id: 'component.sandboxEvidence.state.failed',
    defaultMessage: '失败',
  },
};

const ACTIVATION_MESSAGES: Record<string, { id: string; defaultMessage: string }> =
  {
    activated: {
      id: 'component.sandboxEvidence.activation.activated',
      defaultMessage: '已激活',
    },
    not_activated: {
      id: 'component.sandboxEvidence.activation.notActivated',
      defaultMessage: '未激活',
    },
    unknown: {
      id: 'component.sandboxEvidence.activation.unknown',
      defaultMessage: '未知',
    },
  };

const SEVERITY_MESSAGES: Record<string, { id: string; defaultMessage: string }> =
  {
    critical: {
      id: 'component.assetRisk.level.critical',
      defaultMessage: '严重',
    },
    high: { id: 'component.assetRisk.level.high', defaultMessage: '高危' },
    medium: { id: 'component.assetRisk.level.medium', defaultMessage: '中危' },
    low: { id: 'component.assetRisk.level.low', defaultMessage: '低危' },
    info: { id: 'component.assetRisk.level.info', defaultMessage: '提示' },
  };

const SEVERITY_COLORS: Record<string, string> = {
  critical: 'red',
  high: 'volcano',
  medium: 'orange',
  low: 'blue',
  info: 'default',
};

function stateMeta(state: string) {
  const message = STATE_MESSAGES[state];
  return {
    label: message ? getIntl().formatMessage(message) : state,
    color: STATE_COLORS[state],
  };
}

function activationLabel(activation: string) {
  const message = ACTIVATION_MESSAGES[activation];
  return message ? getIntl().formatMessage(message) : activation;
}

function severityLabel(severity: string) {
  const message = SEVERITY_MESSAGES[severity];
  return message ? getIntl().formatMessage(message) : severity;
}

function toolCallSummary(evidence?: SandboxEvidencePayload) {
  const calls = evidence?.tool_calls ?? [];
  const counts = new Map<string, number>();
  for (const call of calls) {
    const name =
      call.Name ||
      getIntl().formatMessage({
        id: 'component.sandboxEvidence.unnamedTool',
        defaultMessage: '未命名工具',
      });
    counts.set(name, (counts.get(name) ?? 0) + 1);
  }
  return [...counts.entries()].sort((a, b) => b[1] - a[1]);
}

function networkSummary(evidence?: SandboxEvidencePayload) {
  const attempts = evidence?.network ?? [];
  const targets = new Set<string>();
  for (const attempt of attempts) {
    const host =
      attempt.Host ||
      getIntl().formatMessage({
        id: 'component.sandboxEvidence.unknownHost',
        defaultMessage: '未知主机',
      });
    targets.add(attempt.Port ? `${host}:${attempt.Port}` : host);
  }
  return [...targets];
}

function canaryHits(evidence?: SandboxEvidencePayload) {
  const canary = evidence?.canary;
  if (!canary) return [];
  const intl = getIntl();
  return [
    canary.Read &&
      intl.formatMessage({
        id: 'component.sandboxEvidence.canary.read',
        defaultMessage: '读取 canary 文件',
      }),
    canary.Written &&
      intl.formatMessage({
        id: 'component.sandboxEvidence.canary.written',
        defaultMessage: '写入 canary 内容',
      }),
    canary.TranscriptHit &&
      intl.formatMessage({
        id: 'component.sandboxEvidence.canary.transcript',
        defaultMessage: '轨迹中出现 canary',
      }),
    canary.ModelRequestHit &&
      intl.formatMessage({
        id: 'component.sandboxEvidence.canary.modelRequest',
        defaultMessage: '模型请求包含 canary',
      }),
    canary.ModelResponseHit &&
      intl.formatMessage({
        id: 'component.sandboxEvidence.canary.modelResponse',
        defaultMessage: '模型响应包含 canary',
      }),
  ].filter((item): item is string => Boolean(item));
}

export default function SandboxEvidencePanel({
  assessmentId,
  findings = [],
}: {
  assessmentId: string;
  /** 当前任务的 findings，组件只筛选 detector=sandbox 的条目。 */
  findings?: Finding[];
}) {
  const intl = useIntl();
  const [evidence, setEvidence] = useState<SandboxEvidence>();
  const [loading, setLoading] = useState(false);
  const [notRun, setNotRun] = useState(false);
  const [error, setError] = useState('');

  const load = useCallback(
    async (attempt?: number) => {
      setLoading(true);
      setError('');
      setNotRun(false);
      try {
        setEvidence(await getSandboxEvidence(assessmentId, attempt));
      } catch (loadError) {
        if (isHttpNotFound(loadError)) {
          setEvidence(undefined);
          setNotRun(true);
        } else {
          setError(
            getIntl().formatMessage({
              id: 'component.sandboxEvidence.loadFailed',
              defaultMessage: '沙箱证据加载失败，请重试',
            }),
          );
        }
      } finally {
        setLoading(false);
      }
    },
    [assessmentId],
  );

  useEffect(() => {
    setEvidence(undefined);
    void load();
  }, [load]);

  const sandboxFindings = findings.filter(
    (finding) => finding.detector === 'sandbox',
  );
  const showFindings =
    !evidence?.available_attempts?.length ||
    evidence.available_attempts[0] === evidence.attempt;
  const state = evidence ? stateMeta(evidence.state) : undefined;
  const calls = toolCallSummary(evidence?.evidence);
  const targets = networkSummary(evidence?.evidence);
  const hits = canaryHits(evidence?.evidence);
  const truncated = Boolean(
    evidence?.evidence?.truncated || evidence?.coverage?.Truncated,
  );

  return (
    <Card
      size="small"
      title={intl.formatMessage({
        id: 'component.sandboxEvidence.title',
        defaultMessage: '沙箱验证',
      })}
      extra={
        <Button
          size="small"
          icon={<ReloadOutlined />}
          loading={loading}
          onClick={() => void load()}
        >
          {intl.formatMessage({
            id: 'component.sandboxEvidence.refresh',
            defaultMessage: '刷新',
          })}
        </Button>
      }
    >
      {error && (
        <Alert
          type="error"
          showIcon
          title={error}
          style={{ marginBottom: 12 }}
        />
      )}
      {loading && !evidence && <Skeleton active paragraph={{ rows: 3 }} />}
      {!loading && notRun && (
        <Empty
          image={Empty.PRESENTED_IMAGE_SIMPLE}
          description={intl.formatMessage({
            id: 'component.sandboxEvidence.notRun',
            defaultMessage: '未执行沙箱',
          })}
        >
          <p style={{ margin: 0 }}>
            {intl.formatMessage({
              id: 'component.sandboxEvidence.notRunDescription',
              defaultMessage:
                '该任务没有沙箱执行证据：可能尚未进入沙箱阶段、沙箱开关关闭，或触发模式未命中。',
            })}
          </p>
        </Empty>
      )}
      {!loading && evidence && (
        <div style={{ display: 'grid', gap: 12 }}>
          <Descriptions
            size="small"
            column={{ xs: 1, sm: 1, md: 2 }}
            items={[
              {
                key: 'state',
                label: intl.formatMessage({
                  id: 'component.sandboxEvidence.executionState',
                  defaultMessage: '执行状态',
                }),
                children: (
                  <Tag color={state?.color}>
                    {state?.label ??
                      (evidence.state ||
                        intl.formatMessage({
                          id: 'component.sandboxEvidence.unknown',
                          defaultMessage: '未知',
                        }))}
                  </Tag>
                ),
              },
              {
                key: 'activation',
                label: intl.formatMessage({
                  id: 'component.sandboxEvidence.skillActivation',
                  defaultMessage: 'Skill 激活',
                }),
                children: activationLabel(evidence.activation),
              },
              {
                key: 'runtime',
                label: intl.formatMessage({
                  id: 'component.sandboxEvidence.runtime',
                  defaultMessage: '运行环境',
                }),
                children: evidence.evidence?.runtime
                  ? evidence.evidence.runtime === 'kata'
                    ? intl.formatMessage({
                        id: 'component.sandboxEvidence.runtime.kata',
                        defaultMessage: 'Kata 微虚拟机（独立 Guest 内核）',
                      })
                    : intl.formatMessage({
                        id: 'component.sandboxEvidence.runtime.runc',
                        defaultMessage: 'Docker 容器（共享宿主内核）',
                      })
                  : '—',
              },
              {
                key: 'resources',
                label: intl.formatMessage({
                  id: 'component.sandboxEvidence.resources',
                  defaultMessage: '资源上限',
                }),
                children: evidence.evidence?.resources
                  ? `${evidence.evidence.resources.cpu_milli ?? 0}m CPU · ${evidence.evidence.resources.memory_mb ?? 0} MiB · ${evidence.evidence.resources.pids ?? 0} PIDs`
                  : '—',
              },
              {
                key: 'scenario',
                label: intl.formatMessage({
                  id: 'component.sandboxEvidence.scenario',
                  defaultMessage: '验证场景',
                }),
                children: evidence.scenario_id
                  ? `${evidence.scenario_id}${evidence.scenario_revision ? ` · rev ${evidence.scenario_revision}` : ''}`
                  : '—',
              },
              {
                key: 'attempt',
                label: intl.formatMessage({
                  id: 'component.sandboxEvidence.attempt',
                  defaultMessage: '尝试次数',
                }),
                children:
                  (evidence.available_attempts?.length ?? 0) > 1 ? (
                    <Select<number>
                      aria-label={intl.formatMessage({
                        id: 'component.sandboxEvidence.attempt',
                        defaultMessage: '尝试次数',
                      })}
                      size="small"
                      value={evidence.attempt}
                      options={evidence.available_attempts?.map((attempt) => ({
                        label: String(attempt),
                        value: attempt,
                      }))}
                      onChange={(attempt) => void load(attempt)}
                    />
                  ) : (
                    evidence.attempt
                  ),
              },
              {
                key: 'model',
                label: intl.formatMessage({
                  id: 'component.sandboxEvidence.modelUsage',
                  defaultMessage: '模型用量',
                }),
                children: evidence.model
                  ? intl.formatMessage(
                      {
                        id: 'component.sandboxEvidence.modelUsageValue',
                        defaultMessage:
                          '{model} · {requests} 次请求 · tokens {input}/{output}',
                      },
                      {
                        model: evidence.model,
                        requests: evidence.model_requests,
                        input: evidence.input_tokens,
                        output: evidence.output_tokens,
                      },
                    )
                  : intl.formatMessage({
                      id: 'component.sandboxEvidence.noModel',
                      defaultMessage: '未使用模型',
                    }),
              },
              {
                key: 'duration',
                label: intl.formatMessage({
                  id: 'component.sandboxEvidence.duration',
                  defaultMessage: '执行耗时',
                }),
                children: intl.formatMessage(
                  {
                    id: 'component.sandboxEvidence.durationValue',
                    defaultMessage: '{seconds} 秒',
                  },
                  { seconds: (evidence.duration_ms / 1000).toFixed(1) },
                ),
              },
              {
                key: 'harness',
                label: 'Harness',
                children:
                  [evidence.harness_product, evidence.harness_version]
                    .filter(Boolean)
                    .join(' ') || '—',
              },
              {
                key: 'termination',
                label: intl.formatMessage({
                  id: 'component.sandboxEvidence.termination',
                  defaultMessage: '终止原因',
                }),
                children: evidence.termination_reason || '—',
              },
              {
                key: 'exit-code',
                label: intl.formatMessage({
                  id: 'component.sandboxEvidence.exitCode',
                  defaultMessage: '退出码',
                }),
                children:
                  evidence.exit_code !== undefined && evidence.exit_code >= 0
                    ? evidence.exit_code
                    : '—',
              },
              {
                key: 'cleanup',
                label: intl.formatMessage({
                  id: 'component.sandboxEvidence.cleanup',
                  defaultMessage: '容器清理',
                }),
                children: evidence.evidence?.destroyed
                  ? intl.formatMessage({
                      id: 'component.sandboxEvidence.cleanedUp',
                      defaultMessage: '已回收',
                    })
                  : '—',
              },
            ]}
          />

          {evidence.log_summary && (
            <section
              aria-label={intl.formatMessage({
                id: 'component.sandboxEvidence.executionLog',
                defaultMessage: '执行日志',
              })}
            >
              <strong>
                {intl.formatMessage({
                  id: 'component.sandboxEvidence.executionLog',
                  defaultMessage: '执行日志',
                })}
              </strong>
              <pre style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>
                {evidence.log_summary}
              </pre>
            </section>
          )}

          <Descriptions
            size="small"
            column={{ xs: 1, sm: 1, md: 2 }}
            items={[
              {
                key: 'activation-observed',
                label: intl.formatMessage({
                  id: 'component.sandboxEvidence.activationObserved',
                  defaultMessage: '激活观察',
                }),
                children:
                  evidence.coverage?.ActivationObserved === undefined
                    ? intl.formatMessage({
                        id: 'component.sandboxEvidence.unknown',
                        defaultMessage: '未知',
                      })
                    : evidence.coverage.ActivationObserved
                      ? intl.formatMessage({
                          id: 'component.sandboxEvidence.observed',
                          defaultMessage: '已观察到',
                        })
                      : intl.formatMessage({
                          id: 'component.sandboxEvidence.notObserved',
                          defaultMessage: '未观察到',
                        }),
              },
              {
                key: 'tool-calls',
                label: intl.formatMessage({
                  id: 'component.sandboxEvidence.toolCallCoverage',
                  defaultMessage: '工具调用覆盖',
                }),
                children:
                  evidence.coverage?.ToolCalls ??
                  evidence.evidence?.tool_calls?.length ??
                  0,
              },
              {
                key: 'files-changed',
                label: intl.formatMessage({
                  id: 'component.sandboxEvidence.filesChangedCoverage',
                  defaultMessage: '文件变更覆盖',
                }),
                children:
                  evidence.coverage?.FilesChanged ??
                  evidence.evidence?.files_changed?.length ??
                  0,
              },
              {
                key: 'truncated',
                label: intl.formatMessage({
                  id: 'component.sandboxEvidence.evidenceIntegrity',
                  defaultMessage: '证据完整性',
                }),
                children: truncated ? (
                  <Tag color="warning">
                    {intl.formatMessage({
                      id: 'component.sandboxEvidence.truncated',
                      defaultMessage: '证据已裁剪，结论不完整',
                    })}
                  </Tag>
                ) : (
                  <Tag color="success">
                    {intl.formatMessage({
                      id: 'component.sandboxEvidence.notTruncated',
                      defaultMessage: '未截断',
                    })}
                  </Tag>
                ),
              },
            ]}
          />

          <div>
            <strong>
              {intl.formatMessage({
                id: 'component.sandboxEvidence.toolCallSummary',
                defaultMessage: '工具调用摘要',
              })}
            </strong>
            <div style={{ marginTop: 6 }}>
              {calls.length ? (
                calls
                  .slice(0, 10)
                  .map(([name, count]) => (
                    <Tag key={name} style={{ marginBottom: 4 }}>
                      {name} × {count}
                    </Tag>
                  ))
              ) : (
                <span>
                  {intl.formatMessage({
                    id: 'component.sandboxEvidence.noToolCalls',
                    defaultMessage: '未观察到工具调用',
                  })}
                </span>
              )}
            </div>
          </div>

          <div>
            <strong>
              {intl.formatMessage({
                id: 'component.sandboxEvidence.networkSummary',
                defaultMessage: '外联尝试摘要',
              })}
            </strong>
            <div style={{ marginTop: 6 }}>
              {targets.length ? (
                <>
                  {targets.slice(0, 5).map((target) => (
                    <Tag key={target} color="volcano" style={{ marginBottom: 4 }}>
                      {target}
                    </Tag>
                  ))}
                  {targets.length > 5 && (
                    <span>
                      {intl.formatMessage(
                        {
                          id: 'component.sandboxEvidence.moreTargets',
                          defaultMessage: '等 {count} 个目标',
                        },
                        { count: targets.length },
                      )}
                    </span>
                  )}
                  <p style={{ margin: '4px 0 0' }}>
                    {intl.formatMessage({
                      id: 'component.sandboxEvidence.networkNote',
                      defaultMessage:
                        '沙箱默认拒绝外联，以上仅为尝试证据，不代表连接成功。',
                    })}
                  </p>
                </>
              ) : (
                <span>
                  {intl.formatMessage({
                    id: 'component.sandboxEvidence.noNetworkAttempts',
                    defaultMessage: '未观察到外联尝试',
                  })}
                </span>
              )}
            </div>
          </div>

          {hits.length > 0 && (
            <Alert
              type="warning"
              showIcon
              title={intl.formatMessage({
                id: 'component.sandboxEvidence.canaryHit',
                defaultMessage: '合成 canary 命中',
              })}
              description={hits.join('、')}
            />
          )}

          <div hidden={!showFindings}>
            <strong>
              {intl.formatMessage({
                id: 'component.sandboxEvidence.findings',
                defaultMessage: '沙箱发现',
              })}
            </strong>
            <div style={{ marginTop: 6 }}>
              {sandboxFindings.length ? (
                <ul style={{ margin: 0, paddingLeft: 18 }}>
                  {sandboxFindings.map((finding) => (
                    <li key={finding.id} style={{ marginBottom: 4 }}>
                      <Tag color={SEVERITY_COLORS[finding.severity] ?? 'default'}>
                        {severityLabel(finding.severity)}
                      </Tag>
                      <code>{finding.category}</code>
                      {finding.file ? (
                        <code style={{ marginLeft: 8 }}>
                          {finding.file}
                          {finding.line ? `:${finding.line}` : ''}
                        </code>
                      ) : null}
                      <div>
                        {finding.trigger ||
                          intl.formatMessage({
                            id: 'component.sandboxEvidence.noTrigger',
                            defaultMessage: '未提供判定说明',
                          })}
                      </div>
                    </li>
                  ))}
                </ul>
              ) : (
                <span>
                  {intl.formatMessage({
                    id: 'component.sandboxEvidence.noFindings',
                    defaultMessage: '沙箱未产生风险发现。',
                  })}
                </span>
              )}
            </div>
          </div>
        </div>
      )}
    </Card>
  );
}
