import {
  ArrowRightOutlined,
  CodeOutlined,
  DesktopOutlined,
  SafetyCertificateOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { Link, useModel } from '@umijs/max';
import { Alert, Button, Space, Tag, Typography, theme } from 'antd';
import { useEffect, useState } from 'react';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import { getRuntimeJudgment } from '@/services/axivow/judgments';
import type { SessionTrace, TraceEvent } from '@/services/axivow/runtime';
import { getSessionEvent, getSessionTrace } from '@/services/axivow/runtime';
import {
  evidenceTagColor,
  matchedViaLabel,
  resolveExecutionEvidence,
} from './execution-evidence';
import { JudgmentTag } from './judgment-ui';
import {
  agentProductLabel,
  categoryLabel,
  conclusionMeta,
  formatAlertTime,
  scopeValue,
} from './model';

function textValue(value: unknown): string {
  return typeof value === 'string' ? value : '';
}

function clip(value: string, limit = 4000) {
  return value.length > limit ? `${value.slice(0, limit)}\n…（已截断）` : value;
}

/** Read the observation referenced by the alert, never execute or infer its outcome. */
export default function AlertOverview({
  alert,
  title,
  endpoint,
  canReadJudgment,
  canRunJudgment,
  onOpenJudgment,
  onRunJudgment,
  onInvestigate,
  onTriage,
}: {
  alert: RuntimeAlert;
  title: string;
  endpoint: string;
  /** 缺少 runtime:judgment_read 时整个摘要块不渲染。 */
  canReadJudgment: boolean;
  canRunJudgment: boolean;
  onOpenJudgment: () => void;
  onRunJudgment: () => void;
  onInvestigate: () => void;
  onTriage: () => void;
}) {
  const { token } = theme.useToken();
  const { initialState } = useModel('@@initialState');
  const canReadSensitive =
    initialState?.currentUser?.permissions?.includes(
      'runtime:read_sensitive',
    ) ?? false;
  const sessionId = scopeValue(alert.scope, 'runtime_session_id');
  const [events, setEvents] = useState<TraceEvent[]>([]);
  const [trace, setTrace] = useState<SessionTrace>();
  const [traceLoading, setTraceLoading] = useState(false);
  const [traceRequested, setTraceRequested] = useState(false);
  const [traceFailed, setTraceFailed] = useState(false);
  const [loading, setLoading] = useState(Boolean(sessionId));
  const [failed, setFailed] = useState(0);
  const [retry, setRetry] = useState(0);
  const [judgmentRationale, setJudgmentRationale] = useState('');
  const [judgmentRationaleLoading, setJudgmentRationaleLoading] =
    useState(false);
  const [judgmentRationaleFailed, setJudgmentRationaleFailed] = useState(false);
  const judgmentId = alert.judgment?.judgment_id;
  // 列表摘要按契约不含 rationale；详情抽屉只对当前告警补一次完整研判请求，
  // 不构成列表 N+1。
  useEffect(() => {
    let cancelled = false;
    setJudgmentRationale('');
    setJudgmentRationaleFailed(false);
    setJudgmentRationaleLoading(false);
    if (!canReadJudgment || !judgmentId) return;
    setJudgmentRationaleLoading(true);
    getRuntimeJudgment(judgmentId)
      .then((value) => {
        if (!cancelled) setJudgmentRationale(value.rationale?.trim() ?? '');
      })
      .catch(() => {
        if (!cancelled) setJudgmentRationaleFailed(true);
      })
      .finally(() => {
        if (!cancelled) setJudgmentRationaleLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [canReadJudgment, judgmentId]);
  // Aggregated alerts may contain many references. Bound preview requests;
  // the investigation view remains the entry to the complete session window.
  const ids = [...new Set(alert.evidence_event_ids ?? [])].slice(0, 6);
  const referenceKey = ids.join('|');
  useEffect(() => {
    let cancelled = false;
    setEvents([]);
    setFailed(0);
    if (!sessionId || !referenceKey) {
      setLoading(false);
      return;
    }
    setLoading(true);
    Promise.allSettled(
      referenceKey.split('|').map((id) => getSessionEvent(sessionId, id)),
    ).then((results) => {
      if (cancelled) return;
      setEvents(
        results.flatMap((result) =>
          result.status === 'fulfilled' ? [result.value] : [],
        ),
      );
      setFailed(
        results.filter((result) => result.status === 'rejected').length,
      );
      setLoading(false);
    });
    return () => {
      cancelled = true;
    };
  }, [sessionId, referenceKey, retry]);

  useEffect(() => {
    let cancelled = false;
    setTrace(undefined);
    setTraceFailed(false);
    setTraceLoading(Boolean(sessionId && traceRequested));
    if (!sessionId || !traceRequested) return;
    getSessionTrace(sessionId)
      .then((value) => {
        if (!cancelled) setTrace(value);
      })
      .catch(() => {
        // 会话窗口可能已过保留期或读取失败。此时不能把“读取失败”展示成
        // “未采集”，执行结果保持未知。
        if (!cancelled) setTraceFailed(true);
      })
      .finally(() => {
        if (!cancelled) setTraceLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [sessionId, retry, traceRequested]);

  const observation = events
    .filter((event) => event.native_event_name !== 'AxivowPolicyDecision')
    .sort((a, b) =>
      (b.observed_at || '').localeCompare(a.observed_at || ''),
    )[0];
  const fields = observation?.normalized_fields ?? {};
  const input =
    fields.tool_input && typeof fields.tool_input === 'object'
      ? (fields.tool_input as Record<string, unknown>)
      : {};
  const command = textValue(input.command) || textValue(fields.command);
  const path =
    textValue(input.file_path) ||
    textValue(input.path) ||
    textValue(fields.file_path);
  const tool = textValue(fields.tool_name);
  const cwd = textValue(fields.cwd);
  const payload =
    command ||
    path ||
    (Object.keys(input).length
      ? JSON.stringify(input, null, 2)
      : textValue(fields.prompt));
  const agent =
    agentProductLabel(scopeValue(alert.scope, 'agent_product')) || '未知 Agent';
  const user = scopeValue(alert.scope, 'os_user_id');
  const evidence = resolveExecutionEvidence({
    observation,
    trace,
    traceRequested,
    traceLoading,
    traceFailed,
    canReadSensitive,
    controlPoint: alert.control_point,
  });
  const resultEvent = evidence.resultEvent;
  const resultFields = resultEvent?.normalized_fields ?? {};
  const resultText = evidence.resultText;
  const canLoadResult = Boolean(sessionId && evidence.toolUseId);
  const isPromptEvent = alert.control_point === 'UserPromptSubmit';
  const resultSectionTitle =
    evidence.kind === 'not_applicable'
      ? isPromptEvent
        ? '输入拦截结果'
        : '控制点结果'
      : '实际执行结果';
  const duration = resultFields.duration_ms;
  const conclusion = conclusionMeta(alert);
  const observe =
    alert.decision_action === 'would_block' ||
    alert.decision_action === 'would_redact';
  const recursiveDelete = alert.rule_id === 'rt.command.recursive_delete';
  const aiOnly = !alert.rule_id && alert.detection_source === 'ai';
  const why = aiOnly
    ? `AI 上下文研判将会话判定为「${categoryLabel(alert.category)}」风险。判定依据是跨事件的会话上下文，而不是单条确定性规则；请结合 AI 研判理由与会话记录核对意图、数据流和影响范围。`
    : recursiveDelete
      ? '递归删除可能同时移除目标目录及其子目录。此规则检查根目录、用户目录、工作区根或工作区外的删除目标；具体命中对象以下方上报证据为准。'
      : `该操作触发了「${title}」规则。请结合命中证据核对操作对象与授权范围。`;
  const next = observe
    ? '先核查操作是否已执行、目标是否受影响；确认不是正常业务操作后，再评估将规则切换为拦截模式。'
    : alert.effect_status === 'enforced'
      ? '核对本次操作是否获得授权；确认风险后记录处置结论，误报则保留判断依据。'
      : '先在会话中核对工具返回与后续事件。当前回报不足以证明操作已被阻止，也不能证明目标未受影响。';

  return (
    <div className="alert-case">
      {canReadJudgment ? (
        <section
          className="alert-case__judgment"
          style={{
            border: `1px solid ${token.colorBorderSecondary}`,
            borderRadius: token.borderRadiusLG,
            background: token.colorFillQuaternary,
            padding: 16,
            marginBottom: 16,
          }}
        >
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              gap: 12,
              flexWrap: 'wrap',
            }}
          >
            <div className="alert-case__eyebrow" style={{ margin: 0 }}>
              <SafetyCertificateOutlined /> AI 研判{' '}
              <span>建议，不是策略决定</span>
            </div>
            <Space wrap>
              <Button size="small" onClick={onOpenJudgment}>
                查看 AI 研判详情
              </Button>
              {!alert.judgment && canRunJudgment ? (
                <Button size="small" type="primary" onClick={onRunJudgment}>
                  发起 AI 研判
                </Button>
              ) : null}
            </Space>
          </div>
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 12,
              flexWrap: 'wrap',
              marginTop: 8,
            }}
          >
            <JudgmentTag judgment={alert.judgment} />
            <Typography.Text type="secondary">
              研判时间：
              {alert.judgment
                ? formatAlertTime(alert.judgment.created_at)
                : '尚未研判'}
            </Typography.Text>
          </div>
          {judgmentRationale ? (
            <p style={{ margin: '8px 0 0' }}>{judgmentRationale}</p>
          ) : (
            <p style={{ margin: '8px 0 0' }}>
              {!alert.judgment
                ? '该告警尚未生成 AI 研判；未研判不代表没有风险。'
                : judgmentRationaleLoading
                  ? '正在读取理由摘要…'
                  : judgmentRationaleFailed
                    ? '理由摘要读取失败；请查看 AI 研判详情。'
                    : '未提供理由摘要；请查看 AI 研判详情。'}
            </p>
          )}
          {alert.judgment?.stale ? (
            <Alert
              type="warning"
              showIcon
              title="研判早于最近一次命中"
              description="该结论可能已过期，请结合最近证据复核或重新研判。"
              style={{ marginTop: 8 }}
            />
          ) : null}
        </section>
      ) : null}
      <div className="alert-case__lead">
        <div className="alert-case__eyebrow">
          <SafetyCertificateOutlined /> 告警概览{' '}
          <span>{formatAlertTime(alert.last_seen)}</span>
        </div>
        <h2>
          {agent} 触发了「{title}」
        </h2>
        <p>
          发生在 <strong>{endpoint || '未识别端点'}</strong>
          {user ? (
            <>
              ，执行用户 <strong>{user}</strong>
            </>
          ) : null}
          。该告警已累计命中 <strong>{alert.count} 次</strong>。
        </p>
        <div
          className={`alert-case__verdict alert-case__verdict--${conclusion.tone}`}
        >
          <strong>{conclusion.title}</strong>
          <span>{conclusion.description}</span>
        </div>
      </div>
      <div className="alert-case__layout">
        <div className="alert-case__main">
          <section className="alert-case__section">
            <div className="alert-case__section-title">
              <span className="alert-case__step">01</span>
              <h3>它尝试做什么</h3>
              <Tag>{tool || (isPromptEvent ? '用户输入' : '工具未上报')}</Tag>
            </div>
            <div className="alert-case__code">
              <div className="alert-case__code-header">
                <span>
                  <CodeOutlined />{' '}
                  {command ? '命中命令' : path ? '操作目标' : '操作内容'}
                </span>
                {payload && (
                  <Typography.Text
                    copyable={{ text: payload }}
                    className="alert-case__copy"
                  >
                    复制
                  </Typography.Text>
                )}
              </div>
              {loading ? (
                <p role="status">正在读取这条告警关联的原始事件…</p>
              ) : payload ? (
                <pre>{payload}</pre>
              ) : (
                <div className="alert-case__missing">
                  <strong>没有可展示的操作正文</strong>
                  <p>
                    {!sessionId
                      ? '告警没有关联内部会话，无法读取命令或工具输入。'
                      : failed
                        ? '关联事件读取失败，无法还原本次操作。'
                        : '返回事件没有命令、路径或工具输入；可能未采集，或当前账号无权查看内容。'}
                  </p>
                </div>
              )}
            </div>
            <div className="alert-case__context">
              <DesktopOutlined />
              <span>工作目录</span>
              <code>{cwd || '关联事件未提供'}</code>
            </div>
            {observation && (
              <div className="alert-case__source">
                证据来源：{observation.event_id} ·{' '}
                {formatAlertTime(observation.observed_at)}
                {alert.evidence_event_ids.length > 6
                  ? ' · 当前为前 6 条引用中的样本'
                  : ''}
              </div>
            )}
            {failed > 0 && (
              <Alert
                type="warning"
                showIcon
                title={`${failed} 条证据未能读取`}
                action={
                  <Button
                    size="small"
                    onClick={() => setRetry((value) => value + 1)}
                  >
                    重新读取
                  </Button>
                }
              />
            )}
          </section>
          <section className="alert-case__section">
            <div className="alert-case__section-title">
              <span className="alert-case__step">02</span>
              <h3>{resultSectionTitle}</h3>
              <Tag color={evidenceTagColor(evidence.tone)}>
                {evidence.label}
              </Tag>
            </div>
            {evidence.kind === 'not_applicable' ? (
              <div className="alert-case__missing">
                <strong>{evidence.label}</strong>
                <p>{evidence.description}</p>
              </div>
            ) : evidence.kind === 'not_requested' && canLoadResult ? (
              <div className="alert-case__missing">
                <strong>尚未读取工具返回</strong>
                <p>{evidence.description}</p>
                <Button size="small" onClick={() => setTraceRequested(true)}>
                  读取执行结果
                </Button>
              </div>
            ) : evidence.kind === 'trace_failed' ? (
              <div className="alert-case__missing">
                <strong>{evidence.label}</strong>
                <p>{evidence.description}</p>
                <Button
                  size="small"
                  onClick={() => {
                    setTraceFailed(false);
                    setRetry((value) => value + 1);
                  }}
                >
                  重新读取执行结果
                </Button>
              </div>
            ) : resultEvent ? (
              <div className="alert-case__code">
                <div className="alert-case__code-header">
                  <span>
                    <CodeOutlined /> 工具返回
                    {typeof duration === 'number' ? ` · ${duration}ms` : ''}
                  </span>
                  {resultText ? (
                    <Typography.Text
                      copyable={{ text: resultText }}
                      className="alert-case__copy"
                    >
                      复制
                    </Typography.Text>
                  ) : null}
                </div>
                {resultText ? (
                  <pre>{clip(resultText)}</pre>
                ) : (
                  <div className="alert-case__missing">
                    <strong>{evidence.label}</strong>
                    <p>{evidence.description}</p>
                  </div>
                )}
              </div>
            ) : (
              <div className="alert-case__missing">
                <strong>{evidence.label}</strong>
                <p>{evidence.description}</p>
                {evidence.kind !== 'loading' && canLoadResult ? (
                  <Button
                    size="small"
                    onClick={() => setRetry((value) => value + 1)}
                  >
                    重新读取执行结果
                  </Button>
                ) : null}
              </div>
            )}
            {evidence.kind !== 'not_applicable' ? (
              <div className="alert-case__context">
                <DesktopOutlined />
                <span>关联方式</span>
                <code>
                  {evidence.toolUseId
                    ? `tool_use_id=${evidence.toolUseId}`
                    : '未提供 tool_use_id'}
                  {evidence.matchedVia
                    ? ` · 匹配字段 ${matchedViaLabel(evidence.matchedVia)}`
                    : ''}
                </code>
              </div>
            ) : null}
            {resultEvent ? (
              <div className="alert-case__source">
                结果来源：{resultEvent.event_id} ·{' '}
                {formatAlertTime(resultEvent.observed_at)}
              </div>
            ) : null}
          </section>
          <section className="alert-case__section">
            <div className="alert-case__section-title">
              <span className="alert-case__step">03</span>
              <h3>为什么需要关注</h3>
            </div>
            <p className="alert-case__explanation">{why}</p>
            <div className="alert-case__evidence-label">
              {aiOnly ? 'AI 研判依据' : '检测器上报的命中证据'}
            </div>
            {alert.evidence?.length ? (
              <ul className="alert-case__evidence">
                {[...new Set(alert.evidence)].map((value) => (
                  <li key={value}>
                    <code>{value}</code>
                  </li>
                ))}
              </ul>
            ) : (
              <p className="alert-case__source">
                {aiOnly
                  ? '该告警由会话上下文研判命中，没有单条工具证据；请查看下方 AI 研判理由与会话对话。'
                  : '未上报证据片段，无法确认具体命中对象。'}
              </p>
            )}
            {alert.reason && (
              <details className="alert-case__reason">
                <summary>{aiOnly ? '查看 AI 研判摘要' : '查看检测器原始判定'}</summary>
                <p>{alert.reason}</p>
              </details>
            )}
          </section>
        </div>
        <aside className="alert-case__aside">
          <section className="alert-case__action">
            <div className="alert-case__section-title">
              <span className="alert-case__step">04</span>
              <h3>接下来怎么处理</h3>
            </div>
            <p>{next}</p>
            <Button block icon={<SearchOutlined />} onClick={onInvestigate}>
              核查会话与执行结果
            </Button>
            <Button block type="primary" onClick={onTriage}>
              记录处置结论 <ArrowRightOutlined />
            </Button>
          </section>
          <section className="alert-case__facts">
            <h3>调查范围</h3>
            <dl>
              <div>
                <dt>命中次数</dt>
                <dd>{alert.count} 次</dd>
              </div>
              <div>
                <dt>证据引用</dt>
                <dd>{alert.evidence_event_ids.length} 条</dd>
              </div>
              <div>
                <dt>首次出现</dt>
                <dd>{formatAlertTime(alert.first_seen)}</dd>
              </div>
              <div>
                <dt>策略版本</dt>
                <dd>{alert.policy_version || '未上报'}</dd>
              </div>
            </dl>
            {sessionId ? (
              <Link to={`/runtime/sessions/${encodeURIComponent(sessionId)}`}>
                打开完整 Agent 会话 <ArrowRightOutlined />
              </Link>
            ) : (
              <p>暂无可关联会话</p>
            )}
          </section>
        </aside>
      </div>
    </div>
  );
}
