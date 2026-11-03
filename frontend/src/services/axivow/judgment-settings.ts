import { request } from '@umijs/max';
import { mutationHeaders } from './mutations';

export type JudgmentFailureMode = 'observe' | 'closed';

export type RuntimeJudgmentSettings = {
  /** 同步兜底研判：规则未给出决策时才调用模型。 */
  enabled: boolean;
  /** 异步告警研判：规则命中并产生告警后由 Worker 分析。 */
  async_enabled: boolean;
  events: string[];
  timeout_ms: number;
  min_confidence: number;
  failure_mode: JudgmentFailureMode;
  risk_block_threshold: number;
  canary_percent: number;
  shadow: boolean;
  updated_at?: string;
};

/**
 * 控制点不交给用户逐项选择：所有已支持的 Hook 事件默认纳入。
 * 后端会过滤未知事件，Agent 再按产品能力与同步点决定是否实际调用。
 */
export const ALL_JUDGMENT_EVENTS = [
  'UserPromptSubmit',
  'PreToolUse',
  'PermissionRequest',
  'ConfigChange',
  'PostToolBatch',
  'preToolUse',
  'beforeSubmitPrompt',
  'beforeShellExecution',
  'beforeMCPExecution',
  'beforeReadFile',
  'beforeTabFileRead',
  'subagentStart',
  'tool.execute.before',
  'pre_tool_call',
  'TaskStart',
  'before_tool_call',
  'before_agent_run',
] as const;

export const defaultJudgmentSettings: RuntimeJudgmentSettings = {
  enabled: false,
  async_enabled: false,
  events: [...ALL_JUDGMENT_EVENTS],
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
