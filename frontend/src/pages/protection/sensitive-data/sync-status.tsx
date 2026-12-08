import { ReloadOutlined } from '@ant-design/icons';
import { getIntl, useIntl } from '@umijs/max';
import { Button, Space, Tag, Tooltip, Typography } from 'antd';
import type { ReactNode } from 'react';
import type { SyncSummary } from './sync';

type Props = {
  summary: SyncSummary;
  loading: boolean;
  publishedRevision: number | null;
  onRefresh: () => void;
};

function syncDescription(summary: SyncSummary): string {
  const intl = getIntl();
  switch (summary.state) {
    case 'no_permission':
      return intl.formatMessage({
        id: 'pages.protection.sensitiveData.sync.noPermission',
        defaultMessage: '缺少 endpoints:read 权限，无法读取终端心跳回执。',
      });
    case 'error':
      return (
        summary.error ||
        intl.formatMessage({
          id: 'pages.protection.sensitiveData.sync.error',
          defaultMessage: '读取终端同步状态失败。',
        })
      );
    case 'no_endpoints':
      return intl.formatMessage({
        id: 'pages.protection.sensitiveData.sync.noEndpoints',
        defaultMessage: '组织内暂无已注册终端，无法判断同步状态。',
      });
    case 'unknown':
      return intl.formatMessage({
        id: 'pages.protection.sensitiveData.sync.unknown',
        defaultMessage: '终端尚未上报可判定的策略版本回执。',
      });
    case 'synced':
      return intl.formatMessage(
        {
          id: 'pages.protection.sensitiveData.sync.synced',
          defaultMessage:
            '已收到 {synced}/{total} 台终端的策略版本回执，均不低于当前已发布版本。回执只代表终端已接收 bundle，不代表已逐条验证执行效果。',
        },
        { synced: summary.synced, total: summary.total },
      );
    case 'partial': {
      const parts = [
        intl.formatMessage(
          {
            id: 'pages.protection.sensitiveData.sync.syncedCount',
            defaultMessage: '已同步 {count} 台',
          },
          { count: summary.synced },
        ),
        intl.formatMessage(
          {
            id: 'pages.protection.sensitiveData.sync.staleCount',
            defaultMessage: '待同步 {count} 台',
          },
          { count: summary.stale },
        ),
        intl.formatMessage(
          {
            id: 'pages.protection.sensitiveData.sync.unreportedCount',
            defaultMessage: '未上报 {count} 台',
          },
          { count: summary.unreported },
        ),
      ];
      if (summary.unparsed > 0) {
        parts.push(
          intl.formatMessage(
            {
              id: 'pages.protection.sensitiveData.sync.unparsedCount',
              defaultMessage: '版本无法判定 {count} 台',
            },
            { count: summary.unparsed },
          ),
        );
      }
      return intl.formatMessage(
        {
          id: 'pages.protection.sensitiveData.sync.partial',
          defaultMessage: '{parts}。同步状态来自终端心跳，未上报不等于失败。',
        },
        {
          parts: parts.join(
            intl.formatMessage({
              id: 'pages.protection.sensitiveData.listSeparator',
              defaultMessage: '，',
            }),
          ),
        },
      );
    }
    default:
      return '';
  }
}

/**
 * 只有拿到终端心跳回执中的策略版本时，才显示“Agent 已同步”。
 */
export default function SyncStatus({
  summary,
  loading,
  publishedRevision,
  onRefresh,
}: Props) {
  const intl = useIntl();
  let tag: ReactNode;
  if (publishedRevision === null) {
    tag = (
      <Tag>
        {intl.formatMessage({
          id: 'pages.protection.sensitiveData.sync.tag.unreported',
          defaultMessage: '同步状态未上报',
        })}
      </Tag>
    );
  } else if (summary.state === 'synced') {
    tag = (
      <Tag color="success">
        {intl.formatMessage(
          {
            id: 'pages.protection.sensitiveData.sync.tag.synced',
            defaultMessage: 'Agent 已同步 {synced}/{total}',
          },
          { synced: summary.synced, total: summary.total },
        )}
      </Tag>
    );
  } else if (summary.state === 'partial') {
    tag = (
      <Tag color="warning">
        {intl.formatMessage(
          {
            id: 'pages.protection.sensitiveData.sync.tag.partial',
            defaultMessage: '已同步 {synced}/{total}',
          },
          { synced: summary.synced, total: summary.total },
        )}
      </Tag>
    );
  } else if (summary.state === 'no_endpoints') {
    tag = (
      <Tag>
        {intl.formatMessage({
          id: 'pages.protection.sensitiveData.sync.tag.noEndpoints',
          defaultMessage: '暂无已注册终端',
        })}
      </Tag>
    );
  } else if (summary.state === 'error') {
    tag = (
      <Tag color="error">
        {intl.formatMessage({
          id: 'pages.protection.sensitiveData.sync.tag.error',
          defaultMessage: '同步状态读取失败',
        })}
      </Tag>
    );
  } else {
    tag = (
      <Tag>
        {intl.formatMessage({
          id: 'pages.protection.sensitiveData.sync.tag.unreported',
          defaultMessage: '同步状态未上报',
        })}
      </Tag>
    );
  }

  return (
    <Space size={4}>
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        {intl.formatMessage({
          id: 'pages.protection.sensitiveData.sync.label',
          defaultMessage: 'Agent 同步',
        })}
      </Typography.Text>
      <Tooltip
        title={
          publishedRevision === null
            ? intl.formatMessage({
                id: 'pages.protection.sensitiveData.sync.notPublished',
                defaultMessage:
                  '尚未发布策略；发布后以终端心跳回执判断同步状态。',
              })
            : syncDescription(summary)
        }
      >
        {tag}
      </Tooltip>
      <Button
        type="text"
        size="small"
        icon={<ReloadOutlined />}
        loading={loading}
        onClick={onRefresh}
        aria-label={intl.formatMessage({
          id: 'pages.protection.sensitiveData.sync.refresh',
          defaultMessage: '刷新 Agent 同步状态',
        })}
      />
    </Space>
  );
}
