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
  rolloutStatusLabel,
  targetStageLabel,
  targetStatusLabel,
  type TargetStageGroup,
  waveStatusLabel,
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
      {rolloutStatusLabel(status)}
    </Tag>
  );
}

export function WaveStatusTag({ status }: { status: WaveStatus }) {
  return <Tag color={WAVE_COLORS[status]}>{waveStatusLabel(status)}</Tag>;
}

export function TargetStatusTag({ status }: { status: TargetStatus }) {
  return <Tag color={TARGET_COLORS[status]}>{targetStatusLabel(status)}</Tag>;
}

const STAGE_COLORS: Record<TargetStageGroup, string> = {
  pending: 'default',
  offered: 'blue',
  executing: 'gold',
  restarted: 'purple',
  verified: 'green',
  failed: 'red',
  rolled_back: 'magenta',
  skipped: 'default',
};

export function TargetStageTag({ stage }: { stage: TargetStageGroup }) {
  return <Tag color={STAGE_COLORS[stage]}>{targetStageLabel(stage)}</Tag>;
}
