import { ReloadOutlined, SafetyCertificateOutlined } from '@ant-design/icons';
import { getIntl, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Col,
  Collapse,
  Empty,
  Flex,
  Row,
  Skeleton,
  Space,
  Tag,
  Typography,
} from 'antd';
import {
  type ReactNode,
  useCallback,
  useEffect,
  useRef,
  useState,
} from 'react';
import {
  formatConfidence,
  judgmentDisplay,
  recommendedActionLabel,
} from '@/pages/runtime/alerts/judgment-ui';
import { formatAlertTime } from '@/pages/runtime/alerts/model';
import {
  judgmentToSummary,
  judgmentTriggerKindLabel,
  listSessionJudgments,
  type RuntimeJudgment,
  type SessionJudgmentsResponse,
} from '@/services/axivow/judgments';

/** 会话研判一页最多展示的条数；与后端 limit 契约一致。 */
const SESSION_JUDGMENT_LIMIT = 100;

/** 高风险阈值：最高风险分达到该值或出现恶意结论时给出明确警示。 */
const HIGH_RISK_SCORE = 70;

export type SessionRiskSummary = {
  count: number;
  maxRiskScore: number;
  latestVerdict?: string;
  latestAt?: string;
};

/**
 * 按研判时间倒序排列（最新在前）。事件时间来自研判的 created_at；缺失时
 * 保持原始顺序稳定，不猜测事件先后。
 */
export function sortSessionJudgments(
  items: readonly RuntimeJudgment[],
): RuntimeJudgment[] {
  return [...items].sort((left, right) => {
    const byTime = (right.created_at ?? '').localeCompare(
      left.created_at ?? '',
    );
    if (byTime !== 0) return byTime;
    return (right.judgment_id ?? '').localeCompare(left.judgment_id ?? '');
  });
}

/** 优先使用后端摘要；摘要缺失时按返回条目推导，避免伪造 0 次研判。 */
export function summarizeSessionRisk(
  data: SessionJudgmentsResponse | null,
): SessionRiskSummary {
  const items = data?.items ?? [];
  const latest = sortSessionJudgments(items)[0];
  const maxFromItems = items.reduce(
    (max, item) =>
      Math.max(
        max,
        typeof item.risk_score === 'number' && Number.isFinite(item.risk_score)
          ? item.risk_score
          : 0,
      ),
    0,
  );
  const summary = data?.summary;
  return {
    count:
      typeof summary?.count === 'number' && Number.isFinite(summary.count)
        ? summary.count
        : items.length,
    maxRiskScore:
      typeof summary?.max_risk_score === 'number' &&
      Number.isFinite(summary.max_risk_score)
        ? summary.max_risk_score
        : maxFromItems,
    latestVerdict: summary?.latest_verdict || latest?.verdict,
    latestAt: summary?.latest_at || latest?.created_at,
  };
}

/** 风险分同时用颜色和文字表达，不能只靠颜色区分。 */
export function riskScoreMeta(score: number): {
  color: string;
  label: string;
} {
  if (!Number.isFinite(score) || score < 0) {
    return {
      color: 'default',
      label: msg('risk.notReported', '未上报'),
    };
  }
  if (score >= HIGH_RISK_SCORE)
    return { color: 'red', label: msg('risk.high', '高风险') };
  if (score >= 40)
    return { color: 'orange', label: msg('risk.medium', '中风险') };
  if (score > 0) return { color: 'gold', label: msg('risk.low', '低风险') };
  return { color: 'default', label: msg('risk.zero', '0 分') };
}

/** 触发方式：会话事件为持续研判，策略命中为告警研判。 */
export function sessionJudgmentTriggerLabel(kind?: string): string {
  if (kind === 'session_event') return msg('trigger.sessionEvent', '会话事件');
  if (kind === 'policy_decision')
    return msg('trigger.alertJudgment', '告警研判');
  return judgmentTriggerKindLabel(kind);
}

export function hasHighRisk(
  summary: SessionRiskSummary,
  items: readonly RuntimeJudgment[],
): boolean {
  return (
    summary.maxRiskScore >= HIGH_RISK_SCORE ||
    items.some(
      (item) => item.status === 'succeeded' && item.verdict === 'malicious',
    )
  );
}

/** 摘要中的最新结论；未知值不套用“不可判定”，原样展示为未上报。 */
function latestVerdictDisplay(verdict?: string) {
  if (
    verdict !== 'benign' &&
    verdict !== 'suspicious' &&
    verdict !== 'malicious' &&
    verdict !== 'undetermined'
  ) {
    return null;
  }
  return judgmentDisplay({
    judgment_id: 'session-ai-risk-summary',
    status: 'succeeded',
    verdict,
    risk_score: 0,
    confidence: 0,
    trigger_kind: 'session_event',
    shadow: true,
    created_at: '',
    stale: false,
  });
}

type LoadFailure = {
  message: string;
  code?: string;
  status?: number;
  permission: boolean;
  unavailable: boolean;
};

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
    msg('loadFailed', '读取会话 AI 研判失败');
  return {
    message,
    code,
    status,
    permission: status === 403,
    unavailable: code === 'judgment_unavailable' || status === 503,
  };
}

function JudgmentLabel({ judgment }: { judgment: RuntimeJudgment }) {
  const intl = useIntl();
  const display = judgmentDisplay(judgmentToSummary(judgment));
  return (
    <Flex justify="space-between" align="center" gap={8} wrap>
      <Typography.Text type="secondary">
        {formatAlertTime(judgment.created_at)}
      </Typography.Text>
      <Space size={6} wrap>
        <Tag color={display.color}>{display.label}</Tag>
        {display.hasVerdict ? (
          <Tag color={riskScoreMeta(judgment.risk_score).color}>
            {intl.formatMessage(
              {
                id: 'pages.runtime.sessionDetail.aiRisk.riskScoreTag',
                defaultMessage: '风险 {score}/100',
              },
              { score: judgment.risk_score },
            )}
          </Tag>
        ) : null}
        <Tag>
          {intl.formatMessage(
            {
              id: 'pages.runtime.sessionDetail.aiRisk.confidenceTag',
              defaultMessage: '置信度 {confidence}',
            },
            { confidence: formatConfidence(judgment.confidence) },
          )}
        </Tag>
        <Tag>
          {intl.formatMessage(
            {
              id: 'pages.runtime.sessionDetail.aiRisk.controlPointTag',
              defaultMessage: '控制点 {controlPoint}',
            },
            {
              controlPoint:
                judgment.control_point ||
                intl.formatMessage({
                  id: 'pages.runtime.sessionDetail.common.notReported',
                  defaultMessage: '未上报',
                }),
            },
          )}
        </Tag>
        <Tag>{sessionJudgmentTriggerLabel(judgment.trigger_kind)}</Tag>
        {judgment.shadow ? (
          <Tag color="purple">
            {intl.formatMessage({
              id: 'pages.runtime.sessionDetail.aiRisk.shadow',
              defaultMessage: '影子',
            })}
          </Tag>
        ) : null}
      </Space>
    </Flex>
  );
}

function JudgmentDetail({ judgment }: { judgment: RuntimeJudgment }) {
  const intl = useIntl();
  const display = judgmentDisplay(judgmentToSummary(judgment));
  return (
    <Flex vertical gap="small">
      <div>
        <Typography.Text strong>
          {intl.formatMessage({
            id: 'pages.runtime.sessionDetail.aiRisk.rationale',
            defaultMessage: '研判理由',
          })}
        </Typography.Text>
        <Typography.Paragraph style={{ marginBottom: 0 }}>
          {judgment.rationale?.trim() ||
            intl.formatMessage({
              id: 'pages.runtime.sessionDetail.aiRisk.noRationale',
              defaultMessage: '未提供研判理由。',
            })}
        </Typography.Paragraph>
      </div>
      <div>
        <Typography.Text strong>
          {intl.formatMessage({
            id: 'pages.runtime.sessionDetail.aiRisk.evidence',
            defaultMessage: '证据',
          })}
        </Typography.Text>
        {judgment.evidence?.length ? (
          <ul style={{ margin: '8px 0 0', paddingLeft: 18 }}>
            {judgment.evidence.map((item) => (
              <li
                key={`${judgment.judgment_id}-${item.event_id}-${item.quote}`}
              >
                <Typography.Text code>{item.event_id}</Typography.Text>
                <pre
                  style={{
                    margin: '4px 0 0',
                    whiteSpace: 'pre-wrap',
                    wordBreak: 'break-all',
                  }}
                >
                  {item.quote}
                </pre>
              </li>
            ))}
          </ul>
        ) : (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.sessionDetail.aiRisk.noEvidence',
              defaultMessage: '没有可回查的证据；结论不可作为阻断依据。',
            })}
          </Typography.Text>
        )}
      </div>
      <Space size={16} wrap>
        <Typography.Text type="secondary">
          {intl.formatMessage(
            {
              id: 'pages.runtime.sessionDetail.aiRisk.recommendedAction',
              defaultMessage: '建议处置：{action}',
            },
            { action: recommendedActionLabel(judgment.recommended_action) },
          )}
        </Typography.Text>
        <Typography.Text type="secondary">
          {intl.formatMessage(
            {
              id: 'pages.runtime.sessionDetail.aiRisk.model',
              defaultMessage: '模型：{model}',
            },
            {
              model:
                judgment.model_name ||
                judgment.model_profile ||
                intl.formatMessage({
                  id: 'pages.runtime.sessionDetail.common.notReported',
                  defaultMessage: '未上报',
                }),
            },
          )}
        </Typography.Text>
        {judgment.error_code ? (
          <Typography.Text type="danger">
            {intl.formatMessage(
              {
                id: 'pages.runtime.sessionDetail.aiRisk.errorCode',
                defaultMessage: '失败原因：{code}',
              },
              { code: judgment.error_code },
            )}
          </Typography.Text>
        ) : null}
      </Space>
      <Typography.Text type="secondary">{display.note}</Typography.Text>
    </Flex>
  );
}

/**
 * 会话级 AI 风险：当前会话只请求一次（最多 100 条），展示摘要与时间线。
 * 没有 runtime:judgment_read 时不渲染，也不发起请求。
 */
export default function SessionAiRisk({
  sessionId,
  canRead,
}: {
  sessionId: string;
  canRead: boolean;
}) {
  const intl = useIntl();
  const [data, setData] = useState<SessionJudgmentsResponse | null>(null);
  const [failure, setFailure] = useState<LoadFailure | null>(null);
  const [loading, setLoading] = useState(canRead);

  const requestSeq = useRef(0);
  const aliveRef = useRef(true);
  const loadedKey = useRef<string | null>(null);

  const load = useCallback(async () => {
    if (!canRead) return;
    const requestId = ++requestSeq.current;
    setLoading(true);
    setFailure(null);
    try {
      const result = await listSessionJudgments(
        sessionId,
        SESSION_JUDGMENT_LIMIT,
      );
      if (!aliveRef.current || requestId !== requestSeq.current) return;
      setData(result);
    } catch (cause) {
      if (!aliveRef.current || requestId !== requestSeq.current) return;
      setData(null);
      setFailure(requestFailure(cause));
    } finally {
      if (aliveRef.current && requestId === requestSeq.current) {
        setLoading(false);
      }
    }
  }, [canRead, sessionId]);

  useEffect(() => {
    aliveRef.current = true;
    if (!canRead || !sessionId) {
      setLoading(false);
      return () => {
        aliveRef.current = false;
      };
    }
    // 同一会话只加载一次；手动重试走 load()，不重复触发 effect 请求。
    if (loadedKey.current !== sessionId) {
      loadedKey.current = sessionId;
      void load();
    }
    return () => {
      aliveRef.current = false;
      requestSeq.current += 1;
    };
  }, [canRead, load, sessionId]);

  if (!canRead) return null;

  const summary = summarizeSessionRisk(data);
  const ordered = sortSessionJudgments(data?.items ?? []);
  const latestDisplay = latestVerdictDisplay(summary.latestVerdict);
  const highRisk = data ? hasHighRisk(summary, ordered) : false;
  const maxMeta = riskScoreMeta(summary.maxRiskScore);

  let body: ReactNode;
  if (loading) {
    body = <Skeleton active paragraph={{ rows: 4 }} />;
  } else if (failure?.permission) {
    body = (
      <Empty
        description={intl.formatMessage({
          id: 'pages.runtime.sessionDetail.aiRisk.noPermission',
          defaultMessage: '无权限查看 AI 研判（runtime:judgment_read）。',
        })}
        image={Empty.PRESENTED_IMAGE_SIMPLE}
      />
    );
  } else if (failure?.unavailable) {
    body = (
      <Empty
        description={intl.formatMessage({
          id: 'pages.runtime.sessionDetail.aiRisk.unavailable',
          defaultMessage: '研判服务未启用。联系管理员开启 AI 研判后再查看。',
        })}
        image={Empty.PRESENTED_IMAGE_SIMPLE}
      >
        <Button icon={<ReloadOutlined />} onClick={() => void load()}>
          {intl.formatMessage({
            id: 'pages.runtime.sessionDetail.aiRisk.retry',
            defaultMessage: '重试',
          })}
        </Button>
      </Empty>
    );
  } else if (failure) {
    body = (
      <Alert
        type="error"
        showIcon
        title={failure.message}
        action={
          <Button size="small" onClick={() => void load()}>
            {intl.formatMessage({
              id: 'pages.runtime.sessionDetail.aiRisk.retry',
              defaultMessage: '重试',
            })}
          </Button>
        }
      />
    );
  } else if (summary.count === 0 || ordered.length === 0) {
    body = (
      <Empty
        description={intl.formatMessage({
          id: 'pages.runtime.sessionDetail.aiRisk.empty',
          defaultMessage: '该会话尚未研判。未研判不代表没有风险。',
        })}
        image={Empty.PRESENTED_IMAGE_SIMPLE}
      />
    );
  } else {
    body = (
      <Flex vertical gap="middle">
        {highRisk ? (
          <Alert
            type="error"
            showIcon
            title={intl.formatMessage(
              {
                id: 'pages.runtime.sessionDetail.aiRisk.highRiskTitle',
                defaultMessage: '存在高风险 AI 研判：最高风险分 {score}/100',
              },
              { score: summary.maxRiskScore },
            )}
            description={intl.formatMessage({
              id: 'pages.runtime.sessionDetail.aiRisk.highRiskNote',
              defaultMessage:
                'AI 研判是建议，不是策略决定；当前结果不代表相关操作已被阻断，请结合策略执行结果与人工复核处理。',
            })}
          />
        ) : null}
        <Row gutter={[16, 16]}>
          <Col xs={12} lg={6}>
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.runtime.sessionDetail.aiRisk.maxRisk',
                defaultMessage: '最高风险分',
              })}
            </Typography.Text>
            <Flex align="center" gap={8} wrap>
              <Typography.Title level={4} style={{ margin: 0 }}>
                {summary.maxRiskScore}
                <Typography.Text type="secondary">/100</Typography.Text>
              </Typography.Title>
              <Tag color={maxMeta.color}>{maxMeta.label}</Tag>
            </Flex>
          </Col>
          <Col xs={12} lg={6}>
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.runtime.sessionDetail.aiRisk.judgmentCount',
                defaultMessage: '研判次数',
              })}
            </Typography.Text>
            <Typography.Title level={4} style={{ margin: 0 }}>
              {summary.count}
            </Typography.Title>
          </Col>
          <Col xs={12} lg={6}>
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.runtime.sessionDetail.aiRisk.latestVerdict',
                defaultMessage: '最新结论',
              })}
            </Typography.Text>
            <div>
              <Tag color={latestDisplay?.color ?? 'default'}>
                {latestDisplay?.label ??
                  intl.formatMessage({
                    id: 'pages.runtime.sessionDetail.common.notReported',
                    defaultMessage: '未上报',
                  })}
              </Tag>
            </div>
          </Col>
          <Col xs={12} lg={6}>
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.runtime.sessionDetail.aiRisk.latestAt',
                defaultMessage: '最近研判',
              })}
            </Typography.Text>
            <div>{formatAlertTime(summary.latestAt)}</div>
          </Col>
        </Row>
        <Typography.Text type="secondary">
          {intl.formatMessage(
            {
              id: 'pages.runtime.sessionDetail.aiRisk.footer',
              defaultMessage:
                '共展示最近 {shown} 条（最多 {limit} 条）。影子与持续研判结果只作为建议，不会阻断操作，也不代表已防护。',
            },
            { shown: ordered.length, limit: SESSION_JUDGMENT_LIMIT },
          )}
        </Typography.Text>
        <Collapse
          items={ordered.map((judgment) => ({
            key: judgment.judgment_id,
            label: <JudgmentLabel judgment={judgment} />,
            children: <JudgmentDetail judgment={judgment} />,
          }))}
        />
      </Flex>
    );
  }

  return (
    <Card
      size="small"
      title={
        <Space size={8} wrap>
          <SafetyCertificateOutlined />
          <span>
            {intl.formatMessage({
              id: 'pages.runtime.sessionDetail.aiRisk.title',
              defaultMessage: 'AI 风险',
            })}
          </span>
          <Typography.Text type="secondary" style={{ fontWeight: 'normal' }}>
            {intl.formatMessage({
              id: 'pages.runtime.sessionDetail.aiRisk.subtitle',
              defaultMessage: 'AI 建议，不是策略决定',
            })}
          </Typography.Text>
        </Space>
      }
    >
      {body}
    </Card>
  );
}

function msg(
  key: string,
  defaultMessage: string,
  values?: Record<string, string | number>,
) {
  return getIntl().formatMessage(
    { id: `pages.runtime.sessionDetail.${key}`, defaultMessage },
    values,
  );
}
