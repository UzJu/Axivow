import type { ProColumns } from '@ant-design/pro-components';
import type { useIntl } from '@umijs/max';
import { Button, Space, Tag, Tooltip, Typography } from 'antd';
import { AssetCounts, ProductTag } from '@/components/AIInventory';
import {
  addressClassTone,
  modelAddressClassRows,
  modelAddressStatus,
} from '@/components/AIInventory/address-class';
import {
  endpointCoverageLimitations,
  endpointCoverageOverview,
  endpointCoverageState,
  groupInstallState,
  productGroups,
} from '@/components/AIInventory/model';
import { AssetRiskBadge } from '@/components/AssetRisk/AssetRiskBadge';
import {
  aggregateAssetRisks,
  assetHasRiskSource,
} from '@/components/AssetRisk/model';
import type {
  EndpointRow,
  EndpointRowInventory,
} from '@/services/axivow/inventory';
import {
  type EndpointActionContext,
  endpointActionsColumn,
} from './action-column';
import { OSBadge, StatusBadge } from './cells';
import { groupsForSummary } from './model';
import { EndpointDepartmentCell, EndpointOwnerCell } from './ownership-card';
import { AgentVersion, TargetVersion } from './version-cell';

type Intl = ReturnType<typeof useIntl>;

export type EndpointColumnsContext = {
  /** 当前页每行的清单投影，由列表响应内嵌。 */
  summaries: Map<string, EndpointRowInventory>;
  inventoryLoading: boolean;
  riskLoading: boolean;
  riskError: string;
  riskDenied: boolean;
  canUpdate: boolean;
  onOpenInventory: (id: string) => void;
  onEditOwner: (endpoint: EndpointRow) => void;
  onAssignDepartment: (endpoint: EndpointRow) => void;
  actions: EndpointActionContext;
};

function loadingCell(intl: Intl) {
  return (
    <Typography.Text type="secondary">
      {intl.formatMessage({
        id: 'common.status.loading',
        defaultMessage: '加载中',
      })}
    </Typography.Text>
  );
}

export function buildEndpointColumns(
  intl: Intl,
  ctx: EndpointColumnsContext,
): ProColumns<EndpointRow>[] {
  return [
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.hostname',
        defaultMessage: '终端电脑',
      }),
      dataIndex: 'hostname',
      width: 160,
      ellipsis: true,
      render: (_, r) => (
        <Tooltip title={r.hostname}>
          <Button
            type="link"
            style={{
              maxWidth: '100%',
              overflow: 'hidden',
              textOverflow: 'ellipsis',
              whiteSpace: 'nowrap',
              display: 'inline-block',
              verticalAlign: 'bottom',
            }}
            onClick={(e) => {
              e.stopPropagation();
              ctx.onOpenInventory(r.id);
            }}
          >
            {r.hostname}
          </Button>
        </Tooltip>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.owner',
        defaultMessage: '用户名',
      }),
      width: 120,
      search: false,
      render: (_, r) => (
        <EndpointOwnerCell
          endpoint={r}
          canUpdate={ctx.canUpdate}
          onEdit={() => ctx.onEditOwner(r)}
        />
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.department',
        defaultMessage: '部门',
      }),
      width: 180,
      search: false,
      render: (_, r) => (
        <EndpointDepartmentCell
          endpoint={r}
          canUpdate={ctx.canUpdate}
          onAssign={() => ctx.onAssignDepartment(r)}
        />
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.coverage',
        defaultMessage: '采集覆盖',
      }),
      width: 110,
      render: (_, r) => {
        const host = ctx.summaries.get(r.id);
        if (!host && ctx.inventoryLoading) {
          return loadingCell(intl);
        }
        const state = endpointCoverageState(host?.scopes);
        if (state === 'unknown')
          return (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.endpoints.coverage.unknown',
                defaultMessage: '未上报',
              })}
            </Typography.Text>
          );
        if (state === 'limited') {
          const limits = endpointCoverageLimitations(host?.scopes);
          return (
            <Tooltip
              title={intl.formatMessage(
                {
                  id: 'pages.endpoints.coverage.limitedTooltip',
                  defaultMessage: '{count} 项平台限制，不是漏扫：{reason}',
                },
                { count: limits.count, reason: limits.firstReason },
              )}
            >
              <Typography.Text type="success">
                {intl.formatMessage({
                  id: 'pages.endpoints.coverage.limited',
                  defaultMessage: '覆盖完成',
                })}
              </Typography.Text>
            </Tooltip>
          );
        }
        if (state === 'partial') {
          const overview = endpointCoverageOverview(host?.scopes);
          return (
            <Tooltip
              title={intl.formatMessage(
                {
                  id: 'pages.endpoints.coverage.partialTooltip',
                  defaultMessage: '{incomplete} 个范围未完成：{reason}',
                },
                {
                  incomplete: overview.incomplete,
                  reason: overview.firstReason,
                },
              )}
            >
              <Typography.Text type="warning">
                {intl.formatMessage({
                  id: 'pages.endpoints.coverage.partial',
                  defaultMessage: '部分',
                })}
              </Typography.Text>
            </Tooltip>
          );
        }
        return (
          <Typography.Text type="success">
            {intl.formatMessage({
              id: 'pages.endpoints.coverage.complete',
              defaultMessage: '完整',
            })}
          </Typography.Text>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.agent',
        defaultMessage: 'AI Agent',
      }),
      width: 250,
      render: (_, r) => {
        const host = ctx.summaries.get(r.id);
        if (!host && ctx.inventoryLoading) {
          return loadingCell(intl);
        }
        const products = productGroups(groupsForSummary(host));
        if (!products.length) {
          return <Typography.Text type="secondary">—</Typography.Text>;
        }
        const visible = products.slice(0, 2);
        const hidden = products.slice(2);
        return (
          <Space size={[4, 4]} wrap>
            {visible.map((group) => (
              <ProductTag
                key={group.id}
                product={group.id}
                installState={groupInstallState(group)}
              />
            ))}
            {hidden.length > 0 && (
              <Tooltip
                title={
                  <Space size={[4, 4]} wrap>
                    {products.map((group) => (
                      <ProductTag
                        key={group.id}
                        product={group.id}
                        installState={groupInstallState(group)}
                      />
                    ))}
                  </Space>
                }
              >
                <Tag style={{ marginInlineEnd: 0, cursor: 'default' }}>
                  +{hidden.length}
                </Tag>
              </Tooltip>
            )}
          </Space>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.assets',
        defaultMessage: '资产总览',
      }),
      width: 160,
      render: (_, r) => {
        const host = ctx.summaries.get(r.id);
        if (!host && ctx.inventoryLoading) {
          return loadingCell(intl);
        }
        return <AssetCounts assets={host?.assets ?? []} />;
      },
    },
    {
      title: (
        <Tooltip
          title={intl.formatMessage({
            id: 'pages.endpoints.column.riskTooltip',
            defaultMessage:
              '汇总该终端上已观测资产的风险证据，取最高等级并分来源计数；不代表终端本身被执行了检测。',
          })}
        >
          <span>
            {intl.formatMessage({
              id: 'pages.endpoints.column.risk',
              defaultMessage: '风险',
            })}
          </span>
        </Tooltip>
      ),
      width: 190,
      search: false,
      render: (_, r) => {
        const host = ctx.summaries.get(r.id);
        const applicable = Boolean(
          host?.assets.some((asset) => assetHasRiskSource(asset.asset_type)),
        );
        if (ctx.riskDenied) {
          return applicable ? (
            <Tag color="gold">
              {intl.formatMessage({
                id: 'component.assetRisk.state.notAuthorized',
                defaultMessage: '无权查看',
              })}
            </Tag>
          ) : (
            <span className="inventory-muted">—</span>
          );
        }
        return (
          <AssetRiskBadge
            aggregate={r.risk?.length ? aggregateAssetRisks(r.risk) : undefined}
            loading={ctx.riskLoading}
            error={ctx.riskError}
            applicable={applicable}
          />
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.model',
        defaultMessage: '模型端点',
      }),
      width: 180,
      search: false,
      render: (_, r) => {
        const modelStatus = modelAddressStatus(
          ctx.summaries.get(r.id)?.assets ?? [],
        );
        if (!modelStatus.total) {
          return <Typography.Text type="secondary">—</Typography.Text>;
        }
        return (
          <Space size={[4, 4]} wrap>
            <span className="endpoint-model-total">
              {intl.formatMessage(
                {
                  id: 'pages.endpoints.model.total',
                  defaultMessage: '{count} 个',
                },
                { count: modelStatus.total },
              )}
            </span>
            {modelAddressClassRows(modelStatus).map((row) => (
              <Tag
                key={row.class}
                color={addressClassTone({ address_class: row.class })}
                style={{ marginInlineEnd: 0 }}
              >
                {row.label} {row.count}
              </Tag>
            ))}
            {modelStatus.relay > 0 && (
              <span className="inventory-signal is-gap">
                <i />
                {intl.formatMessage({
                  id: 'pages.endpoints.model.attention',
                  defaultMessage: '需关注',
                })}
              </span>
            )}
          </Space>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.os',
        defaultMessage: '系统',
      }),
      dataIndex: 'os',
      width: 160,
      render: (_, r) => <OSBadge os={r.os} architecture={r.architecture} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.status',
        defaultMessage: '状态',
      }),
      dataIndex: 'status',
      // 「已注册·未上线」加上状态点约 111px，90px 会被裁成半截字。
      width: 150,
      ellipsis: true,
      render: (_, r) => <StatusBadge status={r.status} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.agentVersion',
        defaultMessage: 'Agent 版本',
      }),
      dataIndex: 'agent_version',
      width: 100,
      search: false,
      render: (_, r) => <AgentVersion version={r.agent_version} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.targetVersion',
        defaultMessage: '目标版本',
      }),
      dataIndex: 'target_agent_version',
      width: 150,
      search: false,
      render: (_, r) => (
        <TargetVersion
          actual={r.agent_version}
          target={r.target_agent_version}
          upgrade={r.upgrade}
        />
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.lastHeartbeat',
        defaultMessage: '最后心跳',
      }),
      dataIndex: 'last_heartbeat_at',
      valueType: 'dateTime',
      width: 150,
      search: false,
    },
    {
      title: (
        <Tooltip
          title={intl.formatMessage({
            id: 'pages.endpoints.column.spoolTooltip',
            defaultMessage:
              '端点本地尚未成功上报的事件队列长度；持续增长可能表示与 Backend 连接异常。',
          })}
        >
          <span>
            {intl.formatMessage({
              id: 'pages.endpoints.column.spool',
              defaultMessage: '待发送队列',
            })}
          </span>
        </Tooltip>
      ),
      dataIndex: 'spool_depth',
      width: 70,
      search: false,
    },
    endpointActionsColumn(intl, ctx.actions),
  ];
}
