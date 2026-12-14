import type { Dayjs } from 'dayjs';
import type {
  AgentRollout,
  CreateRolloutInput,
} from '@/services/axivow/rollouts';

export const MAX_WAVES = 20;

export type WizardValues = {
  target_version: string;
  group_ids: string[];
  waves: { percent: number }[];
  failure_threshold: number;
  auto_advance: boolean;
  window?: [Dayjs | null, Dayjs | null] | null;
  rollback_version?: string;
};

export type CreateWizardProps = {
  open: boolean;
  onClose: () => void;
  onCreated: (rollout: AgentRollout) => void;
};

export type VersionOption = { value: string; label: string };

/** 百分比输入转服务端 0..1 小数；窗口转 ISO；dry_run 由调用方决定。 */
export function buildCreateInput(
  values: WizardValues,
  dryRun: boolean,
): CreateRolloutInput {
  return {
    target_version: values.target_version,
    scope: { type: 'group', group_ids: values.group_ids ?? [] },
    waves: (values.waves ?? []).map((wave) => ({ percent: wave.percent })),
    failure_threshold: (values.failure_threshold ?? 0) / 100,
    auto_advance: Boolean(values.auto_advance),
    window_start: values.window?.[0]
      ? values.window[0].toISOString()
      : undefined,
    window_end: values.window?.[1] ? values.window[1].toISOString() : undefined,
    rollback_version: values.rollback_version || undefined,
    dry_run: dryRun,
  };
}

export const INITIAL_VALUES = {
  waves: [{ percent: 10 }, { percent: 40 }, { percent: 50 }],
  failure_threshold: 10,
  auto_advance: true,
};
