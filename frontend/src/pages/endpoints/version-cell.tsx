import { getIntl, useIntl } from '@umijs/max';
import { Tooltip, Typography } from 'antd';
import type { EndpointUpgrade } from '@/services/axivow/inventory';

/** Version is evidence, not prose: monospace, with a v-prefix only when numeric. */
export function AgentVersion({ version }: { version?: string }) {
  if (!version) return <Typography.Text type="secondary">—</Typography.Text>;
  return (
    <span className="endpoint-version">
      {/^\d/.test(version) ? `v${version}` : version}
    </span>
  );
}

type StatusTone = 'success' | 'error' | 'processing' | 'secondary';
type LabelDescriptor = { id: string; defaultMessage: string };

const UPGRADE_STATUS: Record<
  string,
  { label: LabelDescriptor; tone: StatusTone }
> = {
  requested: {
    label: {
      id: 'pages.endpoints.upgradeStatus.requested',
      defaultMessage: '待下发',
    },
    tone: 'secondary',
  },
  approved: {
    label: {
      id: 'pages.endpoints.upgradeStatus.approved',
      defaultMessage: '待下发',
    },
    tone: 'secondary',
  },
  authorized: {
    label: {
      id: 'pages.endpoints.upgradeStatus.authorized',
      defaultMessage: '待下发',
    },
    tone: 'secondary',
  },
  dispatched: {
    label: {
      id: 'pages.endpoints.upgradeStatus.dispatched',
      defaultMessage: '已下发',
    },
    tone: 'processing',
  },
  acknowledged: {
    label: {
      id: 'pages.endpoints.upgradeStatus.acknowledged',
      defaultMessage: '已下发',
    },
    tone: 'processing',
  },
  executing: {
    label: {
      id: 'pages.endpoints.upgradeStatus.executing',
      defaultMessage: '执行中',
    },
    tone: 'processing',
  },
  succeeded: {
    label: {
      id: 'pages.endpoints.upgradeStatus.succeeded',
      defaultMessage: '升级成功',
    },
    tone: 'success',
  },
  failed: {
    label: {
      id: 'pages.endpoints.upgradeStatus.failed',
      defaultMessage: '升级失败',
    },
    tone: 'error',
  },
  rolled_back: {
    label: {
      id: 'pages.endpoints.upgradeStatus.rolledBack',
      defaultMessage: '已回滚',
    },
    tone: 'error',
  },
  expired: {
    label: {
      id: 'pages.endpoints.upgradeStatus.expired',
      defaultMessage: '已过期',
    },
    tone: 'secondary',
  },
  cancelled: {
    label: {
      id: 'pages.endpoints.upgradeStatus.cancelled',
      defaultMessage: '已取消',
    },
    tone: 'secondary',
  },
  unsupported: {
    label: {
      id: 'pages.endpoints.upgradeStatus.unsupported',
      defaultMessage: '不支持',
    },
    tone: 'error',
  },
};

/** 已下发后按 Agent 回报的阶段细化文案。 */
const UPGRADE_STAGE: Record<string, LabelDescriptor> = {
  offered: {
    id: 'pages.endpoints.upgradeStage.offered',
    defaultMessage: '端点已接受',
  },
  downloading: {
    id: 'pages.endpoints.upgradeStage.downloading',
    defaultMessage: '下载中',
  },
  verifying: {
    id: 'pages.endpoints.upgradeStage.verifying',
    defaultMessage: '校验中',
  },
  applying: {
    id: 'pages.endpoints.upgradeStage.applying',
    defaultMessage: '应用中',
  },
};

function upgradeStatusLabel(upgrade: EndpointUpgrade): {
  label: string;
  tone: StatusTone;
} {
  const intl = getIntl();
  const base = UPGRADE_STATUS[upgrade.status];
  if (upgrade.status === 'dispatched') {
    const stage = upgrade.stage ? UPGRADE_STAGE[upgrade.stage] : undefined;
    if (stage) return { label: intl.formatMessage(stage), tone: 'processing' };
    return {
      label: intl.formatMessage({
        id: 'pages.endpoints.upgradeStage.dispatchedWaiting',
        defaultMessage: '已下发·等待回报',
      }),
      tone: 'processing',
    };
  }
  return base
    ? { label: intl.formatMessage(base.label), tone: base.tone }
    : {
        label:
          upgrade.status ||
          intl.formatMessage({
            id: 'pages.endpoints.upgradeStage.unknown',
            defaultMessage: '未知状态',
          }),
        tone: 'secondary',
      };
}

function upgradeTooltip(upgrade: EndpointUpgrade): string {
  const intl = getIntl();
  const base = UPGRADE_STATUS[upgrade.status];
  const lines = [
    intl.formatMessage(
      {
        id: 'pages.endpoints.upgradeTooltip.status',
        defaultMessage: '升级状态：{label}',
      },
      { label: base ? intl.formatMessage(base.label) : upgrade.status },
    ),
  ];
  if (upgrade.stage) {
    const stage = UPGRADE_STAGE[upgrade.stage];
    lines.push(
      intl.formatMessage(
        {
          id: 'pages.endpoints.upgradeTooltip.stage',
          defaultMessage: '当前阶段：{stage}',
        },
        { stage: stage ? intl.formatMessage(stage) : upgrade.stage },
      ),
    );
  }
  if (upgrade.reason) {
    lines.push(
      intl.formatMessage(
        {
          id: 'pages.endpoints.upgradeTooltip.reason',
          defaultMessage: '最近报告：{reason}',
        },
        { reason: upgrade.reason },
      ),
    );
  }
  if (upgrade.updated_at) {
    lines.push(
      intl.formatMessage(
        {
          id: 'pages.endpoints.upgradeTooltip.updatedAt',
          defaultMessage: '更新时间：{time}',
        },
        { time: new Date(upgrade.updated_at).toLocaleString() },
      ),
    );
  }
  return lines.join('\n');
}

function statusTextType(
  tone: StatusTone,
): 'secondary' | 'success' | 'danger' | undefined {
  switch (tone) {
    case 'secondary':
      return 'secondary';
    case 'success':
      return 'success';
    case 'error':
      return 'danger';
    default:
      return undefined;
  }
}

/**
 * 目标版本来自进行中的升级计划或最近一次平台发起的升级动作，不代表端点
 * 已升级；只有实际版本与目标一致才标记“已确认”。带 upgrade 时同时展示
 * 控制面状态与 Agent 回报的阶段（下载中/应用中/失败原因），让“是否升级中、
 * 进度如何”可以直接看到。
 */
export function TargetVersion({
  actual,
  target,
  upgrade,
}: {
  actual?: string;
  target?: string | null;
  upgrade?: EndpointUpgrade | null;
}) {
  const intl = useIntl();
  const resolvedTarget = target || upgrade?.target_version || '';
  if (!resolvedTarget) {
    if (!upgrade) return <Typography.Text type="secondary">—</Typography.Text>;
    const status = upgradeStatusLabel(upgrade);
    return (
      <Tooltip title={upgradeTooltip(upgrade)}>
        <Typography.Text type={statusTextType(status.tone)}>
          {status.label}
        </Typography.Text>
      </Tooltip>
    );
  }
  const confirmed = actual === resolvedTarget;
  const status = upgrade ? upgradeStatusLabel(upgrade) : null;
  // 没有动作进度（纯灰度计划）时沿用原语义：版本不一致即“下发中”。
  const label = status
    ? status.label
    : confirmed
      ? intl.formatMessage({
          id: 'pages.endpoints.upgradeStatus.confirmed',
          defaultMessage: '已确认',
        })
      : intl.formatMessage({
          id: 'pages.endpoints.upgradeStatus.dispatching',
          defaultMessage: '下发中',
        });
  const tone: StatusTone = status
    ? status.tone
    : confirmed
      ? 'success'
      : 'secondary';
  return (
    <span className="endpoint-version">
      {/^\d/.test(resolvedTarget) ? `v${resolvedTarget}` : resolvedTarget}
      <Tooltip title={upgrade ? upgradeTooltip(upgrade) : undefined}>
        <Typography.Text
          type={statusTextType(tone)}
          style={{ marginInlineStart: 6, fontSize: 12 }}
        >
          {label}
        </Typography.Text>
      </Tooltip>
    </span>
  );
}
