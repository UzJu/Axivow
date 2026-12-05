import { ReloadOutlined } from '@ant-design/icons';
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
  switch (summary.state) {
    case 'no_permission':
      return '缺少 endpoints:read 权限，无法读取终端心跳回执。';
    case 'error':
      return summary.error || '读取终端同步状态失败。';
    case 'no_endpoints':
      return '组织内暂无已注册终端，无法判断同步状态。';
    case 'unknown':
      return '终端尚未上报可判定的策略版本回执。';
    case 'synced':
      return `已收到 ${summary.synced}/${summary.total} 台终端的策略版本回执，均不低于当前已发布版本。回执只代表终端已接收 bundle，不代表已逐条验证执行效果。`;
    case 'partial': {
      const parts = [
        `已同步 ${summary.synced} 台`,
        `待同步 ${summary.stale} 台`,
        `未上报 ${summary.unreported} 台`,
      ];
      if (summary.unparsed > 0) {
        parts.push(`版本无法判定 ${summary.unparsed} 台`);
      }
      return `${parts.join('，')}。同步状态来自终端心跳，未上报不等于失败。`;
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
  let tag: ReactNode;
  if (publishedRevision === null) {
    tag = <Tag>同步状态未上报</Tag>;
  } else if (summary.state === 'synced') {
    tag = (
      <Tag color="success">
        Agent 已同步 {summary.synced}/{summary.total}
      </Tag>
    );
  } else if (summary.state === 'partial') {
    tag = (
      <Tag color="warning">
        已同步 {summary.synced}/{summary.total}
      </Tag>
    );
  } else if (summary.state === 'no_endpoints') {
    tag = <Tag>暂无已注册终端</Tag>;
  } else if (summary.state === 'error') {
    tag = <Tag color="error">同步状态读取失败</Tag>;
  } else {
    tag = <Tag>同步状态未上报</Tag>;
  }

  return (
    <Space size={4}>
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        Agent 同步
      </Typography.Text>
      <Tooltip
        title={
          publishedRevision === null
            ? '尚未发布策略；发布后以终端心跳回执判断同步状态。'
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
        aria-label="刷新 Agent 同步状态"
      />
    </Space>
  );
}
