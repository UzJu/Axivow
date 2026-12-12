import { FileSearchOutlined } from '@ant-design/icons';
import { getIntl, useIntl } from '@umijs/max';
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
import { PagedFooter } from '@/components/PagedFooter';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import type { Finding } from '@/services/ant-design-pro/api';
import {
  type FindingTrace,
  getFindingTrace,
  getRunFindingsPage,
  getSkillContentPreview,
  isHttpNotFound,
  type SkillPreview,
  type SkillPreviewFile,
} from '@/services/axivow/assessments';
import FindingTraceCanvas from './finding-trace';
import {
  categoryName,
  detectorName,
  type EvidenceView,
  exampleContextHint,
  exampleContextLabel,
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
  critical: 'var(--ant-color-error-text, #b42318)',
  high: 'var(--ant-color-error, #f04438)',
  medium: 'var(--ant-color-warning, #f79009)',
  low: 'var(--ant-color-info, #2e90fa)',
  info: 'var(--ant-color-text-tertiary, #98a2b3)',
};
const MAX_RENDERED_LINES = 1200;
/** 风险发现每页条数；后端按 id 游标分页且不返回 total。 */
const PAGE_SIZE = 10;

type TraceStatus = 'idle' | 'loading' | 'ready' | 'empty' | 'error';
function traceEmptyHint() {
  return getIntl().formatMessage({
    id: 'pages.skills.detail.traceEmptyHint',
    defaultMessage: '暂无可展示的链路：该 finding 没有可用的证据或 AST 路径',
  });
}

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
function renderLineText(text: string, span?: { start: number; end: number }) {
  const runes = Array.from(text);
  if (!span || runes.length === 0) return text || ' ';
  const start = Math.max(0, Math.min(runes.length, span.start - 1));
  const end = Math.max(start + 1, Math.min(runes.length, span.end));
  return (
    <>
      {runes.slice(0, start).join('')}
      <mark className={styles.columnMark}>
        {runes.slice(start, end).join('')}
      </mark>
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
  const intl = useIntl();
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
        title={intl.formatMessage({
          id: 'pages.skills.detail.fileContentLoadFailed',
          defaultMessage: '无法读取 Skill 文件内容',
        })}
        description={error}
        action={
          <Button size="small" onClick={onRetry}>
            {intl.formatMessage({
              id: 'pages.skills.detail.retry',
              defaultMessage: '重试',
            })}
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
        title={intl.formatMessage({
          id: 'pages.skills.detail.fileNotInPreview',
          defaultMessage: '该文件不在内容预览中',
        })}
        description={intl.formatMessage({
          id: 'pages.skills.detail.fileNotInPreviewDescription',
          defaultMessage:
            '文件可能为二进制、已被截断，或当前账号没有读取 Skill 内容的权限。',
        })}
      />
    );
  }
  if (file.binary || typeof file.content !== 'string') {
    return (
      <Typography.Paragraph type="secondary">
        {intl.formatMessage(
          {
            id: 'pages.skills.detail.binaryNoContent',
            defaultMessage: '二进制文件不展示内容：{path} · {size} 字节',
          },
          { path: file.path, size: file.size },
        )}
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
          {intl.formatMessage(
            {
              id: 'pages.skills.detail.fileRiskCount',
              defaultMessage: '本文件 {count} 处风险',
            },
            { count: fileFindings.length },
          )}
          {highest
            ? intl.formatMessage(
                {
                  id: 'pages.skills.detail.highestSeverity',
                  defaultMessage: ' · 最高{level}',
                },
                {
                  level: severityLabels[highest.severity] ?? highest.severity,
                },
              )
            : ''}
          {file.truncated
            ? intl.formatMessage({
                id: 'pages.skills.detail.previewTruncated',
                defaultMessage: ' · 预览已截断',
              })
            : ''}
        </span>
      </div>
      <div className={styles.codeToolbar}>
        <span className={styles.codeViewLabel}>
          {intl.formatMessage({
            id: 'pages.skills.detail.view',
            defaultMessage: '视图',
          })}
        </span>
        <Segmented
          size="small"
          value={view}
          onChange={(value) => setView(value as EvidenceView)}
          options={[
            {
              value: 'raw',
              label: intl.formatMessage({
                id: 'pages.skills.detail.viewRaw',
                defaultMessage: '原文',
              }),
            },
            { value: 'nfkc', label: 'NFKC' },
            {
              value: 'dehidden',
              label: intl.formatMessage({
                id: 'pages.skills.detail.viewDehidden',
                defaultMessage: '去隐藏字符',
              }),
            },
          ]}
        />
        <span className={styles.sectionHint}>
          {view === 'raw'
            ? intl.formatMessage({
                id: 'pages.skills.detail.viewRawHint',
                defaultMessage: '按原文行列高亮',
              })
            : intl.formatMessage({
                id: 'pages.skills.detail.viewNormalizedHint',
                defaultMessage: '归一化视图，列号按原行',
              })}
        </span>
      </div>
      {lines.length > MAX_RENDERED_LINES && (
        <p className={styles.codeNotice}>
          {intl.formatMessage(
            {
              id: 'pages.skills.detail.renderRange',
              defaultMessage:
                '文件较大，仅显示第 {from}–{to} 行（共 {total} 行）。',
            },
            { from, to, total: lines.length },
          )}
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
                      boxShadow: `inset 3px 0 0 ${focused ? 'var(--ant-color-primary, #3158d9)' : tone}`,
                    }
                  : focused
                    ? {
                        background: 'var(--ant-color-primary-bg, #f0f3ff)',
                        boxShadow:
                          'inset 3px 0 0 var(--ant-color-primary, #3158d9)',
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
                    ? intl.formatMessage(
                        {
                          id: 'pages.skills.detail.lineFindingCount',
                          defaultMessage: '{count} 项',
                        },
                        { count: lineMarks.length },
                      )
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
  assetId,
  runId,
  refreshKey = 0,
  hasRun,
  complete,
  canTriage = false,
  onChanged,
  focusFinding,
  onFocusHandled,
}: {
  assetId?: string;
  runId?: string;
  /** 父页面重新加载任务后递增，用于刷新当前页的风险发现。 */
  refreshKey?: number;
  hasRun: boolean;
  complete: boolean;
  canTriage?: boolean;
  onChanged?: () => void;
  focusFinding?: Finding;
  onFocusHandled?: () => void;
}) {
  const intl = useIntl();
  const [severity, setSeverity] = useState('all');
  const [stateFilter, setStateFilter] = useState('all');
  const [query, setQuery] = useState('');
  // 按 run 的 findings 游标分页；severity/state 由服务端过滤，key 变化时回到
  // 第一页。后端不返回 total，页头计数按已加载页展示并标注是否还有下一页。
  const paged = usePagedList<Finding>({
    key: `${assetId ?? ''}|${runId ?? ''}|${severity}|${stateFilter}`,
    enabled: Boolean(assetId && runId),
    fetcher: (cursor) =>
      getRunFindingsPage(assetId ?? '', runId ?? '', {
        cursor,
        limit: PAGE_SIZE,
        severity: severity === 'all' ? undefined : severity,
        state: stateFilter === 'all' ? undefined : stateFilter,
      }),
  });
  const findings = paged.items;
  // 父页面刷新（按钮重载、处置成功）后递增 refreshKey，重新拉取当前页；
  // 首次挂载不算一次外部刷新。
  const refreshKeyRef = useRef(refreshKey);
  useEffect(() => {
    if (refreshKeyRef.current === refreshKey) return;
    refreshKeyRef.current = refreshKey;
    paged.reload();
  }, [refreshKey, paged.reload]);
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

  const selectedAssetId = selected?.asset_id;
  const contentHash = selected?.content_hash;
  const loadPreview = useCallback(async () => {
    if (!selectedAssetId) return;
    setPreviewLoading(true);
    setPreviewError('');
    try {
      const data = await getSkillContentPreview(selectedAssetId, contentHash);
      if (contentHash && data.sha256 !== contentHash) {
        throw new Error(
          getIntl().formatMessage({
            id: 'pages.skills.detail.contentHashMismatch',
            defaultMessage: 'Skill 内容版本与风险证据不一致，已停止展示',
          }),
        );
      }
      setPreview(data);
    } catch (error) {
      setPreviewError(
        error instanceof Error
          ? error.message
          : getIntl().formatMessage({
              id: 'pages.skills.detail.contentLoadFailed',
              defaultMessage: 'Skill 内容加载失败',
            }),
      );
    } finally {
      setPreviewLoading(false);
    }
  }, [selectedAssetId, contentHash]);

  useEffect(() => {
    setPreview(null);
    setPreviewError('');
  }, [contentHash]);

  useEffect(() => {
    if (selectedAssetId && !preview) void loadPreview();
  }, [selectedAssetId, preview, loadPreview]);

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
          error instanceof Error
            ? error.message
            : getIntl().formatMessage({
                id: 'pages.skills.detail.traceLoadFailed',
                defaultMessage: '数据流加载失败',
              }),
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
        .filter((f) =>
          `${categoryName(f.category)} ${f.file} ${f.trigger}`
            .toLowerCase()
            .includes(query.toLowerCase()),
        )
        .sort((a, b) => findingSeverity(a) - findingSeverity(b)),
    [findings, query],
  );

  const file = selected ? locateFile(preview, selected.file) : undefined;
  const fileFindings = useMemo(
    () =>
      selected ? findings.filter((item) => item.file === selected.file) : [],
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
            {intl.formatMessage({
              id: 'pages.skills.detail.findingsTitle',
              defaultMessage: '风险发现',
            })}{' '}
            <span style={{ fontWeight: 400 }}>
              ·{' '}
              {intl.formatMessage(
                {
                  id: 'pages.skills.detail.loadedCount',
                  defaultMessage: '已加载 {count}',
                },
                { count: riskCount },
              )}
              {paged.hasNext ? '+' : ''}
            </span>
            {coverageCount > 0 && (
              <span style={{ fontWeight: 400, marginLeft: 8 }}>
                {intl.formatMessage(
                  {
                    id: 'pages.skills.detail.coverageGapCount',
                    defaultMessage: '· {count} 个覆盖缺口',
                  },
                  {
                    count: paged.hasNext ? `${coverageCount}+` : coverageCount,
                  },
                )}
              </span>
            )}
          </h2>
        </div>
        <div className={styles.toolbar}>
          <Input.Search
            aria-label={intl.formatMessage({
              id: 'pages.skills.detail.searchFindings',
              defaultMessage: '搜索风险',
            })}
            placeholder={intl.formatMessage({
              id: 'pages.skills.detail.searchFindingsPlaceholder',
              defaultMessage: '搜索风险或文件路径',
            })}
            allowClear
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            style={{ maxWidth: 300 }}
          />
          <Select
            aria-label={intl.formatMessage({
              id: 'pages.skills.detail.filterBySeverity',
              defaultMessage: '按严重度筛选',
            })}
            value={severity}
            onChange={setSeverity}
            style={{ width: 150 }}
            options={[
              {
                value: 'all',
                label: intl.formatMessage({
                  id: 'pages.skills.detail.allSeverities',
                  defaultMessage: '全部严重度',
                }),
              },
              ...Object.entries(severityLabels).map(([value, label]) => ({
                value,
                label,
              })),
            ]}
          />
          <Select
            aria-label={intl.formatMessage({
              id: 'pages.skills.detail.filterByState',
              defaultMessage: '处置状态筛选',
            })}
            value={stateFilter}
            onChange={setStateFilter}
            style={{ width: 150 }}
            options={[
              {
                value: 'all',
                label: intl.formatMessage({
                  id: 'pages.skills.detail.allStates',
                  defaultMessage: '全部处置状态',
                }),
              },
              ...Object.entries(findingStateLabels).map(([value, label]) => ({
                value,
                label,
              })),
            ]}
          />
        </div>
        {query ? (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.skills.detail.searchCurrentPage',
              defaultMessage:
                '搜索仅作用于当前页已加载的风险；翻页后需要重新确认结果。',
            })}
          </Typography.Text>
        ) : null}
        {paged.error ? (
          <Alert
            type="warning"
            showIcon
            title={intl.formatMessage({
              id: 'component.assetRisk.panel.findingsLoadFailed',
              defaultMessage: '检测发现加载失败',
            })}
            description={pagedFailureNote(paged.error, paged.lastSuccessAt)}
            action={
              <Button size="small" onClick={paged.reload}>
                {intl.formatMessage({
                  id: 'pages.skills.detail.retry',
                  defaultMessage: '重试',
                })}
              </Button>
            }
            style={{ marginBottom: 12 }}
          />
        ) : null}
        <Table<Finding>
          rowKey="id"
          loading={paged.loading}
          dataSource={filtered}
          size="middle"
          pagination={false}
          scroll={{ x: 760 }}
          locale={{
            emptyText: (
              <Empty
                image={Empty.PRESENTED_IMAGE_SIMPLE}
                description={
                  !hasRun
                    ? intl.formatMessage({
                        id: 'pages.skills.detail.emptyNoRun',
                        defaultMessage: '完成检测后，风险和证据会显示在这里',
                      })
                    : !complete
                      ? intl.formatMessage({
                          id: 'pages.skills.detail.emptyIncomplete',
                          defaultMessage: '已完成检查暂无风险发现',
                        })
                      : query || severity !== 'all' || stateFilter !== 'all'
                        ? intl.formatMessage({
                            id: 'pages.skills.detail.emptyFiltered',
                            defaultMessage: '没有符合筛选条件的风险',
                          })
                        : intl.formatMessage({
                            id: 'pages.skills.detail.emptyNoRisk',
                            defaultMessage: '本次检测未发现风险',
                          })
                }
              />
            ),
          }}
          columns={[
            {
              title: intl.formatMessage({
                id: 'pages.skills.detail.col.riskAndLocation',
                defaultMessage: '风险与位置',
              }),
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
                    {finding.file ||
                      intl.formatMessage({
                        id: 'pages.skills.detail.componentBehavior',
                        defaultMessage: '组件行为',
                      })}
                    {finding.line ? `:${finding.line}` : ''}
                  </span>
                  {isExampleContext(finding.context) && (
                    <Tag
                      color="gold"
                      className={styles.contextTag}
                      title={exampleContextHint()}
                    >
                      {intl.formatMessage({
                        id: 'pages.skills.detail.exampleNeedsReview',
                        defaultMessage: '示例/需复核',
                      })}
                    </Tag>
                  )}
                </>
              ),
            },
            {
              title: intl.formatMessage({
                id: 'pages.skills.detail.col.severity',
                defaultMessage: '严重度',
              }),
              width: 95,
              render: (_, finding) =>
                isCoverageCategory(finding.category) ? (
                  <Tag
                    color="default"
                    title={intl.formatMessage({
                      id: 'pages.skills.detail.coverageGapTooltip',
                      defaultMessage:
                        '覆盖缺口：检测器未能完整分析此处，不代表已确认风险',
                    })}
                  >
                    {intl.formatMessage({
                      id: 'pages.skills.detail.coverageGap',
                      defaultMessage: '覆盖缺口',
                    })}
                  </Tag>
                ) : (
                  <Tag color={severityColors[finding.severity]}>
                    {severityLabels[finding.severity] ?? finding.severity}
                  </Tag>
                ),
            },
            {
              title: intl.formatMessage({
                id: 'pages.skills.detail.col.source',
                defaultMessage: '检查来源',
              }),
              width: 130,
              render: (_, finding) => detectorName(finding.detector),
            },
            {
              title: intl.formatMessage({
                id: 'pages.skills.detail.col.disposition',
                defaultMessage: '处置状态',
              }),
              width: 110,
              render: (_, finding) =>
                findingStateLabels[finding.state] || finding.state,
            },
            {
              title: '',
              width: 80,
              render: (_, finding) => (
                <Button type="link" onClick={() => setSelected(finding)}>
                  {intl.formatMessage({
                    id: 'pages.skills.detail.details',
                    defaultMessage: '详情',
                  })}
                </Button>
              ),
            },
          ]}
        />
        {findings.length > 0 ? (
          <PagedFooter
            list={paged}
            pageSize={PAGE_SIZE}
            style={{ marginTop: 12, textAlign: 'right' }}
          />
        ) : null}
      </section>
      <Drawer
        open={Boolean(selected)}
        title={intl.formatMessage({
          id: 'pages.skills.detail.findingDetailTitle',
          defaultMessage: '风险详情',
        })}
        onClose={closeDrawer}
        size={760}
      >
        {selected && (
          <div className={styles.evidence}>
            <div className={styles.evidenceHeader}>
              <div className={styles.evidenceTags}>
                {isCoverageCategory(selected.category) ? (
                  <Tag color="default">
                    {intl.formatMessage({
                      id: 'pages.skills.detail.coverageGap',
                      defaultMessage: '覆盖缺口',
                    })}
                  </Tag>
                ) : (
                  <Tag color={severityColors[selected.severity]}>
                    {severityLabels[selected.severity]}
                  </Tag>
                )}
                <Tag>{detectorName(selected.detector)}</Tag>
                {isExampleContext(selected.context) && (
                  <Tag color="gold">
                    {intl.formatMessage({
                      id: 'pages.skills.detail.exampleNeedsReview',
                      defaultMessage: '示例/需复核',
                    })}
                  </Tag>
                )}
                <Tag color="default">
                  {findingStateLabels[selected.state] || selected.state}
                </Tag>
              </div>
              <h2 className={styles.evidenceTitle}>
                {categoryName(selected.category)}
              </h2>
              <p className={styles.evidenceLocation}>
                <FileSearchOutlined />{' '}
                {selected.file ||
                  intl.formatMessage({
                    id: 'pages.skills.detail.componentBehavior',
                    defaultMessage: '组件行为',
                  })}
                {selected.line
                  ? intl.formatMessage(
                      {
                        id: 'pages.skills.detail.lineNumber',
                        defaultMessage: ' · 第 {line} 行',
                      },
                      { line: selected.line },
                    )
                  : ''}
                {selected.column_start
                  ? intl.formatMessage(
                      {
                        id: 'pages.skills.detail.columnRange',
                        defaultMessage: ' · 第 {start}{end} 列',
                      },
                      {
                        start: selected.column_start,
                        end:
                          selected.column_end &&
                          selected.column_end !== selected.column_start
                            ? `–${selected.column_end}`
                            : '',
                      },
                    )
                  : ''}
              </p>
            </div>

            <section className={styles.evidenceSection}>
              <div className={styles.sectionHead}>
                <h3>
                  {selected.detector === 'ai'
                    ? intl.formatMessage({
                        id: 'pages.skills.detail.aiJudgementBasis',
                        defaultMessage: 'AI 判定依据',
                      })
                    : intl.formatMessage({
                        id: 'pages.skills.detail.ruleJudgementBasis',
                        defaultMessage: '规则判定依据',
                      })}
                </h3>
                <span className={styles.sectionHint}>
                  {selected.detector === 'ai'
                    ? intl.formatMessage({
                        id: 'pages.skills.detail.aiJudgementHint',
                        defaultMessage:
                          '模型给出的触发条件与影响，需结合原文复核',
                      })
                    : intl.formatMessage({
                        id: 'pages.skills.detail.ruleJudgementHint',
                        defaultMessage: '基于模式匹配，命中不等于恶意',
                      })}
                </span>
              </div>
              <dl className={styles.judgement}>
                <div>
                  <dt>
                    {intl.formatMessage({
                      id: 'pages.skills.detail.trigger',
                      defaultMessage: '触发条件',
                    })}
                  </dt>
                  <dd className={styles.reasonText}>
                    {selected.trigger || '—'}
                  </dd>
                </div>
                <div>
                  <dt>
                    {intl.formatMessage({
                      id: 'pages.skills.detail.impact',
                      defaultMessage: '可能影响',
                    })}
                  </dt>
                  <dd className={styles.reasonText}>
                    {selected.impact || '—'}
                  </dd>
                </div>
                <div>
                  <dt>
                    {intl.formatMessage({
                      id: 'pages.skills.detail.recommendation',
                      defaultMessage: '修复建议',
                    })}
                  </dt>
                  <dd className={styles.reasonText}>
                    {selected.recommendation || '—'}
                  </dd>
                </div>
                <div>
                  <dt>
                    {intl.formatMessage({
                      id: 'pages.skills.detail.ruleId',
                      defaultMessage: '规则 ID',
                    })}
                  </dt>
                  <dd>
                    {selected.rule_id ? <code>{selected.rule_id}</code> : '—'}
                  </dd>
                </div>
                <div>
                  <dt>
                    {intl.formatMessage({
                      id: 'pages.skills.detail.matchedExcerpt',
                      defaultMessage: '命中片段',
                    })}
                  </dt>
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
                        <Tag color="default">
                          {intl.formatMessage({
                            id: 'pages.skills.detail.redacted',
                            defaultMessage: '已脱敏',
                          })}
                        </Tag>
                        {intl.formatMessage({
                          id: 'pages.skills.detail.redactedHint',
                          defaultMessage:
                            '原文需授权预览，此页不展示密钥原文。',
                        })}
                      </span>
                    )}
                  </dd>
                </div>
                {isExampleContext(selected.context) && (
                  <div>
                    <dt>
                      {intl.formatMessage({
                        id: 'pages.skills.detail.exampleContext',
                        defaultMessage: '示例上下文',
                      })}
                    </dt>
                    <dd>
                      {intl.formatMessage(
                        {
                          id: 'pages.skills.detail.exampleContextValue',
                          defaultMessage: '{context}（严重度已降一级）',
                        },
                        { context: exampleContextLabel(selected.context) },
                      )}
                    </dd>
                  </div>
                )}
              </dl>
            </section>

            <section className={styles.evidenceSection}>
              <div className={styles.sectionHead}>
                <h3>
                  {intl.formatMessage({
                    id: 'pages.skills.detail.evidenceHighlight',
                    defaultMessage: '证据高亮',
                  })}
                </h3>
                <span className={styles.sectionHint}>
                  {intl.formatMessage({
                    id: 'pages.skills.detail.evidenceHighlightHint',
                    defaultMessage: '同文件内的所有风险行都会标出',
                  })}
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
                        {trace?.origin === 'evidence'
                          ? intl.formatMessage({
                              id: 'pages.skills.detail.judgementChain',
                              defaultMessage: '判定链路',
                            })
                          : intl.formatMessage({
                              id: 'pages.skills.detail.dataFlow',
                              defaultMessage: '数据流',
                            })}
                        <span className={styles.sectionHint}>
                          {trace?.origin === 'evidence'
                            ? intl.formatMessage({
                                id: 'pages.skills.detail.judgementChainHint',
                                defaultMessage:
                                  '证据 → 判定依据 → 结论，由命中字段合成',
                              })
                            : intl.formatMessage({
                                id: 'pages.skills.detail.dataFlowHint',
                                defaultMessage: 'AST 来源 → 危险汇聚点路径',
                              })}
                        </span>
                      </span>
                    ),
                    extra:
                      traceStatus === 'ready' && trace ? (
                        <Tag color="default">
                          {intl.formatMessage(
                            {
                              id: 'pages.skills.detail.traceNodeEdgeCount',
                              defaultMessage: '{nodes} 节点 · {edges} 条边',
                            },
                            {
                              nodes: trace.nodes?.length ?? 0,
                              edges: trace.edges?.length ?? 0,
                            },
                          )}
                        </Tag>
                      ) : undefined,
                    children:
                      traceStatus === 'loading' ? (
                        <Skeleton active paragraph={{ rows: 3 }} />
                      ) : traceStatus === 'error' ? (
                        <Alert
                          type="warning"
                          showIcon
                          title={intl.formatMessage({
                            id: 'pages.skills.detail.traceLoadFailed',
                            defaultMessage: '数据流加载失败',
                          })}
                          description={traceError}
                          action={
                            <Button
                              size="small"
                              onClick={() => setTraceReload((n) => n + 1)}
                            >
                              {intl.formatMessage({
                                id: 'pages.skills.detail.retry',
                                defaultMessage: '重试',
                              })}
                            </Button>
                          }
                        />
                      ) : traceStatus === 'empty' ? (
                        <p className={styles.traceEmpty}>{traceEmptyHint()}</p>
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
                        <p className={styles.traceEmpty}>{traceEmptyHint()}</p>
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
                        {intl.formatMessage({
                          id: 'pages.skills.detail.detectionInfo',
                          defaultMessage: '检测信息',
                        })}
                        <span className={styles.sectionHint}>
                          {intl.formatMessage({
                            id: 'pages.skills.detail.detectionInfoHint',
                            defaultMessage: '检测器、内容版本与证据哈希',
                          })}
                        </span>
                      </span>
                    ),
                    children: (
                      <dl className={styles.judgement}>
                        <div>
                          <dt>
                            {intl.formatMessage({
                              id: 'pages.skills.detail.detector',
                              defaultMessage: '检测器',
                            })}
                          </dt>
                          <dd>{detectorName(selected.detector)}</dd>
                        </div>
                        {selected.detector_version && (
                          <div>
                            <dt>
                              {intl.formatMessage({
                                id: 'pages.skills.detail.detectorVersion',
                                defaultMessage: '检测器版本',
                              })}
                            </dt>
                            <dd>
                              <code>{selected.detector_version}</code>
                            </dd>
                          </div>
                        )}
                        <div>
                          <dt>
                            {intl.formatMessage({
                              id: 'pages.skills.detail.contentVersion',
                              defaultMessage: '内容版本',
                            })}
                          </dt>
                          <dd>
                            <code title={selected.content_hash}>
                              {selected.content_hash
                                ? selected.content_hash.slice(0, 12)
                                : '—'}
                            </code>
                          </dd>
                        </div>
                        <div>
                          <dt>
                            {intl.formatMessage({
                              id: 'pages.skills.detail.evidenceHash',
                              defaultMessage: '证据哈希',
                            })}
                          </dt>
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
                  paged.reload();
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
