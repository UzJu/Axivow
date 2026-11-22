import {
  CheckCircleOutlined,
  CloseCircleOutlined,
  PauseCircleOutlined,
  RollbackOutlined,
  SyncOutlined,
} from '@ant-design/icons';
import { Tag } from 'antd';
import type { ReactNode } from 'react';
import type {
  RolloutStatus,
  TargetStatus,
  WaveStatus,
} from '@/services/axivow/rollouts';
import {
  ROLLOUT_STATUS_LABELS,
  TARGET_STATUS_LABELS,
  WAVE_STATUS_LABELS,
} from './model';

const ROLLOUT_ICONS: Record<RolloutStatus, ReactNode> = {
  active: <SyncOutlined spin />,
  paused: <PauseCircleOutlined />,
  completed: <CheckCircleOutlined />,
  aborted: <CloseCircleOutlined />,
  rolled_back: <RollbackOutlined />,
};

const ROLLOUT_COLORS: Record<RolloutStatus, string> = {
  active: 'blue',
  paused: 'orange',
  completed: 'green',
  aborted: 'default',
  rolled_back: 'purple',
};

const WAVE_COLORS: Record<WaveStatus, string> = {
  pending: 'default',
  active: 'blue',
  paused: 'orange',
  completed: 'green',
  failed: 'red',
};

const TARGET_COLORS: Record<TargetStatus, string> = {
  pending: 'default',
  offered: 'blue',
  acknowledged: 'geekblue',
  downloading: 'cyan',
  applying: 'gold',
  restarted: 'purple',
  verified: 'green',
  failed: 'red',
  rolled_back: 'magenta',
  skipped: 'default',
};

export function RolloutStatusTag({ status }: { status: RolloutStatus }) {
  return (
    <Tag color={ROLLOUT_COLORS[status]} icon={ROLLOUT_ICONS[status]}>
      {ROLLOUT_STATUS_LABELS[status] ?? status}
    </Tag>
  );
}

export function WaveStatusTag({ status }: { status: WaveStatus }) {
  return (
    <Tag color={WAVE_COLORS[status]}>
      {WAVE_STATUS_LABELS[status] ?? status}
    </Tag>
  );
}

export function TargetStatusTag({ status }: { status: TargetStatus }) {
  return (
    <Tag color={TARGET_COLORS[status]}>
      {TARGET_STATUS_LABELS[status] ?? status}
    </Tag>
  );
}
