import { ReloadOutlined, SafetyCertificateOutlined } from '@ant-design/icons';
import { useIntl, useModel, useSearchParams } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Col,
  Input,
  Row,
  Select,
  Space,
  Statistic,
  Typography,
} from 'antd';
import { useCallback, useState } from 'react';
import { SectionCard } from '@/components/SecurityPage';
import DetectionFindings, {
  type DetectionFindingsFilters,
  type DetectionFindingsSummary,
} from '../detection-findings';

const PAGE_SIZE = 20;

const emptySummary: DetectionFindingsSummary = {
  findings: [],
  hasMore: false,
};

function positiveNumber(value: string | null, fallback: number) {
  const parsed = Number(value);
  return Number.isInteger(parsed) && parsed > 0 ? parsed : fallback;
}

type Props = {
  /** 外层刷新按钮递增该值以重新加载；告警页与检测结论共享页面头部。 */
  refreshKey?: number;
  onRefresh?: () => void;
  /**
   * URL 参数前缀。检测结论与告警共用同一页面，status/page/q 等键必须
   * 命名空间隔离，否则切换视图会互相覆盖筛选条件。
   */
  paramPrefix?: string;
};

/**
 * 运行时告警页的“检测结论”视图：跨会话查看家族级 AI findings，按家族、
 * 结论、状态、覆盖与关键词筛选，并支持确认/误报。后端权限仍要求
 * runtime:judgment_read；本视图只负责给出清晰的无权限提示。
 */
export default function RuntimeDetectionFindingsView({
  refreshKey = 0,
  onRefresh,
  paramPrefix = '',
}: Props) {
  const intl = useIntl();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canRead = permissions.includes('runtime:judgment_read');
  const canTriage = permissions.includes('runtime:triage');
  const [searchParams, setSearchParams] = useSearchParams();

  const paramName = useCallback(
    (key: string) => `${paramPrefix}${key}`,
    [paramPrefix],
  );
  const readParam = useCallback(
    (key: string) => searchParams.get(paramName(key)) ?? undefined,
    [paramName, searchParams],
  );

  const [filters, setFilters] = useState<DetectionFindingsFilters>(() => ({
    family: readParam('family'),
    verdict: readParam('verdict'),
    status: readParam('status'),
    coverage_state: readParam('coverage_state'),
    q: readParam('q'),
  }));
  const [qDraft, setQDraft] = useState(() => readParam('q') ?? '');
  const [page, setPage] = useState(() =>
    positiveNumber(readParam('page') ?? null, 1),
  );
  const [pageSize, setPageSize] = useState(() =>
    positiveNumber(readParam('page_size') ?? null, PAGE_SIZE),
  );
  const [summary, setSummary] =
    useState<DetectionFindingsSummary>(emptySummary);

  const syncQuery = useCallback(
    (patch: Record<string, string | number | undefined>) => {
      const next = new URLSearchParams(searchParams);
      for (const [key, value] of Object.entries(patch)) {
        const name = paramName(key);
        if (value === undefined || value === '') next.delete(name);
        else next.set(name, String(value));
      }
      setSearchParams(next, { replace: true });
    },
    [paramName, searchParams, setSearchParams],
  );

  const updateFilter = (
    key: keyof DetectionFindingsFilters,
    value?: string,
  ) => {
    setFilters((prev) => {
      const next = { ...prev };
      if (value) next[key] = value;
      else delete next[key];
      return next;
    });
    setPage(1);
    syncQuery({ [key]: value || undefined, page: undefined });
  };

  const applySearch = (value: string) => {
    const next = value.trim();
    setQDraft(next);
    updateFilter('q', next || undefined);
  };

  const resetFilters = () => {
    setFilters({});
    setQDraft('');
    setPage(1);
    syncQuery({
      family: undefined,
      verdict: undefined,
      status: undefined,
      coverage_state: undefined,
      q: undefined,
      page: undefined,
    });
  };

  const handlePageChange = (nextPage: number, nextSize: number) => {
    if (nextSize !== pageSize) {
      setPageSize(nextSize);
      setPage(1);
      syncQuery({ page_size: nextSize, page: undefined });
      return;
    }
    setPage(nextPage);
    syncQuery({ page: nextPage, page_size: pageSize });
  };

  const handleLoaded = useCallback(
    (next: DetectionFindingsSummary) => setSummary(next),
    [],
  );

  const activeFilters = [
    filters.family,
    filters.verdict,
    filters.status,
    filters.coverage_state,
    filters.q,
  ].filter(Boolean).length;
  const findings = summary.findings;
  const metadata = summary.metadata;
  const malicious = findings.filter(
    (item) => item.verdict === 'malicious',
  ).length;
  const needsReview = findings.filter(
    (item) => item.status === 'open' || item.status === 'needs_review',
  ).length;
  const incompleteCoverage = findings.filter((item) => {
    const state = item.coverage?.state;
    return Boolean(state && state !== 'complete');
  }).length;

  return (
    <>
      <Row gutter={[12, 12]}>
        {[
          {
            key: 'total',
            label: intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.totalLabel',
              defaultMessage: '筛选结果 · 结论总数',
            }),
            value: canRead ? (summary.total ?? findings.length) : '—',
            note:
              summary.total === undefined && canRead
                ? intl.formatMessage({
                    id: 'pages.runtime.alerts.findingsView.totalMissing',
                    defaultMessage: '后端未返回总数',
                  })
                : undefined,
          },
          {
            key: 'malicious',
            label: intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.maliciousLabel',
              defaultMessage: '已加载 · 恶意',
            }),
            value: canRead ? malicious : '—',
            note: undefined,
          },
          {
            key: 'review',
            label: intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.reviewLabel',
              defaultMessage: '已加载 · 待复核',
            }),
            value: canRead ? needsReview : '—',
            note: undefined,
          },
          {
            key: 'coverage',
            label: intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.coverageLabel',
              defaultMessage: '已加载 · 覆盖不足',
            }),
            value: canRead ? incompleteCoverage : '—',
            note: intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.coverageNote',
              defaultMessage: '覆盖不足时结论不能当作安全通过',
            }),
          },
        ].map((item) => (
          <Col key={item.key} xs={24} sm={12} xl={6}>
            <Card
              size="small"
              variant="outlined"
              styles={{ body: { padding: 16 } }}
            >
              <Statistic
                title={item.label}
                value={item.value}
                styles={{ content: { fontSize: 22 } }}
              />
              {item.note ? (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {item.note}
                </Typography.Text>
              ) : null}
            </Card>
          </Col>
        ))}
      </Row>

      {!canRead ? (
        <Alert
          type="warning"
          showIcon
          icon={<SafetyCertificateOutlined />}
          title={intl.formatMessage({
            id: 'pages.runtime.alerts.findingsView.missingPermission',
            defaultMessage: '缺少 runtime:judgment_read 权限',
          })}
          description={intl.formatMessage({
            id: 'pages.runtime.alerts.findingsView.missingPermissionNote',
            defaultMessage:
              '检测结论接口需要 runtime:judgment_read。当前账号可查看运行时基础数据，但不能查看 AI 检测结论。',
          })}
        />
      ) : null}

      <SectionCard
        title={intl.formatMessage({
          id: 'pages.runtime.alerts.findingsView.sectionTitle',
          defaultMessage: '检测结论列表',
        })}
        subtitle={`${intl.formatMessage({
          id: 'pages.runtime.alerts.findingsView.sectionSubtitle',
          defaultMessage:
            '跨会话审查家族级检测结论、覆盖范围与原始证据；空结果不代表安全',
        })}${
          activeFilters > 0
            ? ` · ${intl.formatMessage(
                {
                  id: 'pages.runtime.alerts.findingsView.activeFilters',
                  defaultMessage: '{count} 个筛选条件',
                },
                { count: activeFilters },
              )}`
            : ''
        }`}
        extra={
          <Button
            size="small"
            icon={<ReloadOutlined />}
            onClick={() => onRefresh?.()}
          >
            {intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.refresh',
              defaultMessage: '刷新',
            })}
          </Button>
        }
      >
        <Space wrap size={[8, 8]}>
          <Input.Search
            aria-label={intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.searchAria',
              defaultMessage: '搜索检测结论',
            })}
            allowClear
            placeholder={intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.searchPlaceholder',
              defaultMessage: '搜索检测名称、摘要或理由',
            })}
            enterButton={intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.search',
              defaultMessage: '搜索',
            })}
            value={qDraft}
            onChange={(event) => setQDraft(event.target.value)}
            onSearch={applySearch}
            style={{ width: 260 }}
          />
          <Select
            aria-label={intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.familyAria',
              defaultMessage: '检测家族',
            })}
            allowClear
            placeholder={intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.allFamilies',
              defaultMessage: '全部家族',
            })}
            value={filters.family}
            onChange={(value) => updateFilter('family', value)}
            options={metadata?.families}
            style={{ width: 150 }}
          />
          <Select
            aria-label={intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.verdictAria',
              defaultMessage: '检测结论',
            })}
            allowClear
            placeholder={intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.allVerdicts',
              defaultMessage: '全部结论',
            })}
            value={filters.verdict}
            onChange={(value) => updateFilter('verdict', value)}
            options={metadata?.verdicts}
            style={{ width: 140 }}
          />
          <Select
            aria-label={intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.statusAria',
              defaultMessage: '结论状态',
            })}
            allowClear
            placeholder={intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.allStatuses',
              defaultMessage: '全部状态',
            })}
            value={filters.status}
            onChange={(value) => updateFilter('status', value)}
            options={metadata?.statuses}
            style={{ width: 150 }}
          />
          <Select
            aria-label={intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.coverageAria',
              defaultMessage: '覆盖状态',
            })}
            allowClear
            placeholder={intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.allCoverage',
              defaultMessage: '全部覆盖',
            })}
            value={filters.coverage_state}
            onChange={(value) => updateFilter('coverage_state', value)}
            options={metadata?.coverage_states}
            style={{ width: 140 }}
          />
          {activeFilters > 0 ? (
            <Button onClick={resetFilters}>
              {intl.formatMessage({
                id: 'pages.runtime.alerts.findingsView.resetFilters',
                defaultMessage: '重置筛选',
              })}
            </Button>
          ) : null}
        </Space>

        {canRead ? (
          <DetectionFindings
            key={refreshKey}
            global
            bare
            canRead={canRead}
            canTriage={canTriage}
            filters={filters}
            page={page}
            pageSize={pageSize}
            onPageChange={handlePageChange}
            onLoaded={handleLoaded}
          />
        ) : (
          <Alert
            type="info"
            showIcon
            title={intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.noReadPermission',
              defaultMessage: '暂无权限读取检测结论',
            })}
            description={intl.formatMessage({
              id: 'pages.runtime.alerts.findingsView.noReadPermissionNote',
              defaultMessage:
                '如需查看，请联系管理员授予 runtime:judgment_read。',
            })}
          />
        )}
      </SectionCard>
    </>
  );
}
