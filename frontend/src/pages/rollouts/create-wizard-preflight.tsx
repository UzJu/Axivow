import { useIntl } from '@umijs/max';
import { Descriptions, Space, Table, Tag, Typography } from 'antd';
import {
  type RolloutPreflightResult,
  rolloutIssueLabel,
} from '@/services/axivow/rollouts';

function CountTags({
  title,
  data,
}: {
  title: string;
  data: Record<string, number>;
}) {
  const entries = Object.entries(data ?? {});
  if (entries.length === 0) return null;
  return (
    <Space size={4} wrap>
      <Typography.Text type="secondary">{title}</Typography.Text>
      {entries.map(([key, count]) => (
        <Tag key={key}>
          {key} × {count}
        </Tag>
      ))}
    </Space>
  );
}

/** 预检排除的端点 ID 并集；用于计算可升级台数，避免重复计数。 */
function excludedEndpointIds(result: RolloutPreflightResult): Set<string> {
  const excluded = new Set<string>();
  for (const issue of result.issues) {
    for (const id of issue.endpoint_ids ?? []) excluded.add(id);
  }
  return excluded;
}

/**
 * 预检摘要的统一计数口径：后端 preview.total 与 by_os/by_arch/by_version 都是
 * 版本排除后（percent 还经稳定哈希抽样后）的剩余候选端点；排除终端包含因版本
 * 已达标被自动跳过的 excluded_already_on_version 与仍报问题的端点。
 */
export function preflightEndpointCounts(result: RolloutPreflightResult) {
  const preview = result.preview;
  if (!preview) return null;
  const issueExcluded = excludedEndpointIds(result).size;
  const versionExcluded = preview.excluded_already_on_version ?? 0;
  return {
    candidateTotal: preview.total,
    upgradable: Math.max(preview.total - issueExcluded, 0),
    excludedCount: versionExcluded + issueExcluded,
    versionExcluded,
  };
}

/**
 * 版本与范围步骤里的预检摘要。只在预检已有结果时展示；
 * 任何字段变化都会清空预检，因此这里的数据始终对应当前表单。
 */
export function PreflightScopeSummary({
  result,
}: {
  result: RolloutPreflightResult;
}) {
  const intl = useIntl();
  const preview = result.preview;
  const counts = preflightEndpointCounts(result);
  if (!preview || !counts) return null;
  const { candidateTotal, upgradable, excludedCount, versionExcluded } = counts;
  const artifactIssue = result.issues.find(
    (issue) =>
      issue.code === 'artifact_missing' ||
      issue.code === 'release_index_invalid',
  );
  const reasonIssues = result.issues.filter(
    (issue) => (issue.endpoint_ids?.length ?? 0) > 0,
  );
  return (
    <Space orientation="vertical" size="small" style={{ width: '100%' }}>
      <Descriptions
        size="small"
        bordered
        column={{ xs: 1, sm: 2, lg: 3 }}
        items={[
          {
            key: 'total',
            label: intl.formatMessage({
              id: 'pages.rollouts.wizard.candidateEndpoints',
              defaultMessage: '候选终端',
            }),
            children: intl.formatMessage(
              {
                id: 'pages.rollouts.count.endpoints',
                defaultMessage: '{count} 台',
              },
              { count: candidateTotal },
            ),
          },
          {
            key: 'upgradable',
            label: intl.formatMessage({
              id: 'pages.rollouts.wizard.upgradableEndpoints',
              defaultMessage: '可升级终端',
            }),
            children: intl.formatMessage(
              {
                id: 'pages.rollouts.count.endpoints',
                defaultMessage: '{count} 台',
              },
              { count: upgradable },
            ),
          },
          {
            key: 'excluded',
            label: intl.formatMessage({
              id: 'pages.rollouts.wizard.excludedEndpoints',
              defaultMessage: '排除终端',
            }),
            children: intl.formatMessage(
              {
                id: 'pages.rollouts.count.endpoints',
                defaultMessage: '{count} 台',
              },
              { count: excludedCount },
            ),
          },
        ]}
      />
      <CountTags
        title={intl.formatMessage({
          id: 'pages.rollouts.wizard.byOs',
          defaultMessage: '系统',
        })}
        data={preview.by_os}
      />
      <CountTags
        title={intl.formatMessage({
          id: 'pages.rollouts.wizard.byArch',
          defaultMessage: '架构',
        })}
        data={preview.by_arch}
      />
      <CountTags
        title={intl.formatMessage({
          id: 'pages.rollouts.wizard.byVersion',
          defaultMessage: '来源版本',
        })}
        data={preview.by_version}
      />
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'pages.rollouts.wizard.artifactAvailability',
          defaultMessage: '目标包可用性：',
        })}
        {artifactIssue
          ? artifactIssue.message
          : intl.formatMessage({
              id: 'pages.rollouts.wizard.artifactCovered',
              defaultMessage: '发布索引中的目标版本制品已覆盖范围内全部平台。',
            })}
      </Typography.Text>
      {reasonIssues.length > 0 || versionExcluded > 0 ? (
        <Space orientation="vertical" size={2}>
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.rollouts.wizard.exclusionReasons',
              defaultMessage: '排除原因',
            })}
          </Typography.Text>
          {versionExcluded > 0 ? (
            <span>
              {rolloutIssueLabel('already_on_version')} ·{' '}
              {intl.formatMessage(
                {
                  id: 'pages.rollouts.count.endpoints',
                  defaultMessage: '{count} 台',
                },
                { count: versionExcluded },
              )}
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.rollouts.wizard.excludedAlreadyOnVersionReason',
                  defaultMessage: '（当前版本已不低于目标版本，自动跳过）',
                })}
              </Typography.Text>
            </span>
          ) : null}
          {reasonIssues.map((issue) => (
            <span key={`${issue.code}:${issue.message}`}>
              {rolloutIssueLabel(issue.code)} ·{' '}
              {intl.formatMessage(
                {
                  id: 'pages.rollouts.count.endpoints',
                  defaultMessage: '{count} 台',
                },
                { count: issue.endpoint_ids?.length },
              )}
              <Typography.Text type="secondary">
                （{issue.message}）
              </Typography.Text>
            </span>
          ))}
        </Space>
      ) : null}
      {result.issues.length > 0 ? (
        <Typography.Text type="danger">
          {intl.formatMessage({
            id: 'pages.rollouts.wizard.preflightBlocked',
            defaultMessage:
              '预检未通过：按当前范围创建会被后端拒绝，请先处理上述排除项。',
          })}
        </Typography.Text>
      ) : null}
    </Space>
  );
}

/** 预检问题列表；预检失败时 preview 为空，不能展示伪造的数量。 */
export function PreflightIssueList({
  result,
}: {
  result: RolloutPreflightResult;
}) {
  const intl = useIntl();
  if (result.issues.length === 0) return null;
  return (
    <Space orientation="vertical" size={4} style={{ width: '100%' }}>
      {result.issues.map((issue) => (
        <div key={`${issue.code}:${issue.message}`}>
          <Typography.Text strong>
            {rolloutIssueLabel(issue.code)}
          </Typography.Text>
          <Typography.Text code style={{ marginInlineStart: 8 }}>
            {issue.code}
          </Typography.Text>
          <div>
            {issue.message}
            {issue.endpoint_ids?.length
              ? intl.formatMessage(
                  {
                    id: 'pages.rollouts.wizard.affectedEndpoints',
                    defaultMessage: '（影响 {count} 台端点）',
                  },
                  { count: issue.endpoint_ids.length },
                )
              : ''}
          </div>
        </div>
      ))}
    </Space>
  );
}

export type PreviewWaveRow = {
  seq: number;
  percent?: number;
  endpoints?: number;
};

/** 批次预览：0 台批次就地标明「无目标终端」，不隐藏后端状态。 */
export function PreflightWaveTable({ waves }: { waves: PreviewWaveRow[] }) {
  const intl = useIntl();
  return (
    <Table<PreviewWaveRow>
      size="small"
      rowKey="seq"
      pagination={false}
      dataSource={waves}
      columns={[
        {
          title: intl.formatMessage({
            id: 'pages.rollouts.wizard.waveColumn',
            defaultMessage: '批次',
          }),
          dataIndex: 'seq',
          width: 110,
          render: (value: number) =>
            intl.formatMessage(
              {
                id: 'pages.rollouts.wave.waveNumber',
                defaultMessage: '第 {seq} 批',
              },
              { seq: value },
            ),
        },
        {
          title: intl.formatMessage({
            id: 'pages.rollouts.wizard.wavePercent',
            defaultMessage: '本批比例',
          }),
          dataIndex: 'percent',
          width: 110,
          render: (value?: number) => (value === undefined ? '—' : `${value}%`),
        },
        {
          title: intl.formatMessage({
            id: 'pages.rollouts.wizard.waveActual',
            defaultMessage: '实际台数',
          }),
          dataIndex: 'endpoints',
          render: (value?: number) =>
            value === undefined ? (
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.rollouts.wizard.determinedAfterPreflight',
                  defaultMessage: '预检后确定',
                })}
              </Typography.Text>
            ) : value === 0 ? (
              <Space size={4}>
                <span>
                  {intl.formatMessage(
                    {
                      id: 'pages.rollouts.count.endpoints',
                      defaultMessage: '{count} 台',
                    },
                    { count: value },
                  )}
                </span>
                <Tag>
                  {intl.formatMessage({
                    id: 'pages.rollouts.wave.noTargets',
                    defaultMessage: '无目标终端',
                  })}
                </Tag>
              </Space>
            ) : (
              intl.formatMessage(
                {
                  id: 'pages.rollouts.count.endpoints',
                  defaultMessage: '{count} 台',
                },
                { count: value },
              )
            ),
        },
      ]}
    />
  );
}
