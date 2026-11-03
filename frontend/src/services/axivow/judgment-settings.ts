import { request } from '@umijs/max';
import { mutationHeaders } from './mutations';

export type JudgmentFailureMode = 'observe' | 'closed';

export type RuntimeJudgmentSettings = {
  enabled: boolean;
  events: string[];
  timeout_ms: number;
  min_confidence: number;
  failure_mode: JudgmentFailureMode;
  risk_block_threshold: number;
  canary_percent: number;
  shadow: boolean;
  updated_at?: string;
};

export const defaultJudgmentSettings: RuntimeJudgmentSettings = {
  enabled: false,
  events: ['UserPromptSubmit', 'PreToolUse', 'PermissionRequest'],
  timeout_ms: 2500,
  min_confidence: 0.8,
  failure_mode: 'observe',
  risk_block_threshold: 0,
  canary_percent: 100,
  shadow: false,
};

export function getJudgmentSettings() {
  return request<RuntimeJudgmentSettings>('/api/v1/runtime/judgment-settings', {
    method: 'GET',
  });
}

export async function saveJudgmentSettings(
  value: RuntimeJudgmentSettings,
): Promise<RuntimeJudgmentSettings> {
  return request<RuntimeJudgmentSettings>(
    '/api/v1/runtime/judgment-settings',
    {
      method: 'PUT',
      headers: await mutationHeaders(),
      data: value,
    },
  );
}
