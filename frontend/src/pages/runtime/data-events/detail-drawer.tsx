import {
  CopyOutlined,
  EyeInvisibleOutlined,
  EyeOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import { useModel } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Collapse,
  Drawer,
  Space,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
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

export default function SensitiveEventDrawer({
  event,
  onClose,
  previous,
  next,
  onNavigate,
}: {
  event: SensitiveEvent | null;
  onClose: () => void;
  previous?: SensitiveEvent;
  next?: SensitiveEvent;
  onNavigate: (event: SensitiveEvent) => void;
}) {
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const canReveal =
    initialState?.currentUser?.permissions?.includes('dlp:reveal') ?? false;
  const [revealed, setRevealed] = useState<
    Record<string, SensitiveRevealResponse>
  >({});
  const [revealingKey, setRevealingKey] = useState<string | null>(null);
  const activeEventId = useRef(event?.event_id);
  activeEventId.current = event?.event_id;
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
  }, [event?.event_id]);

  const copy = async (text: string, label: string) => {
    try {
      await navigator.clipboard.writeText(text);
      message.success(`已复制${label}`);
    } catch {
      message.error('复制失败，请手动选择文本');
    }
  };

  const reveal = async (field: string, category: string) => {
    if (!event) return;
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
    } catch {
      // 统一错误提示由 requestErrorConfig 处理（无样本时返回 409）。
    } finally {
      if (activeEventId.current === requestedEventId) setRevealingKey(null);
    }
  };

  const excerptByField = new Map(
    (event?.excerpts ?? []).map((excerpt) => [excerpt.field, excerpt]),
  );
  type FieldHit = {
    field: string;
    detections: SensitiveEvent['detections'];
    excerpt?: SensitiveEvent['excerpts'][number];
  };
  const fieldHits: FieldHit[] = [];
  const hitsByField = new Map<string, FieldHit>();
  for (const detection of event?.detections ?? []) {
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
  const leftoverExcerpts = (event?.excerpts ?? []).filter(
    (excerpt) => !detectionFields.has(excerpt.field),
  );
  const totalHits =
    event?.detections.reduce(
      (sum, detection) => sum + (detection.count || 1),
      0,
    ) ?? 0;
  const hasDetections = Boolean(event?.detections.length);
  const eventLevel = eventSeverity(event?.categories ?? []);

  return (
    <Drawer
      open={Boolean(event)}
      size={680}
      onClose={onClose}
      className="evd"
      styles={{ body: { padding: '20px 24px 32px' } }}
      title={
        <div className="evd-title">
          <strong>敏感数据证据</strong>
          {event ? (
            <span>
              {dayjs(event.observed_at).format('YYYY-MM-DD HH:mm:ss')}
            </span>
          ) : null}
        </div>
      }
      extra={
        event ? (
          <Space>
            <Button
              size="small"
              disabled={!previous}
              onClick={() => previous && onNavigate(previous)}
            >
              上一条
            </Button>
            <Button
              size="small"
              disabled={!next}
              onClick={() => next && onNavigate(next)}
            >
              下一条
            </Button>
            <Button
              size="small"
              icon={<CopyOutlined />}
              onClick={() =>
                copy(JSON.stringify(event, null, 2), '完整事件 JSON')
              }
            >
              复制 JSON
            </Button>
          </Space>
        ) : null
      }
    >
      {event ? (
        <div className="evd-body">
          <Alert
            showIcon
            type={event.applied ? 'success' : 'info'}
            title={
              event.applied
                ? '检测到敏感信息 · 已改写'
                : '检测到敏感信息 · 仅检测'
            }
            description={
              <Space orientation="vertical" size={8}>
                <span>
                  {event.applied
                    ? '命中内容已按策略改写。'
                    : '未改写 Agent 输入，仅记录检测结果。'}
                </span>
                <Tag color={event.scrubbed ? 'default' : 'warning'}>
                  {event.scrubbed ? '上报证据已脱敏' : '上报证据未确认脱敏'}
                </Tag>
              </Space>
            }
          />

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
              <b
                className="is-text"
                title={event.hostname || event.endpoint_id}
              >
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
                  : '旧版 Agent 仅上报分类'}
              </span>
            </div>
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
                        <span
                          className={`evd-sev ev-tone-${severityTone(level)}`}
                        >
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
                  <span
                    className={`evd-sev ev-tone-${severityTone(eventLevel)}`}
                  >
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
                  旧版 Agent 只上报了分类，没有字段级坐标。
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
            <dl className="evd-meta">
              <div>
                <dt>观测时间</dt>
                <dd>
                  {dayjs(event.observed_at).format('YYYY-MM-DD HH:mm:ss')}
                </dd>
              </div>
              <div>
                <dt>终端</dt>
                <dd>
                  <span>{event.hostname || '未知终端'}</span>
                  {event.hostname && event.endpoint_id ? (
                    <em>{event.endpoint_id}</em>
                  ) : null}
                </dd>
              </div>
              <div>
                <dt>AI Agent</dt>
                <dd>{event.agent_product || '—'}</dd>
              </div>
              <div>
                <dt>原生事件</dt>
                <dd>
                  <code>{event.native_event_name}</code>
                </dd>
              </div>
              <div className="evd-meta__wide">
                <dt>会话</dt>
                <dd>
                  {event.session_id ? (
                    <>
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
                    </>
                  ) : (
                    '未关联'
                  )}
                </dd>
              </div>
              <div className="evd-meta__wide">
                <dt>事件 ID</dt>
                <dd>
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
                </dd>
              </div>
            </dl>
          </section>

          <section className="evd-section">
            <div className="evd-section__head">
              <h3>原始记录</h3>
              <span>上报事件的完整 JSON</span>
            </div>
            <Collapse
              ghost
              items={[
                {
                  key: 'raw',
                  label: '展开查看 JSON',
                  children: (
                    <pre className="evd-json">
                      {JSON.stringify(event, null, 2)}
                    </pre>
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
      ) : null}
    </Drawer>
  );
}
