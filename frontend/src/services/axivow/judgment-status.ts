import { request } from '@umijs/max';

export type JudgmentStatus = {
  window_hours: number;
  total: number;
  succeeded: number;
  failed: number;
  undetermined: number;
  budget_paused: number;
  skipped_other: number;
  latest_at?: string;
};

/** 组织级研判活动汇总；只包含计数与时间，不含事件或提示词正文。 */
export async function getJudgmentStatus(windowHours = 24) {
  return request<JudgmentStatus>('/api/v1/runtime/judgments/status', {
    method: 'GET',
    params: { window_hours: windowHours },
  });
}
