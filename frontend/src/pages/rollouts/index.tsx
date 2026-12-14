import { PlusOutlined, RocketOutlined } from '@ant-design/icons';
import { useIntl, useModel, useNavigate } from '@umijs/max';
import {
  Alert,
  Button,
  Progress,
  Select,
  Space,
  Table,
  Tooltip,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';
import { PagedFooter } from '@/components/PagedFooter';
import { PageHeading } from '@/components/SecurityPage';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import { listAgentReleases } from '@/services/ant-design-pro/api';
import { type AgentRollout, listRollouts } from '@/services/axivow/rollouts';
import CreateWizard from './create-wizard';
import {
  formatProgressLine,
  progressPercent,
  ROLLOUT_STATUS_ORDER,
  rolloutStatusDetail,
  rolloutStatusLabel,
  uniqueVersions,
} from './model';
import { RolloutStatusTag } from './status';

const PAGE_SIZE = 10;

export default function RolloutsPage() {
  const intl = useIntl();
  const navigate = useNavigate();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  // 只控制按钮可见性；写操作授权由 Backend 重新校验。
  const canRead = permissions.includes('endpoints:read');
  const canUpdate = permissions.includes('endpoints:update');
  const [status, setStatus] = useState<string>();
  const [version, setVersion] = useState<string>();
  const [versions, setVersions] = useState<string[]>([]);
  const [wizardOpen, setWizardOpen] = useState(false);

  // 状态与目标版本都由服务端过滤，游标分页不会因前端筛选而断档。
  const paged = usePagedList<AgentRollout>({
    key: `${status ?? ''}|${version ?? ''}`,
    fetcher: (cursor) =>
      listRollouts({
        cursor,
        limit: PAGE_SIZE,
        status,
        target_version: version,
      }),
    enabled: canRead,
  });

  useEffect(() => {
    if (!canRead) return;
    let alive = true;
    void listAgentReleases()
      .then((result) => {
        if (alive) setVersions(uniqueVersions(result.items ?? []));
      })
      .catch(() => {
        if (alive) setVersions([]);
      });
    return () => {
      alive = false;
    };
  }, [canRead]);

  const renderGroups = (rollout: AgentRollout) => {
    const separator = intl.formatMessage({
      id: 'pages.rollouts.listSeparator',
      defaultMessage: '、',
    });
    const names = rollout.group_names ?? [];
    if (names.length > 0) return names.join(separator);
    const ids = rollout.scope?.group_ids ?? [];
    if (ids.length === 0) {
      return (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.rollouts.groups.scopeFallback',
            defaultMessage: '按端点范围',
          })}
        </Typography.Text>
      );
    }
    return ids.join(separator);
  };

  return (
    <>
      <PageHeading
        icon={<RocketOutlined />}
        title={intl.formatMessage({
          id: 'pages.rollouts.title',
          defaultMessage: '升级计划',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.rollouts.subtitle',
          defaultMessage:
            '按设备组分批灰度下发 Agent 新版本；默认创建即启动第 1 批并自动推进后续批次',
        })}
        actions={
          canUpdate ? (
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => setWizardOpen(true)}
            >
              {intl.formatMessage({
                id: 'pages.rollouts.action.create',
                defaultMessage: '创建升级计划',
              })}
            </Button>
          ) : undefined
        }
      />
      <Space wrap style={{ marginBottom: 12 }}>
        <Select
          aria-label={intl.formatMessage({
            id: 'pages.rollouts.filter.statusAria',
            defaultMessage: '计划状态',
          })}
          placeholder={intl.formatMessage({
            id: 'pages.rollouts.filter.statusPlaceholder',
            defaultMessage: '全部状态',
          })}
          allowClear
          value={status}
          onChange={setStatus}
          style={{ width: 160 }}
          options={ROLLOUT_STATUS_ORDER.map((value) => ({
            value,
            label: rolloutStatusLabel(value),
          }))}
        />
        <Select
          aria-label={intl.formatMessage({
            id: 'pages.rollouts.filter.versionAria',
            defaultMessage: '目标版本',
          })}
          placeholder={intl.formatMessage({
            id: 'pages.rollouts.filter.versionPlaceholder',
            defaultMessage: '全部目标版本',
          })}
          allowClear
          showSearch
          value={version}
          disabled={versions.length === 0}
          onChange={setVersion}
          style={{ width: 180 }}
          options={versions.map((value) => ({
            value,
            label: `v${value}`,
          }))}
        />
      </Space>
      {!canRead ? (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.rollouts.alert.noAccessTitle',
            defaultMessage: '无权访问',
          })}
          description={intl.formatMessage({
            id: 'pages.rollouts.alert.noAccessDesc',
            defaultMessage: '查看升级计划需要 endpoints:read 权限。',
          })}
        />
      ) : null}
      {paged.error ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.rollouts.alert.loadTitle',
            defaultMessage: '升级计划加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.rollouts.alert.loadDesc',
              defaultMessage: '{note}当前列表不完整，不代表没有更多计划。',
            },
            { note: pagedFailureNote(paged.error, paged.lastSuccessAt) },
          )}
          action={
            <Button size="small" onClick={paged.reload}>
              {intl.formatMessage({
                id: 'common.action.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      ) : null}
      <Table<AgentRollout>
        rowKey="id"
        loading={paged.loading}
        dataSource={paged.items}
        pagination={false}
        scroll={{ x: 1180 }}
        locale={{
          emptyText: !canRead
            ? intl.formatMessage({
                id: 'pages.rollouts.empty.noAccess',
                defaultMessage: '无权查看升级计划',
              })
            : paged.error
              ? intl.formatMessage({
                  id: 'pages.rollouts.empty.loadFailed',
                  defaultMessage: '加载失败，暂无数据',
                })
              : version
                ? intl.formatMessage({
                    id: 'pages.rollouts.empty.noVersionMatch',
                    defaultMessage: '没有匹配该目标版本的升级计划',
                  })
                : intl.formatMessage({
                    id: 'pages.rollouts.empty.none',
                    defaultMessage: '还没有升级计划',
                  }),
        }}
        columns={[
          {
            title: intl.formatMessage({
              id: 'pages.rollouts.column.targetVersion',
              defaultMessage: '目标版本',
            }),
            dataIndex: 'target_version',
            width: 110,
            render: (value: string) => `v${value}`,
          },
          {
            title: intl.formatMessage({
              id: 'pages.rollouts.column.groups',
              defaultMessage: '目标设备组 / 终端数',
            }),
            width: 240,
            render: (_, record) => {
              const counts = record.target_counts;
              const total = counts
                ? Object.values(counts).reduce(
                    (sum, count) => sum + (count ?? 0),
                    0,
                  )
                : undefined;
              const totalText =
                total === undefined
                  ? '—'
                  : intl.formatMessage(
                      {
                        id: 'pages.rollouts.count.endpoints',
                        defaultMessage: '{count} 台',
                      },
                      { count: total },
                    );
              return (
                <Space orientation="vertical" size={0}>
                  <span>{renderGroups(record)}</span>
                  <Typography.Text type="secondary">
                    {`${intl.formatMessage({
                      id: 'pages.rollouts.column.targetEndpointsLabel',
                      defaultMessage: '目标终端',
                    })} ${totalText}`}
                  </Typography.Text>
                </Space>
              );
            },
          },
          {
            title: intl.formatMessage({
              id: 'pages.rollouts.column.execStatus',
              defaultMessage: '执行状态',
            }),
            width: 220,
            render: (_, record) => {
              const hint = rolloutStatusDetail(
                record,
                record.waves,
                record.target_counts,
              );
              return (
                <Space orientation="vertical" size={0}>
                  <RolloutStatusTag status={record.status} />
                  {hint ? (
                    <Typography.Text type="secondary">{hint}</Typography.Text>
                  ) : null}
                </Space>
              );
            },
          },
          {
            title: intl.formatMessage({
              id: 'pages.rollouts.column.progress',
              defaultMessage: '验证进度',
            }),
            width: 230,
            render: (_, record) => {
              const counts = record.target_counts;
              if (!counts) {
                return (
                  <Tooltip
                    title={intl.formatMessage({
                      id: 'pages.rollouts.progress.noDataTooltip',
                      defaultMessage: '列表接口未返回进度数据',
                    })}
                  >
                    <Typography.Text type="secondary">—</Typography.Text>
                  </Tooltip>
                );
              }
              return (
                <Space
                  orientation="vertical"
                  size={0}
                  style={{ width: '100%' }}
                >
                  <Progress
                    percent={progressPercent(counts)}
                    size="small"
                    showInfo={false}
                  />
                  <Typography.Text type="secondary">
                    {formatProgressLine(counts)}
                  </Typography.Text>
                </Space>
              );
            },
          },
          {
            title: intl.formatMessage({
              id: 'pages.rollouts.column.createdAt',
              defaultMessage: '创建时间',
            }),
            dataIndex: 'created_at',
            width: 180,
            render: (value: string) => new Date(value).toLocaleString(),
          },
          {
            title: intl.formatMessage({
              id: 'pages.rollouts.column.actions',
              defaultMessage: '操作',
            }),
            width: 90,
            fixed: 'right',
            render: (_, record) => (
              <Button
                type="link"
                size="small"
                onClick={() => navigate(`/inventory/rollouts/${record.id}`)}
              >
                {intl.formatMessage({
                  id: 'common.action.view',
                  defaultMessage: '查看',
                })}
              </Button>
            ),
          },
        ]}
      />
      <PagedFooter
        list={paged}
        pageSize={PAGE_SIZE}
        totalUnit={intl.formatMessage({
          id: 'pages.rollouts.footer.unitPlans',
          defaultMessage: '个计划',
        })}
        style={{ marginTop: 12 }}
      />
      <CreateWizard
        open={wizardOpen}
        onClose={() => setWizardOpen(false)}
        onCreated={(rollout) => navigate(`/inventory/rollouts/${rollout.id}`)}
      />
    </>
  );
}
