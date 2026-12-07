import { ReloadOutlined, SafetyCertificateOutlined } from '@ant-design/icons';
import { getIntl, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Empty,
  Flex,
  Listy,
  Skeleton,
  Space,
  Spin,
  Tag,
  Typography,
} from 'antd';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import {
  isSynchronousJudgment,
  judgmentOriginLabel,
  judgmentToSummary,
  judgmentTriggerKindLabel,
  listAlertJudgments,
  type RuntimeJudgment,
  runAlertJudgment,
  submitJudgmentFeedback,
} from '@/services/axivow/judgments';
import CoveragePanel from './coverage-panel';
import { JudgmentTag, judgmentDisplay, recommendedActionLabel } from './judgment-ui';
import { formatAlertTime } from './model';

/** 手动发起后每 2.5 秒轮询一次，最多约 60 秒；有结果/失败即停止。 */
const POLL_INTERVAL_MS = 2500;
const POLL_TIMEOUT_MS = 60_000;

function statusLabel(): Record<string, string> {
  return {
    succeeded: getIntl().formatMessage({
      id: 'pages.runtime.alerts.judgment.status.succeeded',
      defaultMessage: '已完成',
    }),
    failed: getIntl().formatMessage({
      id: 'pages.runtime.alerts.judgment.status.failed',
      defaultMessage: '失败',
    }),
    undetermined: getIntl().formatMessage({
      id: 'pages.runtime.alerts.judgment.status.undetermined',
      defaultMessage: '不可判定',
    }),
    skipped_budget: getIntl().formatMessage({
      id: 'pages.runtime.alerts.judgment.status.skippedBudget',
      defaultMessage: '预算跳过',
    }),
  };
}

type LoadFailure = {
  message: string;
  code?: string;
  status?: number;
  permission: boolean;
  unavailable: boolean;
};

/** 从 umi request 的错误结构提取状态码/错误码，区分权限与“服务未启用”。 */
function requestFailure(cause: unknown): LoadFailure {
  const error = cause as
    | {
        message?: string;
        status?: number;
        response?: {
          status?: number;
          data?: { code?: string; message?: string };
        };
        data?: { code?: string; message?: string };
      }
    | undefined;
  const code = error?.response?.data?.code ?? error?.data?.code;
  const status = error?.response?.status ?? error?.status;
  const message =
    error?.response?.data?.message ??
    error?.data?.message ??
    error?.message ??
    getIntl().formatMessage({
      id: 'pages.runtime.alerts.judgment.loadFailed',
      defaultMessage: '读取 AI 研判失败',
    });
  return {
    message,
    code,
    status,
    permission: status === 403,
    unavailable: code === 'judgment_unavailable' || status === 503,
  };
}

export default function AlertJudgment({
  alert,
  canRead,
  canRun,
  canTriage,
  runNonce = 0,
}: {
  alert: RuntimeAlert;
  /** 缺少 runtime:judgment_read 时不得发起请求。 */
  canRead: boolean;
  canRun: boolean;
  canTriage: boolean;
  /** 从“告警概览”点击“发起 AI 研判”时递增，用于触发一次轮询。 */
  runNonce?: number;
}) {
  const intl = useIntl();
  const [items, setItems] = useState<RuntimeJudgment[]>([]);
  const [loading, setLoading] = useState(canRead);
  const [failure, setFailure] = useState<LoadFailure | null>(null);
  const [running, setRunning] = useState(false);
  const [polling, setPolling] = useState(false);
  const [timedOut, setTimedOut] = useState(false);

  const requestSeq = useRef(0);
  const aliveRef = useRef(true);
  const pollTimer = useRef<ReturnType<typeof setTimeout> | null>(null);

  const clearPoll = useCallback(() => {
    if (pollTimer.current) {
      clearTimeout(pollTimer.current);
      pollTimer.current = null;
    }
  }, []);

  useEffect(() => {
    aliveRef.current = true;
    return () => {
      aliveRef.current = false;
      clearPoll();
      // 使所有在途请求的结果失效，避免切换告警后旧响应覆盖新状态。
      requestSeq.current += 1;
    };
  }, [clearPoll]);

  const load = useCallback(
    async (surface = true): Promise<RuntimeJudgment[] | null> => {
      if (!canRead) return null;
      const requestId = ++requestSeq.current;
      if (surface) setLoading(true);
      setFailure(null);
      try {
        const data = await listAlertJudgments(alert.alert_id);
        if (!aliveRef.current || requestId !== requestSeq.current) return null;
        setItems(data);
        return data;
      } catch (cause) {
        if (!aliveRef.current || requestId !== requestSeq.current) return null;
        setFailure(requestFailure(cause));
        return null;
      } finally {
        if (surface && aliveRef.current && requestId === requestSeq.current) {
          setLoading(false);
        }
      }
    },
    [alert.alert_id, canRead],
  );

  useEffect(() => {
    if (!canRead) {
      setLoading(false);
      return;
    }
    void load();
  }, [canRead, load]);

  const pollForResult = useCallback(
    (baseline: ReadonlySet<string>, startedAt: number) => {
      const tick = async () => {
        if (!aliveRef.current) return;
        const data = await load(false);
        if (!aliveRef.current) return;
        if (data?.some((item) => !baseline.has(item.judgment_id))) {
          clearPoll();
          setPolling(false);
          setRunning(false);
          setTimedOut(false);
          return;
        }
        if (Date.now() - startedAt >= POLL_TIMEOUT_MS) {
          clearPoll();
          setPolling(false);
          setRunning(false);
          setTimedOut(true);
          return;
        }
        pollTimer.current = setTimeout(() => {
          void tick();
        }, POLL_INTERVAL_MS);
      };
      pollTimer.current = setTimeout(() => {
        void tick();
      }, POLL_INTERVAL_MS);
    },
    [clearPoll, load],
  );

  const run = useCallback(async () => {
    if (!canRead || !canRun) return;
    clearPoll();
    setFailure(null);
    setTimedOut(false);
    setRunning(true);
    setPolling(false);
    const baseline = new Set(items.map((item) => item.judgment_id));
    try {
      await runAlertJudgment(alert.alert_id);
    } catch (cause) {
      if (!aliveRef.current) return;
      setFailure(requestFailure(cause));
      setRunning(false);
      return;
    }
    if (!aliveRef.current) return;
    setPolling(true);
    pollForResult(baseline, Date.now());
  }, [alert.alert_id, canRead, canRun, clearPoll, items, pollForResult]);

  // run 依赖 items，随轮询变化；用 ref 保证同一次点击/切换只触发一轮。
  const runRef = useRef(run);
  useEffect(() => {
    runRef.current = run;
  }, [run]);
  const lastRunNonce = useRef(0);
  useEffect(() => {
    if (!canRead || runNonce <= lastRunNonce.current) return;
    lastRunNonce.current = runNonce;
    void runRef.current();
  }, [canRead, runNonce]);

  const feedback = async (
    judgment: RuntimeJudgment,
    verdict: 'confirmed' | 'false_positive' | 'needs_review' | 'inconclusive',
  ) => {
    try {
      await submitJudgmentFeedback(judgment.judgment_id, { verdict });
      await load();
    } catch (cause) {
      setFailure(requestFailure(cause));
    }
  };

  if (!canRead) {
    return (
      <Alert
        type="warning"
        showIcon
        title={intl.formatMessage({
          id: 'pages.runtime.alerts.judgment.noPermissionTitle',
          defaultMessage: '无权限查看 AI 研判',
        })}
        description={intl.formatMessage({
          id: 'pages.runtime.alerts.judgment.noPermissionNote',
          defaultMessage: '当前账号缺少 runtime:judgment_read 权限。',
        })}
      />
    );
  }

  if (loading) return <Skeleton active paragraph={{ rows: 6 }} />;

  if (failure?.permission) {
    return (
      <Empty
        description={intl.formatMessage({
          id: 'pages.runtime.alerts.judgment.noPermissionEmpty',
          defaultMessage: '无权限查看 AI 研判（runtime:judgment_read）。',
        })}
        image={Empty.PRESENTED_IMAGE_SIMPLE}
      />
    );
  }

  if (failure?.unavailable) {
    return (
      <Empty
        description={intl.formatMessage({
          id: 'pages.runtime.alerts.judgment.unavailable',
          defaultMessage: '研判服务未启用。联系管理员开启 AI 研判后再查看。',
        })}
        image={Empty.PRESENTED_IMAGE_SIMPLE}
      >
        <Button icon={<ReloadOutlined />} onClick={() => void load()}>
          {intl.formatMessage({
            id: 'pages.runtime.alerts.judgment.retry',
            defaultMessage: '重试',
          })}
        </Button>
      </Empty>
    );
  }

  const latest = items[0];
  const latestDisplay = latest
    ? judgmentDisplay(judgmentToSummary(latest))
    : null;
  const headline = latestDisplay
    ? latestDisplay.hasVerdict
      ? intl.formatMessage(
          {
            id: 'pages.runtime.alerts.judgment.headlineVerdict',
            defaultMessage: '模型结论：{label}',
          },
          { label: latestDisplay.label },
        )
      : latestDisplay.label
    : intl.formatMessage({
        id: 'pages.runtime.alerts.judgment.noJudgment',
        defaultMessage: '尚无 AI 研判',
      });
  const evaluated = Boolean(latestDisplay?.hasVerdict);

  return (
    <Flex vertical gap={16}>
      <Flex vertical gap={8}>
        <Space size={6}>
          <SafetyCertificateOutlined
            style={{ color: 'var(--ant-color-primary, #1677ff)' }}
          />
          <Typography.Text strong>
            {intl.formatMessage({
              id: 'pages.runtime.alerts.judgment.title',
              defaultMessage: 'AI 研判',
            })}
          </Typography.Text>
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.alerts.judgment.subtitle',
              defaultMessage: '建议，不是策略决定',
            })}
          </Typography.Text>
        </Space>
        <Typography.Title level={4} style={{ margin: 0 }}>
          {polling
            ? intl.formatMessage({
                id: 'pages.runtime.alerts.judgment.polling',
                defaultMessage: '研判中…',
              })
            : headline}
        </Typography.Title>
        <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
          {intl.formatMessage({
            id: 'pages.runtime.alerts.judgment.intro',
            defaultMessage:
              '研判基于当前告警事件与会话窗口；它不会覆盖策略阻断，也不会把“未发现风险”当成安全。',
          })}
        </Typography.Paragraph>
      </Flex>

      {failure ? (
        <Alert
          type="warning"
          showIcon
          title={failure.message}
          action={
            <Button size="small" onClick={() => void load()}>
              {intl.formatMessage({
                id: 'pages.runtime.alerts.judgment.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      ) : null}

      {polling ? (
        <Space size={8}>
          <Spin size="small" />
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.alerts.judgment.waiting',
              defaultMessage:
                '已提交研判，正在等待结果（每 2.5 秒刷新，最多约 60 秒）。',
            })}
          </Typography.Text>
        </Space>
      ) : null}

      {timedOut ? (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.runtime.alerts.judgment.timedOutTitle',
            defaultMessage: '研判超时',
          })}
          description={intl.formatMessage({
            id: 'pages.runtime.alerts.judgment.timedOutNote',
            defaultMessage: '尚未返回新的研判结果；可稍后刷新或重新发起。',
          })}
        />
      ) : null}

      <Space wrap style={{ marginBottom: 0 }}>
        <Button icon={<ReloadOutlined />} onClick={() => void load()}>
          {intl.formatMessage({
            id: 'pages.runtime.alerts.judgment.refresh',
            defaultMessage: '刷新',
          })}
        </Button>
        {canRun ? (
          <Button
            type="primary"
            loading={running || polling}
            disabled={polling}
            onClick={() => void run()}
          >
            {latest
              ? intl.formatMessage({
                  id: 'pages.runtime.alerts.judgment.rerun',
                  defaultMessage: '重新研判',
                })
              : intl.formatMessage({
                  id: 'pages.runtime.alerts.judgment.run',
                  defaultMessage: '发起 AI 研判',
                })}
          </Button>
        ) : null}
      </Space>

      {!latest ? (
        <Empty
          description={
            polling
              ? intl.formatMessage({
                  id: 'pages.runtime.alerts.judgment.submitted',
                  defaultMessage: '研判任务已提交，等待 Worker 返回结果…',
                })
              : intl.formatMessage({
                  id: 'pages.runtime.alerts.judgment.notGenerated',
                  defaultMessage:
                    '该告警尚未生成 AI 研判。未研判不代表没有风险。',
                })
          }
          image={Empty.PRESENTED_IMAGE_SIMPLE}
        />
      ) : (
        <Flex vertical gap={16}>
          <Card
            size="small"
            title={
              <Space size={8}>
                <Typography.Text type="secondary">01</Typography.Text>
                <Typography.Text strong>
                  {intl.formatMessage({
                    id: 'pages.runtime.alerts.judgment.conclusion',
                    defaultMessage: '结论',
                  })}
                </Typography.Text>
              </Space>
            }
            extra={
              <Space size={4} wrap>
                <JudgmentTag judgment={judgmentToSummary(latest)} />
                <Tag>{statusLabel()[latest.status] ?? latest.status}</Tag>
                <Tag
                  color={isSynchronousJudgment(latest) ? 'blue' : 'geekblue'}
                >
                  {judgmentOriginLabel(latest)}
                </Tag>
                <Tag>{judgmentTriggerKindLabel(latest.trigger_kind)}</Tag>
                {latest.shadow ? (
                  <Tag color="purple">
                    {intl.formatMessage({
                      id: 'pages.runtime.alerts.judgment.shadow',
                      defaultMessage: '影子',
                    })}
                  </Tag>
                ) : null}
              </Space>
            }
          >
            <Flex vertical gap={12}>
              {latestDisplay?.failed ? (
                <Alert
                  type={latest.status === 'failed' ? 'error' : 'warning'}
                  showIcon
                  title={intl.formatMessage({
                    id: 'pages.runtime.alerts.judgment.failedTitle',
                    defaultMessage: '研判失败',
                  })}
                  description={
                    latest.error_code
                      ? intl.formatMessage(
                          {
                            id: 'pages.runtime.alerts.judgment.failedWithCode',
                            defaultMessage:
                              '失败原因：{code}。失败结果不能作为安全或风险结论。',
                          },
                          { code: latest.error_code },
                        )
                      : intl.formatMessage({
                          id: 'pages.runtime.alerts.judgment.failedNoCode',
                          defaultMessage:
                            '未上报失败原因；失败结果不能作为安全或风险结论。',
                        })
                  }
                />
              ) : latest.status === 'undetermined' ? (
                <Alert
                  type="warning"
                  showIcon
                  title={intl.formatMessage({
                    id: 'pages.runtime.alerts.judgment.undeterminedTitle',
                    defaultMessage: '不可判定',
                  })}
                  description={intl.formatMessage({
                    id: 'pages.runtime.alerts.judgment.undeterminedNote',
                    defaultMessage:
                      '模型无法给出确定结论；不可判定不代表没有风险。',
                  })}
                />
              ) : latest.status === 'skipped_budget' ? (
                <Alert
                  type="warning"
                  showIcon
                  title={intl.formatMessage({
                    id: 'pages.runtime.alerts.judgment.skippedBudgetTitle',
                    defaultMessage: '预算跳过',
                  })}
                  description={intl.formatMessage({
                    id: 'pages.runtime.alerts.judgment.skippedBudgetNote',
                    defaultMessage:
                      '研判预算不足，本次未执行；跳过不代表没有风险。',
                  })}
                />
              ) : null}
              {evaluated ? (
                <Descriptions
                  column={{ xs: 1, sm: 2 }}
                  size="small"
                  bordered
                  items={[
                    {
                      key: 'risk',
                      label: intl.formatMessage({
                        id: 'pages.runtime.alerts.judgment.riskScore',
                        defaultMessage: '风险分',
                      }),
                      children: `${latest.risk_score}/100`,
                    },
                    {
                      key: 'confidence',
                      label: intl.formatMessage({
                        id: 'pages.runtime.alerts.judgment.confidence',
                        defaultMessage: '置信度',
                      }),
                      children: latest.confidence.toFixed(2),
                    },
                    {
                      key: 'action',
                      label: intl.formatMessage({
                        id: 'pages.runtime.alerts.judgment.recommendedAction',
                        defaultMessage: '建议处置',
                      }),
                      children:
                        latest.recommended_action
                          ? recommendedActionLabel(latest.recommended_action)
                          : intl.formatMessage({
                              id: 'pages.runtime.alerts.judgment.notProvided',
                              defaultMessage: '未提供',
                            }),
                    },
                    {
                      key: 'origin',
                      label: intl.formatMessage({
                        id: 'pages.runtime.alerts.judgment.origin',
                        defaultMessage: '研判来源',
                      }),
                      children: judgmentOriginLabel(latest),
                    },
                    {
                      key: 'trigger',
                      label: intl.formatMessage({
                        id: 'pages.runtime.alerts.judgment.trigger',
                        defaultMessage: '触发方式',
                      }),
                      children: judgmentTriggerKindLabel(latest.trigger_kind),
                    },
                    {
                      key: 'model',
                      label: intl.formatMessage({
                        id: 'pages.runtime.alerts.judgment.model',
                        defaultMessage: '模型',
                      }),
                      children:
                        latest.model_profile ||
                        intl.formatMessage({
                          id: 'pages.runtime.alerts.judgment.defaultProfile',
                          defaultMessage: '默认 profile',
                        }),
                    },
                    {
                      key: 'prompt',
                      label: intl.formatMessage({
                        id: 'pages.runtime.alerts.judgment.promptVersion',
                        defaultMessage: '提示词版本',
                      }),
                      children:
                        latest.prompt_version ||
                        intl.formatMessage({
                          id: 'pages.runtime.alerts.common.notReported',
                          defaultMessage: '未上报',
                        }),
                    },
                    {
                      key: 'latency',
                      label: intl.formatMessage({
                        id: 'pages.runtime.alerts.judgment.latency',
                        defaultMessage: '耗时',
                      }),
                      children: `${latest.latency_ms}ms`,
                    },
                    {
                      key: 'tokens',
                      label: intl.formatMessage({
                        id: 'pages.runtime.alerts.judgment.tokens',
                        defaultMessage: 'Token',
                      }),
                      children: `${latest.input_tokens} / ${latest.output_tokens}`,
                    },
                  ]}
                />
              ) : null}
              {latest.rationale ? (
                <Typography.Paragraph style={{ margin: 0 }}>
                  {latest.rationale}
                </Typography.Paragraph>
              ) : null}
            </Flex>
          </Card>

          <Card
            size="small"
            title={
              <Space size={8}>
                <Typography.Text type="secondary">02</Typography.Text>
                <Typography.Text strong>
                  {intl.formatMessage({
                    id: 'pages.runtime.alerts.judgment.evidence',
                    defaultMessage: '证据',
                  })}
                </Typography.Text>
              </Space>
            }
          >
            <Flex vertical gap={8}>
              {latest.evidence.length ? (
                <Listy
                  items={latest.evidence}
                  rowKey={(item) => `${item.event_id}-${item.quote}`}
                  itemRender={(item) => (
                    <Flex vertical gap={4}>
                      <Typography.Text code>{item.event_id}</Typography.Text>
                      <Typography.Paragraph
                        style={{ margin: 0, whiteSpace: 'pre-wrap' }}
                      >
                        {item.quote}
                      </Typography.Paragraph>
                    </Flex>
                  )}
                />
              ) : (
                <Typography.Text type="secondary">
                  {latestDisplay?.failed
                    ? intl.formatMessage({
                        id: 'pages.runtime.alerts.judgment.failedNoEvidence',
                        defaultMessage: '研判失败，未产生可回查的证据。',
                      })
                    : intl.formatMessage({
                        id: 'pages.runtime.alerts.judgment.noEvidence',
                        defaultMessage:
                          '没有通过回查的证据；结论不可作为阻断依据。',
                      })}
                </Typography.Text>
              )}
              <Typography.Text type="secondary">
                {intl.formatMessage(
                  {
                    id: 'pages.runtime.alerts.judgment.contextHash',
                    defaultMessage: '上下文哈希：{hash} · 生成于 {time}',
                  },
                  {
                    hash:
                      latest.context_hash ||
                      intl.formatMessage({
                        id: 'pages.runtime.alerts.common.notReported',
                        defaultMessage: '未上报',
                      }),
                    time: formatAlertTime(latest.created_at),
                  },
                )}
              </Typography.Text>
            </Flex>
          </Card>

          <Card
            size="small"
            title={
              <Space size={8}>
                <Typography.Text type="secondary">03</Typography.Text>
                <Typography.Text strong>
                  {intl.formatMessage({
                    id: 'pages.runtime.alerts.judgment.coverage',
                    defaultMessage: '上下文覆盖',
                  })}
                </Typography.Text>
              </Space>
            }
          >
            <CoveragePanel judgment={latest} />
          </Card>

          <Card
            size="small"
            title={
              <Space size={8}>
                <Typography.Text type="secondary">04</Typography.Text>
                <Typography.Text strong>
                  {intl.formatMessage({
                    id: 'pages.runtime.alerts.judgment.manualConfirm',
                    defaultMessage: '人工确认',
                  })}
                </Typography.Text>
              </Space>
            }
          >
            {!evaluated ? (
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.runtime.alerts.judgment.nothingToConfirm',
                  defaultMessage:
                    '当前没有可确认的模型结论；研判失败/不可判定不产生人工确认项。',
                })}
              </Typography.Text>
            ) : canTriage ? (
              <Space wrap>
                <Button onClick={() => void feedback(latest, 'confirmed')}>
                  {intl.formatMessage({
                    id: 'pages.runtime.alerts.judgment.confirmRisk',
                    defaultMessage: '确认风险',
                  })}
                </Button>
                <Button onClick={() => void feedback(latest, 'false_positive')}>
                  {intl.formatMessage({
                    id: 'pages.runtime.alerts.judgment.falsePositive',
                    defaultMessage: '误报',
                  })}
                </Button>
                <Button onClick={() => void feedback(latest, 'needs_review')}>
                  {intl.formatMessage({
                    id: 'pages.runtime.alerts.judgment.needsReview',
                    defaultMessage: '需复核',
                  })}
                </Button>
              </Space>
            ) : (
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.runtime.alerts.judgment.noTriagePermission',
                  defaultMessage: '当前账号没有处置权限。',
                })}
              </Typography.Text>
            )}
          </Card>
        </Flex>
      )}
    </Flex>
  );
}
