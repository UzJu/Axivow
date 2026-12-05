import {
  CopyOutlined,
  EyeInvisibleOutlined,
  EyeOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import { Link, useModel } from '@umijs/max';
import { App, Button, Descriptions, Tooltip, Typography } from 'antd';
import dayjs from 'dayjs';
import { useEffect, useRef, useState } from 'react';
import type { SensitiveEvent } from '@/services/ant-design-pro/api';
import {
  revealSensitiveOriginal,
  type SensitiveRevealResponse,
} from '@/services/axivow/sensitive-reveal';
import {
  categoryTone,
  eventSeverity,
  RedactedText,
  severityLabel,
  severityTone,
} from './shared';

function revealKey(field: string, category: string) {
  return `${field}\u0000${category}`;
}

/** 单条敏感事件的证据详情；抽屉标题与导航由外层负责。 */
export default function EventEvidence({ event }: { event: SensitiveEvent }) {
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const canReveal =
    initialState?.currentUser?.permissions?.includes('dlp:reveal') ?? false;
  const [revealed, setRevealed] = useState<
    Record<string, SensitiveRevealResponse>
  >({});
  const [revealingKey, setRevealingKey] = useState<string | null>(null);
  // 命中未上报原文样本时给出可执行入口，而不是只显示服务端报错。
  const [noSample, setNoSample] = useState(false);
  const activeEventId = useRef(event.event_id);
  activeEventId.current = event.event_id;
  const hideTimers = useRef<Record<string, ReturnType<typeof setTimeout>>>({});

  const clearRevealTimer = (key: string) => {
    const timer = hideTimers.current[key];
    if (timer) {
      clearTimeout(timer);
      delete hideTimers.current[key];
    }
  };

  const hideRevealed = (key: string) => {
    clearRevealTimer(key);
    setRevealed((prev) => {
      const next = { ...prev };
      delete next[key];
      return next;
    });
  };

  useEffect(() => {
    const timers = hideTimers.current;
    return () => {
      for (const timer of Object.values(timers)) clearTimeout(timer);
    };
  }, []);

  useEffect(() => {
    for (const timer of Object.values(hideTimers.current)) clearTimeout(timer);
    hideTimers.current = {};
    setRevealed({});
    setRevealingKey(null);
    setNoSample(false);
  }, [event.event_id]);

  const copy = async (text: string, label: string) => {
    try {
      await navigator.clipboard.writeText(text);
      message.success(`已复制${label}`);
    } catch {
      message.error('复制失败，请手动选择文本');
    }
  };

  const reveal = async (field: string, category: string) => {
    const requestedEventId = event.event_id;
    const key = revealKey(field, category);
    if (revealed[key]) {
      hideRevealed(key);
      return;
    }
    setRevealingKey(key);
    try {
      const result = await revealSensitiveOriginal(
        event.event_id,
        field,
        category,
      );
      if (activeEventId.current !== requestedEventId) return;
      setRevealed((prev) => ({ ...prev, [key]: result }));
      clearRevealTimer(key);
      // 原文只在内存中短暂展示，60 秒后自动隐藏。
      hideTimers.current[key] = setTimeout(() => {
        setRevealed((prev) => {
          const next = { ...prev };
          delete next[key];
          return next;
        });
        delete hideTimers.current[key];
      }, 60_000);
    } catch (err) {
      // 统一错误提示由 requestErrorConfig 处理；409 表示该事件没有原文样本，
      // 在证据区给出开启入口，避免操作者只看到一条无法执行的报错。
      const status = (err as { response?: { status?: number } })?.response
        ?.status;
      if (status === 409 && activeEventId.current === requestedEventId) {
        setNoSample(true);
      }
    } finally {
      if (activeEventId.current === requestedEventId) setRevealingKey(null);
    }
  };

  const excerptByField = new Map(
    event.excerpts.map((excerpt) => [excerpt.field, excerpt]),
  );
  type FieldHit = {
    field: string;
    detections: SensitiveEvent['detections'];
    excerpt?: SensitiveEvent['excerpts'][number];
  };
  const fieldHits: FieldHit[] = [];
  const hitsByField = new Map<string, FieldHit>();
  for (const detection of event.detections) {
    let hit = hitsByField.get(detection.field);
    if (!hit) {
      hit = {
        field: detection.field,
        detections: [],
        excerpt: excerptByField.get(detection.field),
      };
      hitsByField.set(detection.field, hit);
      fieldHits.push(hit);
    }
    hit.detections.push(detection);
  }
  const detectionFields = new Set(fieldHits.map((hit) => hit.field));
  const leftoverExcerpts = event.excerpts.filter(
    (excerpt) => !detectionFields.has(excerpt.field),
  );
  const totalHits = event.detections.reduce(
    (sum, detection) => sum + (detection.count || 1),
    0,
  );
  const hasDetections = Boolean(event.detections.length);
  const eventLevel = eventSeverity(event.categories);

  return (
    <div className="evd-body">
      <div className="evd-stats">
        <div>
          <span>命中字段</span>
          <b>{hasDetections ? fieldHits.length : '—'}</b>
        </div>
        <div>
          <span>命中次数</span>
          <b>{hasDetections ? totalHits : '—'}</b>
        </div>
        <div>
          <span>最高级别</span>
          <b className={`evd-level ev-tone-${severityTone(eventLevel)}`}>
            {severityLabel[eventLevel]}
          </b>
        </div>
        <div>
          <span>终端</span>
          <b className="is-text" title={event.hostname || event.endpoint_id}>
            {event.hostname || event.endpoint_id || '—'}
          </b>
        </div>
      </div>

      <section className="evd-section">
        <div className="evd-section__head">
          <h3>字段命中与证据</h3>
          <span>
            {hasDetections
              ? `${fieldHits.length} 个字段 · ${event.excerpts.length} 段上下文`
              : '仅上报分类'}
          </span>
        </div>
        {noSample ? (
          <p className="evd-hit__empty" role="status">
            该命中没有上报原文样本：到
            <Link to="/protection/sensitive-data">敏感信息防护</Link>
            开启“采集命中原文样本”并发布策略。该设置只对之后的新事件生效，历史命中无法补采。
          </p>
        ) : null}
        {hasDetections ? (
          <div className="evd-hits">
            {fieldHits.map((hit) => {
              const hits = hit.detections.reduce(
                (sum, detection) => sum + (detection.count || 1),
                0,
              );
              const excerpt = hit.excerpt;
              const level = eventSeverity(
                hit.detections.map((detection) => detection.category),
              );
              return (
                <article
                  key={hit.field || 'unknown'}
                  className={`evd-hit ev-tone-${severityTone(level)}`}
                >
                  <header className="evd-hit__head">
                    <span className="evd-hit__field">
                      {hit.field || '未知字段'}
                    </span>
                    <span className={`evd-sev ev-tone-${severityTone(level)}`}>
                      {severityLabel[level]}
                    </span>
                    {hit.detections.map((detection) => {
                      const key = revealKey(hit.field, detection.category);
                      return (
                        <span key={detection.category} className="evd-cat">
                          <span
                            className={`evd-chip ev-tone-${categoryTone(detection.category)}`}
                          >
                            {detection.category}
                          </span>
                          {canReveal ? (
                            <Tooltip
                              title={
                                revealed[key]
                                  ? '隐藏原文'
                                  : '查看原文（已记录审计）'
                              }
                            >
                              <Button
                                type="text"
                                size="small"
                                className="evd-eye"
                                icon={
                                  revealed[key] ? (
                                    <EyeInvisibleOutlined />
                                  ) : (
                                    <EyeOutlined />
                                  )
                                }
                                loading={revealingKey === key}
                                aria-label={`查看 ${detection.category} 的原文`}
                                onClick={() =>
                                  reveal(hit.field, detection.category)
                                }
                              />
                            </Tooltip>
                          ) : null}
                        </span>
                      );
                    })}
                    <span className="evd-hit__count">
                      {hits > 1 ? `${hits} 处命中` : '1 处命中'}
                    </span>
                    {excerpt ? (
                      <Tooltip title="复制片段">
                        <Button
                          type="text"
                          size="small"
                          icon={<CopyOutlined />}
                          aria-label="复制片段"
                          onClick={() => copy(excerpt.text, '片段')}
                        />
                      </Tooltip>
                    ) : null}
                  </header>
                  {excerpt ? (
                    <RedactedText
                      text={excerpt.text}
                      product={event.agent_product}
                    />
                  ) : (
                    <p className="evd-hit__empty">
                      该字段只上报了命中坐标，没有可展示的上下文。
                    </p>
                  )}
                  {hit.detections.map((detection) => {
                    const key = revealKey(hit.field, detection.category);
                    const original = revealed[key];
                    if (!original) return null;
                    return (
                      <div key={`revealed-${key}`} className="evd-original">
                        <div className="evd-original__head">
                          <strong>脱敏前 · {detection.category}</strong>
                          {original.truncated ? <em>样本已截断</em> : null}
                          <span className="evd-original__audit">
                            <SafetyCertificateOutlined />
                            已记录审计
                          </span>
                          <Tooltip title="复制原文">
                            <Button
                              type="text"
                              size="small"
                              icon={<CopyOutlined />}
                              aria-label="复制原文"
                              onClick={() => copy(original.value, '原文')}
                            />
                          </Tooltip>
                          <Tooltip title="隐藏原文">
                            <Button
                              type="text"
                              size="small"
                              icon={<EyeInvisibleOutlined />}
                              aria-label="隐藏原文"
                              onClick={() => hideRevealed(key)}
                            />
                          </Tooltip>
                        </div>
                        <pre>{original.value}</pre>
                      </div>
                    );
                  })}
                </article>
              );
            })}
          </div>
        ) : (
          <div className="evd-fallback">
            <div className="evd-fallback__chips">
              <span className={`evd-sev ev-tone-${severityTone(eventLevel)}`}>
                {severityLabel[eventLevel]}
              </span>
              {event.categories.map((category) => (
                <span
                  key={category}
                  className={`evd-chip ev-tone-${categoryTone(category)}`}
                >
                  {category}
                </span>
              ))}
            </div>
            <Typography.Text type="secondary">
              旧版 Agent 只上报了分类，没有字段级坐标与片段。
            </Typography.Text>
          </div>
        )}
      </section>

      {leftoverExcerpts.length ? (
        <section className="evd-section">
          <div className="evd-section__head">
            <h3>其他证据片段</h3>
            <span>{leftoverExcerpts.length} 段</span>
          </div>
          <div className="evd-hits">
            {leftoverExcerpts.map((excerpt) => (
              <article
                key={`${excerpt.field}-${excerpt.text.slice(0, 24)}`}
                className="evd-hit ev-tone-other"
              >
                <header className="evd-hit__head">
                  <span className="evd-hit__field">
                    {excerpt.field || '事件内容'}
                  </span>
                  <span className="evd-hit__count">已脱敏上下文</span>
                  <Tooltip title="复制片段">
                    <Button
                      type="text"
                      size="small"
                      icon={<CopyOutlined />}
                      aria-label="复制片段"
                      onClick={() => copy(excerpt.text, '片段')}
                    />
                  </Tooltip>
                </header>
                <RedactedText
                  text={excerpt.text}
                  product={event.agent_product}
                />
              </article>
            ))}
          </div>
        </section>
      ) : null}

      <section className="evd-section">
        <div className="evd-section__head">
          <h3>事件信息</h3>
          <span>只展示已上报的非敏感元数据</span>
        </div>
        <Descriptions
          className="evd-meta"
          size="small"
          bordered
          column={{ xs: 1, sm: 1, md: 2 }}
          items={[
            {
              key: 'observed',
              label: '观测时间',
              children: dayjs(event.observed_at).format('YYYY-MM-DD HH:mm:ss'),
            },
            {
              key: 'host',
              label: '终端',
              children: (
                <span className="evd-ellipsis" title={event.hostname}>
                  {event.hostname || '未知终端'}
                </span>
              ),
            },
            {
              key: 'agent',
              label: 'AI Agent',
              children: event.agent_product || '—',
            },
            {
              key: 'native',
              label: '原生事件',
              children: <code>{event.native_event_name}</code>,
            },
            ...(event.session_id
              ? [
                  {
                    key: 'session',
                    label: '会话',
                    span: { xs: 1, sm: 1, md: 2 },
                    children: (
                      <span className="evd-copy">
                        <code>{event.session_id}</code>
                        <Tooltip title="复制会话 ID">
                          <Button
                            type="text"
                            size="small"
                            icon={<CopyOutlined />}
                            aria-label="复制会话 ID"
                            onClick={() => copy(event.session_id, '会话 ID')}
                          />
                        </Tooltip>
                      </span>
                    ),
                  },
                ]
              : []),
            {
              key: 'event-id',
              label: '事件 ID',
              span: { xs: 1, sm: 1, md: 2 },
              children: (
                <span className="evd-copy">
                  <code>{event.event_id}</code>
                  <Tooltip title="复制事件 ID">
                    <Button
                      type="text"
                      size="small"
                      icon={<CopyOutlined />}
                      aria-label="复制事件 ID"
                      onClick={() => copy(event.event_id, '事件 ID')}
                    />
                  </Tooltip>
                </span>
              ),
            },
          ]}
        />
      </section>

      <p className="evd-footnote">
        上报证据默认在端点脱敏。仅在策略留存样本且具有查看权限时可查看原文；每次查看均记录审计，原文将在
        60 秒后自动隐藏。
      </p>
    </div>
  );
}
