import {
  ExperimentOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import { useModel, useSearchParams } from '@umijs/max';
import { Alert, Button, Input, Select, Space } from 'antd';
import { useCallback, useState } from 'react';
import {
  SectionCard,
  SecurityPage,
  StatStrip,
} from '@/components/SecurityPage';
import DetectionFindings, {
  type DetectionFindingsFilters,
  type DetectionFindingsSummary,
} from '../detection-findings';

const PAGE_SIZE = 20;

const familyOptions = [
  { value: 'prompt_injection', label: '提示词注入' },
  { value: 'tool_abuse', label: '工具滥用' },
  { value: 'data_exfiltration', label: '数据外泄' },
  { value: 'credential_access', label: '凭据访问' },
  { value: 'memory_poisoning', label: '记忆投毒' },
  { value: 'delegation_abuse', label: '委派滥用' },
  { value: 'policy_evasion', label: '策略规避' },
];

const verdictOptions = [
  { value: 'malicious', label: '恶意' },
  { value: 'suspicious', label: '可疑' },
  { value: 'benign', label: '未见风险' },
  { value: 'undetermined', label: '无法确定' },
];

const statusOptions = [
  { value: 'open', label: '待复核' },
  { value: 'needs_review', label: '需人工复核' },
  { value: 'confirmed', label: '已确认' },
  { value: 'false_positive', label: '误报' },
  { value: 'insufficient_context', label: '覆盖不足' },
  { value: 'conflict', label: '结论冲突' },
];

const coverageOptions = [
  { value: 'complete', label: '完整' },
  { value: 'partial', label: '部分缺失' },
  { value: 'not_collected', label: '未采集' },
  { value: 'not_supported', label: '产品不支持' },
];

const emptySummary: DetectionFindingsSummary = {
  findings: [],
  hasMore: false,
};

function positiveNumber(value: string | null, fallback: number) {
  const parsed = Number(value);
  return Number.isInteger(parsed) && parsed > 0 ? parsed : fallback;
}

/**
 * 检测结论全局入口：跨会话查看家族级 AI findings，按家族、结论、状态、
 * 覆盖与关键词筛选，并支持确认/误报。筛选与分页写入 URL，刷新或分享可还原。
 * 后端权限仍要求 runtime:judgment_read；本页只负责给出清晰的无权限提示。
 */
export default function DetectionFindingsPage() {
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canRead = permissions.includes('runtime:judgment_read');
  const canTriage = permissions.includes('runtime:triage');
  const [searchParams, setSearchParams] = useSearchParams();

  const [filters, setFilters] = useState<DetectionFindingsFilters>(() => ({
    family: searchParams.get('family') ?? undefined,
    verdict: searchParams.get('verdict') ?? undefined,
    status: searchParams.get('status') ?? undefined,
    coverage_state: searchParams.get('coverage_state') ?? undefined,
    q: searchParams.get('q') ?? undefined,
  }));
  const [qDraft, setQDraft] = useState(() => searchParams.get('q') ?? '');
  const [page, setPage] = useState(() =>
    positiveNumber(searchParams.get('page'), 1),
  );
  const [pageSize, setPageSize] = useState(() =>
    positiveNumber(searchParams.get('page_size'), PAGE_SIZE),
  );
  const [summary, setSummary] =
    useState<DetectionFindingsSummary>(emptySummary);
  const [refreshKey, setRefreshKey] = useState(0);

  const syncQuery = useCallback(
    (patch: Record<string, string | number | undefined>) => {
      const next = new URLSearchParams(searchParams);
      for (const [key, value] of Object.entries(patch)) {
        if (value === undefined || value === '') next.delete(key);
        else next.set(key, String(value));
      }
      setSearchParams(next, { replace: true });
    },
    [searchParams, setSearchParams],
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
    <SecurityPage
      icon={<ExperimentOutlined />}
      title="检测结论"
      subtitle="跨会话审查家族级 AI 检测结论、覆盖范围与原始证据。空结果不代表安全。"
      actions={
        <Button
          icon={<ReloadOutlined />}
          onClick={() => setRefreshKey((value) => value + 1)}
        >
          刷新
        </Button>
      }
    >
      <StatStrip
        items={[
          {
            key: 'total',
            label: '筛选结果 · 结论总数',
            value: canRead ? (summary.total ?? findings.length) : '—',
            note:
              summary.total === undefined && canRead
                ? '后端未返回总数'
                : undefined,
          },
          {
            key: 'malicious',
            label: '已加载 · 恶意',
            value: canRead ? malicious : '—',
          },
          {
            key: 'review',
            label: '已加载 · 待复核',
            value: canRead ? needsReview : '—',
          },
          {
            key: 'coverage',
            label: '已加载 · 覆盖不足',
            value: canRead ? incompleteCoverage : '—',
            note: '覆盖不足时结论不能当作安全通过',
          },
        ]}
      />

      {!canRead ? (
        <Alert
          type="warning"
          showIcon
          icon={<SafetyCertificateOutlined />}
          title="缺少 runtime:judgment_read 权限"
          description="检测结论接口需要 runtime:judgment_read。当前账号可查看运行时基础数据，但不能查看 AI 检测结论。"
        />
      ) : null}

      <SectionCard
        title="检测结论列表"
        subtitle={`筛选结果按家族、结论、状态与覆盖展示${activeFilters > 0 ? ` · ${activeFilters} 个筛选条件` : ''}`}
        extra={
          <Button
            size="small"
            icon={<ReloadOutlined />}
            onClick={() => setRefreshKey((value) => value + 1)}
          >
            刷新
          </Button>
        }
      >
        <Space wrap size={[8, 8]}>
          <Input.Search
            aria-label="搜索检测结论"
            allowClear
            placeholder="搜索检测名称、摘要或理由"
            enterButton="搜索"
            value={qDraft}
            onChange={(event) => setQDraft(event.target.value)}
            onSearch={applySearch}
            style={{ width: 260 }}
          />
          <Select
            aria-label="检测家族"
            allowClear
            placeholder="全部家族"
            value={filters.family}
            onChange={(value) => updateFilter('family', value)}
            options={familyOptions}
            style={{ width: 150 }}
          />
          <Select
            aria-label="检测结论"
            allowClear
            placeholder="全部结论"
            value={filters.verdict}
            onChange={(value) => updateFilter('verdict', value)}
            options={verdictOptions}
            style={{ width: 140 }}
          />
          <Select
            aria-label="结论状态"
            allowClear
            placeholder="全部状态"
            value={filters.status}
            onChange={(value) => updateFilter('status', value)}
            options={statusOptions}
            style={{ width: 150 }}
          />
          <Select
            aria-label="覆盖状态"
            allowClear
            placeholder="全部覆盖"
            value={filters.coverage_state}
            onChange={(value) => updateFilter('coverage_state', value)}
            options={coverageOptions}
            style={{ width: 140 }}
          />
          {activeFilters > 0 ? (
            <Button onClick={resetFilters}>重置筛选</Button>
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
            title="暂无权限读取检测结论"
            description="如需查看，请联系管理员授予 runtime:judgment_read。"
          />
        )}
      </SectionCard>
    </SecurityPage>
  );
}
