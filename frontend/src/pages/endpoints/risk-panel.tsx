import { getIntl, Link, useAccess, useIntl } from '@umijs/max';
import { Alert, Button, Space, Table, Tag, Typography } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { PagedFooter } from '@/components/PagedFooter';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import {
  formatAlertTime,
  resultMeta,
  severityMeta,
  statusMeta,
} from '@/pages/runtime/alerts/model';
import {
  categoryName,
  findingStateLabels,
} from '@/pages/skills/detail/presentation';
import type { Finding } from '@/services/ant-design-pro/api';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import { listRuntimeAlerts } from '@/services/axivow/alerts';
import type { EndpointAsset } from './service';
import { listEndpointFindings } from './service';

const FINDINGS_PAGE_SIZE = 8;
const ALERTS_PAGE_SIZE = 20;

const assetTypeLabels: Record<string, { id: string; defaultMessage: string }> =
  {
    skill: {
      id: 'pages.endpoints.risk.assetType.skill',
      defaultMessage: 'Skill',
    },
    agent: {
      id: 'pages.endpoints.risk.assetType.agent',
      defaultMessage: 'AI Agent',
    },
    mcp_server: {
      id: 'pages.endpoints.risk.assetType.mcpServer',
      defaultMessage: 'MCP Server',
    },
    model_endpoint: {
      id: 'pages.endpoints.risk.assetType.modelEndpoint',
      defaultMessage: '模型端点',
    },
  };

function findingLocation(finding: Finding) {
  if (!finding.file)
    return getIntl().formatMessage({
      id: 'pages.endpoints.risk.locationMissing',
      defaultMessage: '未提供位置',
    });
  return finding.line ? `${finding.file}:${finding.line}` : finding.file;
}

/**
 * 终端维度的安全风险视图：只展示与该终端已观测资产关联的检测发现和
 * 端点作用域内的运行时告警。两条链路分别受 findings:read / runtime:read 约束。
 */
export default function EndpointRiskPanel({
  endpointId,
  assets,
}: {
  endpointId: string;
  assets: EndpointAsset[];
}) {
  const intl = useIntl();
  const access = useAccess();
  const canFindings = Boolean(access.canFindings);
  const canRuntime = Boolean(access.canRuntime);
  // Findings only expose a forward cursor (no total); the footer drives paging
  // and the summary tag reports the loaded count instead of a precise total.
  const findings = usePagedList<Finding>({
    key: endpointId,
    enabled: canFindings,
    fetcher: (cursor) =>
      listEndpointFindings(endpointId, { cursor, limit: FINDINGS_PAGE_SIZE }),
  });
  const [alerts, setAlerts] = useState<RuntimeAlert[]>([]);
  const [alertTotal, setAlertTotal] = useState(0);
  const [alertPage, setAlertPage] = useState(1);
  const [alertsLoading, setAlertsLoading] = useState(false);
  const [alertsError, setAlertsError] = useState('');
  const [alertRetry, setAlertRetry] = useState(0);

  useEffect(() => {
    setAlertPage(1);
  }, [endpointId]);

  // Alerts are offset/limit paged with an exact server-side total, so the
  // table owns a controlled antd pagination instead of a silent limit.
  useEffect(() => {
    if (!canRuntime) return;
    let cancelled = false;
    setAlertsLoading(true);
    setAlertsError('');
    listRuntimeAlerts({
      endpoint_id: endpointId,
      limit: ALERTS_PAGE_SIZE,
      offset: (alertPage - 1) * ALERTS_PAGE_SIZE,
    })
      .then((page) => {
        if (cancelled) return;
        setAlerts(page.items ?? []);
        setAlertTotal(page.total ?? 0);
      })
      .catch(() => {
        if (cancelled) return;
        setAlertsError(
          getIntl().formatMessage({
            id: 'pages.endpoints.risk.alertsLoadFailed',
            defaultMessage: '运行时告警加载失败',
          }),
        );
      })
      .finally(() => {
        if (!cancelled) setAlertsLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [endpointId, canRuntime, alertPage, alertRetry]);

  const assetMap = new Map(
    assets.map((asset) => [
      asset.asset_id,
      { name: asset.name, type: asset.asset_type },
    ]),
  );
  // 同一资产版本可能被多次检测；端点视图按规则+位置合并重复发现，避免把
  // 历史任务的同一风险重复计数。完整历史仍在检测任务详情中可见。
  // 服务端按 id 游标分页，合并只作用于当前页已加载的发现。
  const uniqueFindings = useMemo(() => {
    const seen = new Set<string>();
    return [...findings.items]
      .sort((left, right) => right.created_at.localeCompare(left.created_at))
      .filter((finding) => {
        const key = [
          finding.asset_id,
          finding.rule_id,
          finding.file,
          finding.line ?? '',
          finding.column_start ?? '',
        ].join('|');
        if (seen.has(key)) return false;
        seen.add(key);
        return true;
      });
  }, [findings.items]);

  if (!canFindings && !canRuntime) return null;

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <div className="endpoint-risk-summary">
        {canFindings ? (
          <Tag color={uniqueFindings.length ? 'volcano' : 'default'}>
            {intl.formatMessage({
              id: 'pages.endpoints.risk.findingsTitle',
              defaultMessage: '资产风险发现',
            })}{' '}
            {intl.formatMessage(
              {
                id: 'pages.skills.detail.loadedCount',
                defaultMessage: '已加载 {count}',
              },
              { count: uniqueFindings.length },
            )}
            {findings.hasNext ? '+' : ''}
          </Tag>
        ) : null}
        {canRuntime ? (
          <Tag color={alertTotal ? 'red' : 'default'}>
            {intl.formatMessage(
              {
                id: 'pages.endpoints.risk.alertsTag',
                defaultMessage: '端点运行时告警 {count}',
              },
              { count: alertTotal },
            )}
          </Tag>
        ) : null}
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.endpoints.risk.summaryNote',
            defaultMessage:
              '风险发现按该终端已观测资产关联；告警按端点作用域关联，二者都不代表同一 Skill 或同一操作。',
          })}
        </Typography.Text>
      </div>
      {canFindings ? (
        <section className="endpoint-risk-section">
          <div className="endpoint-risk-head">
            <Typography.Title level={5}>
              {intl.formatMessage({
                id: 'pages.endpoints.risk.findingsTitle',
                defaultMessage: '资产风险发现',
              })}
            </Typography.Title>
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.endpoints.risk.findingsDesc',
                defaultMessage:
                  '来自 Skill 静态/沙箱检测；当前页内同一资产版本的重复检测结果已按规则与位置合并。',
              })}
            </Typography.Text>
          </div>
          {findings.error ? (
            <Alert
              type="warning"
              showIcon
              title={intl.formatMessage({
                id: 'pages.endpoints.risk.findingsLoadFailed',
                defaultMessage: '风险发现加载失败',
              })}
              description={pagedFailureNote(
                findings.error,
                findings.lastSuccessAt,
              )}
              action={
                <Button size="small" onClick={findings.reload}>
                  {intl.formatMessage({
                    id: 'common.action.retry',
                    defaultMessage: '重试',
                  })}
                </Button>
              }
              style={{ marginBottom: 12 }}
            />
          ) : null}
          <Table<Finding>
            rowKey="id"
            size="small"
            loading={findings.loading}
            dataSource={uniqueFindings}
            pagination={false}
            scroll={{ x: 760 }}
            locale={{
              emptyText: intl.formatMessage({
                id: 'pages.endpoints.risk.findingsEmpty',
                defaultMessage:
                  '该终端已观测资产暂无风险发现，不能据此判定资产安全。',
              }),
            }}
            columns={[
              {
                title: intl.formatMessage({
                  id: 'pages.endpoints.risk.column.severity',
                  defaultMessage: '严重度',
                }),
                dataIndex: 'severity',
                width: 90,
                render: (value: string) => {
                  const meta = severityMeta(value);
                  return <Tag color={meta.color}>{meta.label}</Tag>;
                },
              },
              {
                title: intl.formatMessage({
                  id: 'pages.endpoints.risk.column.asset',
                  defaultMessage: '资产',
                }),
                key: 'asset',
                render: (_, finding) => {
                  const asset = assetMap.get(finding.asset_id);
                  return asset ? (
                    <span>
                      {asset.name}
                      <Tag>
                        {assetTypeLabels[asset.type]
                          ? intl.formatMessage(assetTypeLabels[asset.type])
                          : asset.type}
                      </Tag>
                    </span>
                  ) : (
                    <Typography.Text type="secondary">
                      {finding.asset_id}
                    </Typography.Text>
                  );
                },
              },
              {
                title: intl.formatMessage({
                  id: 'pages.endpoints.risk.column.risk',
                  defaultMessage: '风险',
                }),
                dataIndex: 'category',
                render: (value: string, finding) => (
                  <span
                    title={intl.formatMessage(
                      {
                        id: 'pages.endpoints.risk.ruleIdTooltip',
                        defaultMessage: '规则 ID：{ruleId}',
                      },
                      { ruleId: finding.rule_id },
                    )}
                  >
                    {categoryName(value) || finding.rule_id}
                  </span>
                ),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.endpoints.risk.column.location',
                  defaultMessage: '位置',
                }),
                key: 'location',
                render: (_, finding) => (
                  <Typography.Text
                    code
                    ellipsis={{ tooltip: findingLocation(finding) }}
                  >
                    {findingLocation(finding)}
                  </Typography.Text>
                ),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.endpoints.risk.column.status',
                  defaultMessage: '状态',
                }),
                dataIndex: 'state',
                width: 90,
                render: (value: string) => (
                  <span title={value}>
                    {findingStateLabels[value] || value}
                  </span>
                ),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.endpoints.risk.column.actions',
                  defaultMessage: '操作',
                }),
                key: 'action',
                width: 100,
                render: (_, finding) => {
                  const asset = assetMap.get(finding.asset_id);
                  return asset?.type === 'skill' &&
                    finding.assessment_run_id ? (
                    <Link
                      to={`/detection/skills/tasks/${encodeURIComponent(
                        finding.assessment_run_id,
                      )}`}
                    >
                      {intl.formatMessage({
                        id: 'pages.endpoints.risk.action.viewFinding',
                        defaultMessage: '查看检测',
                      })}
                    </Link>
                  ) : (
                    <Typography.Text type="secondary">—</Typography.Text>
                  );
                },
              },
            ]}
          />
          {findings.items.length > 0 ? (
            <PagedFooter
              list={findings}
              pageSize={FINDINGS_PAGE_SIZE}
              style={{ marginTop: 12, textAlign: 'right' }}
            />
          ) : null}
        </section>
      ) : null}
      {canRuntime ? (
        <section className="endpoint-risk-section">
          <div className="endpoint-risk-head">
            <Typography.Title level={5}>
              {intl.formatMessage({
                id: 'pages.endpoints.risk.alertsTitle',
                defaultMessage: '运行时告警',
              })}
            </Typography.Title>
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.endpoints.risk.alertsDesc',
                defaultMessage:
                  '这些告警发生在该终端，关联的是 Agent 会话与 Hook 事件，不自动等同于 某个已安装组件。',
              })}
            </Typography.Text>
          </div>
          {alertsError ? (
            <Alert
              type="warning"
              showIcon
              title={alertsError}
              action={
                <Button
                  size="small"
                  onClick={() => setAlertRetry((value) => value + 1)}
                >
                  {intl.formatMessage({
                    id: 'common.action.retry',
                    defaultMessage: '重试',
                  })}
                </Button>
              }
              style={{ marginBottom: 12 }}
            />
          ) : null}
          <Table<RuntimeAlert>
            rowKey="alert_id"
            size="small"
            loading={alertsLoading}
            dataSource={alerts}
            pagination={{
              current: alertPage,
              pageSize: ALERTS_PAGE_SIZE,
              total: alertTotal,
              showSizeChanger: false,
              hideOnSinglePage: true,
              onChange: setAlertPage,
            }}
            scroll={{ x: 760 }}
            locale={{
              emptyText: intl.formatMessage({
                id: 'pages.endpoints.risk.alertsEmpty',
                defaultMessage: '该终端暂无运行时告警。',
              }),
            }}
            columns={[
              {
                title: intl.formatMessage({
                  id: 'pages.endpoints.risk.column.severity',
                  defaultMessage: '严重度',
                }),
                dataIndex: 'severity',
                width: 90,
                render: (value: string) => {
                  const meta = severityMeta(value);
                  return <Tag color={meta.color}>{meta.label}</Tag>;
                },
              },
              {
                title: intl.formatMessage({
                  id: 'pages.endpoints.risk.column.basis',
                  defaultMessage: '检测依据',
                }),
                key: 'basis',
                render: (_, alert) => alert.detection?.basis_title || '—',
              },
              {
                title: intl.formatMessage({
                  id: 'pages.endpoints.risk.column.result',
                  defaultMessage: '结论',
                }),
                key: 'result',
                render: (_, alert) => {
                  const meta = resultMeta(alert);
                  return <Tag color={meta.color}>{meta.label}</Tag>;
                },
              },
              {
                title: intl.formatMessage({
                  id: 'pages.endpoints.risk.column.status',
                  defaultMessage: '状态',
                }),
                dataIndex: 'status',
                width: 90,
                render: (value: string) => {
                  const meta = statusMeta(value);
                  return <Tag color={meta.color}>{meta.label}</Tag>;
                },
              },
              {
                title: intl.formatMessage({
                  id: 'pages.endpoints.risk.column.lastSeen',
                  defaultMessage: '最近出现',
                }),
                dataIndex: 'last_seen',
                width: 180,
                render: (value: string) => formatAlertTime(value),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.endpoints.risk.column.actions',
                  defaultMessage: '操作',
                }),
                key: 'action',
                width: 110,
                render: () => (
                  <Link
                    to={`/runtime/alerts?endpoint_id=${encodeURIComponent(endpointId)}`}
                  >
                    {intl.formatMessage({
                      id: 'pages.endpoints.risk.action.viewAlerts',
                      defaultMessage: '查看告警',
                    })}
                  </Link>
                ),
              },
            ]}
          />
        </section>
      ) : null}
    </Space>
  );
}
