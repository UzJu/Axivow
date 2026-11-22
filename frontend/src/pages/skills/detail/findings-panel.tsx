import { FileSearchOutlined } from '@ant-design/icons';
import {
  Alert,
  Button,
  Collapse,
  Drawer,
  Empty,
  Input,
  Segmented,
  Select,
  Skeleton,
  Table,
  Tag,
  Typography,
} from 'antd';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { Finding } from '@/services/ant-design-pro/api';
import {
  type FindingTrace,
  getFindingTrace,
  getSkillContentPreview,
  isHttpNotFound,
  type SkillPreview,
  type SkillPreviewFile,
} from '@/services/axivow/assessments';
import FindingTraceCanvas from './finding-trace';
import {
  categoryName,
  detectorName,
  EXAMPLE_CONTEXT_HINT,
  exampleContextLabel,
  type EvidenceView,
  findingStateLabels,
  isCoverageCategory,
  isExampleContext,
  normalizeEvidenceText,
  severityColors,
  severityLabels,
} from './presentation';
import styles from './style.module.less';
import TriageForm from './triage-form';

const SEVERITY_RANK = ['critical', 'high', 'medium', 'low', 'info'];
const SEVERITY_TINT: Record<string, string> = {
  critical: 'rgba(180, 35, 24, 0.12)',
  high: 'rgba(240, 68, 56, 0.10)',
  medium: 'rgba(247, 144, 9, 0.12)',
  low: 'rgba(46, 144, 250, 0.10)',
  info: 'rgba(152, 162, 179, 0.12)',
};
const SEVERITY_EDGE: Record<string, string> = {
  critical: '#b42318',
  high: '#f04438',
  medium: '#f79009',
  low: '#2e90fa',
  info: '#98a2b3',
};
const MAX_RENDERED_LINES = 1200;

type TraceStatus = 'idle' | 'loading' | 'ready' | 'empty' | 'error';
const TRACE_EMPTY_HINT = '暂无可展示的链路：该 finding 没有可用的证据或 AST 路径';

function findingSeverity(finding: Finding) {
  return SEVERITY_RANK.indexOf(finding.severity);
}

function locateFile(preview: SkillPreview | null, path: string) {
  if (!preview || !path) return undefined;
  return (
    preview.files.find((file) => file.path === path) ??
    preview.files.find(
      (file) => file.path.endsWith(`/${path}`) || file.path.endsWith(path),
    )
  );
}

/** 按 rune 列区间渲染一行；列号来自服务端（1 起始、包含 end）。 */
function renderLineText(
  text: string,
  span?: { start: number; end: number },
) {
  const runes = Array.from(text);
  if (!span || runes.length === 0) return text || ' ';
  const start = Math.max(0, Math.min(runes.length, span.start - 1));
  const end = Math.max(start + 1, Math.min(runes.length, span.end));
  return (
    <>
      {runes.slice(0, start).join('')}
      <mark className={styles.columnMark}>{runes.slice(start, end).join('')}</mark>
      {runes.slice(end).join('')}
    </>
  );
}

function EvidenceViewer({
  finding,
  file,
  fileFindings,
  loading,
  error,
  onRetry,
  focusLine,
}: {
  finding: Finding;
  file?: SkillPreviewFile;
  fileFindings: Finding[];
  loading: boolean;
  error: string;
  onRetry: () => void;
  /** 数据流节点联动到的行；为空时保持 finding 所在行为焦点。 */
  focusLine?: number;
}) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const activeRef = useRef<HTMLDivElement>(null);
  const focusRef = useRef<HTMLDivElement>(null);
  const [view, setView] = useState<EvidenceView>('raw');
  useEffect(() => {
    const container = scrollRef.current;
    const target = focusRef.current ?? activeRef.current;
    if (!container || !target) return;
    const delta =
      target.getBoundingClientRect().top -
      container.getBoundingClientRect().top;
    container.scrollTop = Math.max(
      0,
      container.scrollTop + delta - container.clientHeight / 2,
    );
  }, [finding.id, finding.line, file?.path, focusLine]);

  if (loading) return <Skeleton active paragraph={{ rows: 5 }} />;
  if (error) {
    return (
      <Alert
        type="warning"
        showIcon
        title="无法读取 Skill 文件内容"
        description={error}
        action={
          <Button size="small" onClick={onRetry}>
            重试
          </Button>
        }
      />
    );
  }
  if (!file) {
    return (
      <Alert
        type="warning"
        showIcon
        title="该文件不在内容预览中"
        description="文件可能为二进制、已被截断，或当前账号没有读取 Skill 内容的权限。"
      />
    );
  }
  if (file.binary || typeof file.content !== 'string') {
    return (
      <Typography.Paragraph type="secondary">
        二进制文件不展示内容：{file.path} · {file.size} 字节
      </Typography.Paragraph>
    );
  }

  const lines = file.content.split('\n');
  const marks = new Map<number, Finding[]>();
  for (const item of fileFindings) {
    if (!item.line) continue;
    const list = marks.get(item.line) ?? [];
    list.push(item);
    marks.set(item.line, list);
  }
  const riskLines = fileFindings
    .map((item) => item.line)
    .filter((line): line is number => Boolean(line));
  let from = 1;
  let to = lines.length;
  if (lines.length > MAX_RENDERED_LINES) {
    const anchors = [
      ...riskLines,
      finding.line ?? riskLines[0] ?? 1,
      ...(focusLine ? [focusLine] : []),
    ];
    from = Math.max(1, Math.min(...anchors) - 60);
    to = Math.min(lines.length, Math.max(...anchors) + 60);
  }
  const highest = [...fileFindings].sort(
    (a, b) => findingSeverity(a) - findingSeverity(b),
  )[0];

  return (
    <div className={styles.codeView}>
      <div className={styles.codeFileBar}>
        <span className={styles.codeFileName}>{file.path}</span>
        <span className={styles.codeFileMeta}>
          本文件 {fileFindings.length} 处风险
          {highest
            ? ` · 最高${severityLabels[highest.severity] ?? highest.severity}`
            : ''}
          {file.truncated ? ' · 预览已截断' : ''}
        </span>
      </div>
      <div className={styles.codeToolbar}>
        <span className={styles.codeViewLabel}>视图</span>
        <Segmented
          size="small"
          value={view}
          onChange={(value) => setView(value as EvidenceView)}
          options={[
            { value: 'raw', label: '原文' },
            { value: 'nfkc', label: 'NFKC' },
            { value: 'dehidden', label: '去隐藏字符' },
          ]}
        />
        <span className={styles.sectionHint}>
          {view === 'raw' ? '按原文行列高亮' : '归一化视图，列号按原行'}
        </span>
      </div>
      {lines.length > MAX_RENDERED_LINES && (
        <p className={styles.codeNotice}>
          文件较大，仅显示第 {from}–{to} 行（共 {lines.length} 行）。
        </p>
      )}
      <div className={styles.codeScroll} ref={scrollRef}>
        {lines.slice(from - 1, to).map((text, index) => {
          const number = from + index;
          const lineMarks = marks.get(number);
          const active = finding.line === number;
          const focused = focusLine === number;
          const focusSpan =
            active && view === 'raw' && finding.column_start
              ? {
                  start: finding.column_start,
                  end:
                    finding.column_end &&
                    finding.column_end > finding.column_start
                      ? finding.column_end
                      : finding.column_start,
                }
              : undefined;
          const tone = lineMarks
            ? SEVERITY_EDGE[
                [...lineMarks].sort(
                  (a, b) => findingSeverity(a) - findingSeverity(b),
                )[0].severity
              ]
            : undefined;
          return (
            <div
              key={number}
              ref={focused ? focusRef : active ? activeRef : undefined}
              className={`${styles.codeLine} ${
                lineMarks ? styles.codeLineRisk : ''
              } ${active ? styles.codeLineActive : ''} ${
                focused ? styles.codeLineFocus : ''
              }`}
              style={
                lineMarks
                  ? {
                      background: active
                        ? SEVERITY_TINT[lineMarks[0].severity]
                        : focused
                          ? 'var(--ant-color-primary-bg, #f0f3ff)'
                          : 'var(--ant-color-fill-quaternary)',
                      boxShadow: `inset 3px 0 0 ${focused ? '#3158d9' : tone}`,
                    }
                  : focused
                    ? {
                        background: 'var(--ant-color-primary-bg, #f0f3ff)',
                        boxShadow: 'inset 3px 0 0 #3158d9',
                      }
                    : undefined
              }
            >
              <span
                className={styles.codeLineNo}
                style={lineMarks ? { color: tone } : undefined}
              >
                {number}
              </span>
              <span className={styles.codeLineText}>
                {renderLineText(
                  view === 'raw' ? text : normalizeEvidenceText(text, view),
                  focusSpan,
                )}
              </span>
              {lineMarks && (
                <span className={styles.codeLineMark}>
                  {lineMarks.length > 1
                    ? `${lineMarks.length} 项`
                    : (severityLabels[lineMarks[0].severity] ??
                      lineMarks[0].severity)}
                </span>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
}

export default function FindingsPanel({
  findings,
  loading,
  hasRun,
  complete,
  canTriage = false,
  onChanged,
  focusFinding,
  onFocusHandled,
}: {
  findings: Finding[];
  loading: boolean;
  hasRun: boolean;
  complete: boolean;
  canTriage?: boolean;
  onChanged?: () => void;
  focusFinding?: Finding;
  onFocusHandled?: () => void;
}) {
  const [severity, setSeverity] = useState('all');
  const [stateFilter, setStateFilter] = useState('all');
  const [query, setQuery] = useState('');
  const [selected, setSelected] = useState<Finding>();
  const [preview, setPreview] = useState<SkillPreview | null>(null);
  const [previewError, setPreviewError] = useState('');
  const [previewLoading, setPreviewLoading] = useState(false);
  const [trace, setTrace] = useState<FindingTrace>();
  const [traceStatus, setTraceStatus] = useState<TraceStatus>('idle');
  const [traceError, setTraceError] = useState('');
  const [traceOpen, setTraceOpen] = useState<string[]>([]);
  const [traceReload, setTraceReload] = useState(0);
  const [focusLine, setFocusLine] = useState<number>();
  const selectedId = selected?.id;

  useEffect(() => {
    if (!focusFinding) return;
    setSelected(focusFinding);
  }, [focusFinding]);

  const assetId = selected?.asset_id;
  const contentHash = selected?.content_hash;
  const loadPreview = useCallback(async () => {
    if (!assetId) return;
    setPreviewLoading(true);
    setPreviewError('');
    try {
      const data = await getSkillContentPreview(assetId, contentHash);
      if (contentHash && data.sha256 !== contentHash) {
        throw new Error('Skill 内容版本与风险证据不一致，已停止展示');
      }
      setPreview(data);
    } catch (error) {
      setPreviewError(
        error instanceof Error ? error.message : 'Skill 内容加载失败',
      );
    } finally {
      setPreviewLoading(false);
    }
  }, [assetId, contentHash]);

  useEffect(() => {
    setPreview(null);
    setPreviewError('');
  }, [contentHash]);

  useEffect(() => {
    if (assetId && !preview) void loadPreview();
  }, [assetId, preview, loadPreview]);

  // 数据流独立加载：失败或 404 只影响本区块，不阻塞证据与处置。
  useEffect(() => {
    setFocusLine(undefined);
  }, [selectedId]);

  useEffect(() => {
    if (!selectedId) {
      setTrace(undefined);
      setTraceStatus('idle');
      setTraceError('');
      setTraceOpen([]);
      return;
    }
    let active = true;
    setTrace(undefined);
    setTraceStatus('loading');
    setTraceError('');
    setTraceOpen([]);
    getFindingTrace(selectedId)
      .then((data) => {
        if (!active) return;
        const count = Array.isArray(data?.nodes) ? data.nodes.length : 0;
        setTrace(data);
        setTraceStatus(count > 0 ? 'ready' : 'empty');
        setTraceOpen(count > 0 ? ['trace'] : []);
      })
      .catch((error: unknown) => {
        if (!active) return;
        if (isHttpNotFound(error)) {
          setTrace(undefined);
          setTraceStatus('empty');
          return;
        }
        setTrace(undefined);
        setTraceError(
          error instanceof Error ? error.message : '数据流加载失败',
        );
        setTraceStatus('error');
      });
    return () => {
      active = false;
    };
  }, [selectedId, traceReload]);

  const coverageCount = findings.filter((item) =>
    isCoverageCategory(item.category),
  ).length;
  const riskCount = findings.length - coverageCount;
  const filtered = useMemo(
    () =>
      findings
        .filter(
          (f) =>
            (severity === 'all' || f.severity === severity) &&
            (stateFilter === 'all' || f.state === stateFilter) &&
            `${categoryName(f.category)} ${f.file} ${f.trigger}`
              .toLowerCase()
              .includes(query.toLowerCase()),
        )
        .sort((a, b) => findingSeverity(a) - findingSeverity(b)),
    [findings, severity, query, stateFilter],
  );

  const file = selected ? locateFile(preview, selected.file) : undefined;
  const fileFindings = useMemo(
    () =>
      selected
        ? findings.filter((item) => item.file === selected.file)
        : [],
    [findings, selected],
  );

  const closeDrawer = () => {
    setSelected(undefined);
    onFocusHandled?.();
  };

  return (
    <>
      <section className={styles.panel}>
        <div className={styles.panelHead}>
          <h2>
            风险发现{' '}
            <span style={{ fontWeight: 400 }}>· {riskCount}</span>
            {coverageCount > 0 && (
              <span style={{ fontWeight: 400, marginLeft: 8 }}>
                · {coverageCount} 个覆盖缺口
              </span>
            )}
          </h2>
        </div>
        <div className={styles.toolbar}>
          <Input.Search
            aria-label="搜索风险"
            placeholder="搜索风险或文件路径"
            allowClear
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            style={{ maxWidth: 300 }}
          />
          <Select
            aria-label="按严重度筛选"
            value={severity}
            onChange={setSeverity}
            style={{ width: 150 }}
            options={[
              { value: 'all', label: '全部严重度' },
              ...Object.entries(severityLabels).map(([value, label]) => ({
                value,
                label,
              })),
            ]}
          />
          <Select
            aria-label="处置状态筛选"
            value={stateFilter}
            onChange={setStateFilter}
            style={{ width: 150 }}
            options={[
              { value: 'all', label: '全部处置状态' },
              ...Object.entries(findingStateLabels).map(([value, label]) => ({
                value,
                label,
              })),
            ]}
          />
        </div>
        <Table<Finding>
          rowKey="id"
          loading={loading}
          dataSource={filtered}
          size="middle"
          pagination={
            filtered.length > 10
              ? { pageSize: 10, showSizeChanger: false }
              : false
          }
          scroll={{ x: 760 }}
          locale={{
            emptyText: (
              <Empty
                image={Empty.PRESENTED_IMAGE_SIMPLE}
                description={
                  !hasRun
                    ? '完成检测后，风险和证据会显示在这里'
                    : !complete
                      ? '已完成检查暂无风险发现'
                      : query || severity !== 'all'
                        ? '没有符合筛选条件的风险'
                        : '本次检测未发现风险'
                }
              />
            ),
          }}
          columns={[
            {
              title: '风险与位置',
              render: (_, finding) => (
                <>
                  <Button
                    type="link"
                    className={styles.findingTitle}
                    onClick={() => setSelected(finding)}
                  >
                    {categoryName(finding.category)}
                  </Button>
                  <span className={styles.findingPath}>
                    {finding.file || '组件行为'}
                    {finding.line ? `:${finding.line}` : ''}
                  </span>
                  {isExampleContext(finding.context) && (
                    <Tag
                      color="gold"
                      className={styles.contextTag}
                      title={EXAMPLE_CONTEXT_HINT}
                    >
                      示例/需复核
                    </Tag>
                  )}
                </>
              ),
            },
            {
              title: '严重度',
              width: 95,
              render: (_, finding) =>
                isCoverageCategory(finding.category) ? (
                  <Tag
                    color="default"
                    title="覆盖缺口：检测器未能完整分析此处，不代表已确认风险"
                  >
                    覆盖缺口
                  </Tag>
                ) : (
                  <Tag color={severityColors[finding.severity]}>
                    {severityLabels[finding.severity] ?? finding.severity}
                  </Tag>
                ),
            },
            {
              title: '检查来源',
              width: 130,
              render: (_, finding) => detectorName(finding.detector),
            },
            {
              title: '处置状态',
              width: 110,
              render: (_, finding) =>
                findingStateLabels[finding.state] || finding.state,
            },
            {
              title: '',
              width: 80,
              render: (_, finding) => (
                <Button type="link" onClick={() => setSelected(finding)}>
                  详情
                </Button>
              ),
            },
          ]}
        />
      </section>
      <Drawer
        open={Boolean(selected)}
        title="风险详情"
        onClose={closeDrawer}
        size={760}
      >
        {selected && (
          <div className={styles.evidence}>
            <div className={styles.evidenceHeader}>
              <div className={styles.evidenceTags}>
                {isCoverageCategory(selected.category) ? (
                  <Tag color="default">覆盖缺口</Tag>
                ) : (
                  <Tag color={severityColors[selected.severity]}>
                    {severityLabels[selected.severity]}
                  </Tag>
                )}
                <Tag>{detectorName(selected.detector)}</Tag>
                {isExampleContext(selected.context) && (
                  <Tag color="gold">示例/需复核</Tag>
                )}
                <Tag color="default">
                  {findingStateLabels[selected.state] || selected.state}
                </Tag>
              </div>
              <h2 className={styles.evidenceTitle}>
                {categoryName(selected.category)}
              </h2>
              <p className={styles.evidenceLocation}>
                <FileSearchOutlined /> {selected.file || '组件行为'}
                {selected.line ? ` · 第 ${selected.line} 行` : ''}
                {selected.column_start
                  ? ` · 第 ${selected.column_start}${
                      selected.column_end &&
                      selected.column_end !== selected.column_start
                        ? `–${selected.column_end}`
                        : ''
                    } 列`
                  : ''}
              </p>
            </div>

            {isCoverageCategory(selected.category) && (
              <Alert
                type="warning"
                showIcon
                title="这是覆盖缺口，不是已确认风险"
                description="检测器未能完整分析这里的文件或位置（例如语法解析失败、文件超限），该结果表示检查不完整，请人工复核。"
              />
            )}

            {isExampleContext(selected.context) && (
              <Alert
                type="warning"
                showIcon
                title={`${exampleContextLabel(selected.context)}，需人工确认`}
                description={`${EXAMPLE_CONTEXT_HINT}该命中严重度已按规则降一级，但不会被自动忽略。`}
              />
            )}

            <section className={styles.evidenceSection}>
              <div className={styles.sectionHead}>
                <h3>
                  {selected.detector === 'ai' ? 'AI 判定依据' : '规则判定依据'}
                </h3>
                <span className={styles.sectionHint}>
                  {selected.detector === 'ai'
                    ? '模型给出的触发条件与影响，需结合原文复核'
                    : '基于模式匹配，命中不等于恶意'}
                </span>
              </div>
              <dl className={styles.judgement}>
                <div>
                  <dt>触发条件</dt>
                  <dd className={styles.reasonText}>{selected.trigger || '—'}</dd>
                </div>
                <div>
                  <dt>可能影响</dt>
                  <dd className={styles.reasonText}>{selected.impact || '—'}</dd>
                </div>
                <div>
                  <dt>修复建议</dt>
                  <dd className={styles.reasonText}>
                    {selected.recommendation || '—'}
                  </dd>
                </div>
                <div>
                  <dt>规则 ID</dt>
                  <dd>
                    {selected.rule_id ? (
                      <code>{selected.rule_id}</code>
                    ) : (
                      '—'
                    )}
                  </dd>
                </div>
                <div>
                  <dt>命中片段</dt>
                  <dd>
                    {selected.quote ? (
                      <code className={styles.evidenceQuote}>
                        {selected.quote}
                      </code>
                    ) : (
                      '—'
                    )}
                    {selected.evidence_redacted && (
                      <span className={styles.redactedHint}>
                        <Tag color="default">已脱敏</Tag>
                        原文需授权预览，此页不展示密钥原文。
                      </span>
                    )}
                  </dd>
                </div>
                {isExampleContext(selected.context) && (
                  <div>
                    <dt>示例上下文</dt>
                    <dd>
                      {exampleContextLabel(selected.context)}（严重度已降一级）
                    </dd>
                  </div>
                )}
              </dl>
            </section>

            <section className={styles.evidenceSection}>
              <div className={styles.sectionHead}>
                <h3>证据高亮</h3>
                <span className={styles.sectionHint}>
                  同文件内的所有风险行都会标出
                </span>
              </div>
              <EvidenceViewer
                finding={selected}
                file={file}
                fileFindings={fileFindings}
                loading={previewLoading && !preview}
                error={previewError}
                onRetry={() => void loadPreview()}
                focusLine={focusLine}
              />
            </section>

            <section className={styles.evidenceSection}>
              <Collapse
                size="small"
                ghost
                className={styles.traceSection}
                activeKey={traceOpen}
                onChange={(keys) =>
                  setTraceOpen(
                    (Array.isArray(keys) ? keys : [keys]).map((key) =>
                      String(key),
                    ),
                  )
                }
                items={[
                  {
                    key: 'trace',
                    label: (
                      <span className={styles.traceSectionLabel}>
                        {trace?.origin === 'evidence' ? '判定链路' : '数据流'}
                        <span className={styles.sectionHint}>
                          {trace?.origin === 'evidence'
                            ? '证据 → 判定依据 → 结论，由命中字段合成'
                            : 'AST 来源 → 危险汇聚点路径'}
                        </span>
                      </span>
                    ),
                    extra:
                      traceStatus === 'ready' && trace ? (
                        <Tag color="default">
                          {trace.nodes?.length ?? 0} 节点 ·{' '}
                          {trace.edges?.length ?? 0} 条边
                        </Tag>
                      ) : undefined,
                    children:
                      traceStatus === 'loading' ? (
                        <Skeleton active paragraph={{ rows: 3 }} />
                      ) : traceStatus === 'error' ? (
                        <Alert
                          type="warning"
                          showIcon
                          title="数据流加载失败"
                          description={traceError}
                          action={
                            <Button
                              size="small"
                              onClick={() => setTraceReload((n) => n + 1)}
                            >
                              重试
                            </Button>
                          }
                        />
                      ) : traceStatus === 'empty' ? (
                        <p className={styles.traceEmpty}>{TRACE_EMPTY_HINT}</p>
                      ) : trace ? (
                        <FindingTraceCanvas
                          trace={trace}
                          target={{
                            file: selected.file,
                            line: selected.line,
                          }}
                          onFocusLine={setFocusLine}
                        />
                      ) : (
                        <p className={styles.traceEmpty}>{TRACE_EMPTY_HINT}</p>
                      ),
                  },
                ]}
              />
            </section>

            <section className={styles.evidenceSection}>
              <Collapse
                size="small"
                ghost
                className={styles.traceSection}
                items={[
                  {
                    key: 'meta',
                    label: (
                      <span className={styles.traceSectionLabel}>
                        检测信息
                        <span className={styles.sectionHint}>
                          检测器、内容版本与证据哈希
                        </span>
                      </span>
                    ),
                    children: (
                      <dl className={styles.judgement}>
                        <div>
                          <dt>检测器</dt>
                          <dd>{detectorName(selected.detector)}</dd>
                        </div>
                        {selected.detector_version && (
                          <div>
                            <dt>检测器版本</dt>
                            <dd>
                              <code>{selected.detector_version}</code>
                            </dd>
                          </div>
                        )}
                        <div>
                          <dt>内容版本</dt>
                          <dd>
                            <code title={selected.content_hash}>
                              {selected.content_hash
                                ? selected.content_hash.slice(0, 12)
                                : '—'}
                            </code>
                          </dd>
                        </div>
                        <div>
                          <dt>证据哈希</dt>
                          <dd>
                            <code title={selected.evidence_hash}>
                              {selected.evidence_hash
                                ? `${selected.evidence_hash.slice(0, 16)}…`
                                : '—'}
                            </code>
                          </dd>
                        </div>
                      </dl>
                    ),
                  },
                ]}
              />
            </section>

            {canTriage && (
              <TriageForm
                finding={selected}
                onChanged={(finding) => {
                  setSelected(finding);
                  onChanged?.();
                }}
              />
            )}
          </div>
        )}
      </Drawer>
    </>
  );
}
