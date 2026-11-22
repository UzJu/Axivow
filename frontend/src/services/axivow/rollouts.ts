import { request } from '@umijs/max';
import { mutationHeaders } from './mutations';

/**
 * Agent 升级计划 API，对应 spec 2026-11-22-agent-update-rollout-design.md
 * 第 6 节：/api/v1/agent-rollouts 及六个动作端点。
 * 状态只按服务端返回渲染，不在前端推断“已完成/已升级”。
 */

export type RolloutStatus =
  | 'active'
  | 'paused'
  | 'completed'
  | 'aborted'
  | 'rolled_back';

export type WaveStatus =
  | 'pending'
  | 'active'
  | 'paused'
  | 'completed'
  | 'failed';

export type TargetStatus =
  | 'pending'
  | 'offered'
  | 'acknowledged'
  | 'downloading'
  | 'applying'
  | 'restarted'
  | 'verified'
  | 'failed'
  | 'rolled_back'
  | 'skipped';

export type RolloutScope = { type: 'group'; group_ids: string[] };

export type RolloutWave = {
  id: string;
  seq: number;
  percent: number;
  status: WaveStatus;
  started_at: string | null;
  completed_at: string | null;
  total: number;
  counts: Partial<Record<TargetStatus, number>>;
};

export type AgentRollout = {
  id: string;
  target_version: string;
  rollback_version: string;
  status: RolloutStatus;
  scope: RolloutScope;
  failure_threshold: number;
  auto_advance: boolean;
  window_start: string | null;
  window_end: string | null;
  pause_reason: string;
  created_at: string;
  started_at: string | null;
  completed_at: string | null;
  /** 列表与详情都应返回波次统计；缺失时页面显示“—”，不猜进度。 */
  waves?: RolloutWave[];
};

export type RolloutTarget = {
  id: string;
  rollout_id: string;
  wave_id: string;
  wave_seq: number;
  endpoint_id: string;
  /** 后端联表补充；缺失时页面退回显示 endpoint_id。 */
  hostname?: string;
  os: string;
  arch: string;
  from_version: string;
  status: TargetStatus;
  stage: string;
  error_code: string;
  error_detail: string;
  action_id: string;
  offered_at: string | null;
  restarted_at: string | null;
  verified_at: string | null;
  updated_at: string;
};

export type RolloutWaveInput = { percent: number };

export type CreateRolloutInput = {
  target_version: string;
  scope: RolloutScope;
  waves: RolloutWaveInput[];
  /** 0..1 小数，界面按百分比输入后除以 100。 */
  failure_threshold: number;
  auto_advance: boolean;
  window_start?: string;
  window_end?: string;
  rollback_version?: string;
  dry_run: boolean;
};

export type RolloutIssue = {
  code: string;
  message: string;
  endpoint_ids?: string[];
};

export type RolloutPreviewWave = {
  seq: number;
  percent: number;
  endpoint_ids: string[];
};

export type RolloutPreview = {
  total: number;
  by_os: Record<string, number>;
  by_arch: Record<string, number>;
  by_version: Record<string, number>;
  waves: RolloutPreviewWave[];
};

export type RolloutPreflightResult = {
  ok: boolean;
  issues: RolloutIssue[];
  /** 预检失败（400）时没有预览。 */
  preview: RolloutPreview | null;
  /** 仅 dry_run=false 且创建成功时返回。 */
  rollout?: AgentRollout;
};

export type RolloutAction =
  | 'start'
  | 'promote'
  | 'pause'
  | 'resume'
  | 'abort'
  | 'rollback';

export type RolloutListParams = {
  status?: string;
  cursor?: string | null;
  limit?: number;
};

export type RolloutTargetParams = {
  status?: string;
  os?: string;
  cursor?: string | null;
  limit?: number;
};

export const ROLLOUT_ISSUE_LABELS: Record<string, string> = {
  artifact_missing: '缺少目标版本制品',
  below_min_source_version: '当前版本低于最低升级来源版本',
  already_on_version: '端点已在目标版本',
  conflicting_rollout: '端点已参与其他进行中的升级计划',
  release_index_invalid: '发布索引无效',
  rollback_version_missing: '回滚版本缺少制品',
};

export function rolloutIssueLabel(code: string) {
  return ROLLOUT_ISSUE_LABELS[code] ?? code;
}

/** POST /api/v1/agent-rollouts：dry_run=true 只做预检与预览。 */
export async function createRollout(
  input: CreateRolloutInput,
): Promise<RolloutPreflightResult> {
  return request<RolloutPreflightResult>('/api/v1/agent-rollouts', {
    method: 'POST',
    headers: await mutationHeaders(),
    data: input,
  });
}

/** GET /api/v1/agent-rollouts：cursor 分页，可按 status 过滤。 */
export async function listRollouts(params: RolloutListParams = {}) {
  return request<{
    items: AgentRollout[];
    next_cursor: string | null;
    total?: number;
  }>('/api/v1/agent-rollouts', {
    method: 'GET',
    params: {
      status: params.status,
      cursor: params.cursor ?? undefined,
      limit: params.limit,
    },
  });
}

/** GET /api/v1/agent-rollouts/{id}：含波次统计。 */
export async function getRollout(id: string) {
  return request<AgentRollout>(
    `/api/v1/agent-rollouts/${encodeURIComponent(id)}`,
    { method: 'GET' },
  );
}

/** GET /api/v1/agent-rollouts/{id}/targets：target 分页。 */
export async function listRolloutTargets(
  id: string,
  params: RolloutTargetParams = {},
) {
  return request<{
    items: RolloutTarget[];
    next_cursor: string | null;
    total?: number;
  }>(`/api/v1/agent-rollouts/${encodeURIComponent(id)}/targets`, {
    method: 'GET',
    params: {
      status: params.status,
      os: params.os,
      cursor: params.cursor ?? undefined,
      limit: params.limit,
    },
  });
}

/** POST /api/v1/agent-rollouts/{id}/{action}：pause/abort/rollback 必须带 reason。 */
export async function rolloutAction(
  id: string,
  action: RolloutAction,
  input?: { reason?: string },
) {
  return request<AgentRollout>(
    `/api/v1/agent-rollouts/${encodeURIComponent(id)}/${action}`,
    {
      method: 'POST',
      headers: await mutationHeaders(),
      data: input?.reason ? { reason: input.reason } : {},
    },
  );
}

const SETTLED_STATUSES: TargetStatus[] = [
  'verified',
  'failed',
  'rolled_back',
  'skipped',
];

/**
 * 计划级进度。只有 verified 计入成功；failed 单独计数，
 * rolled_back/skipped 计入已结束但不算成功。缺 waves 时 total=0，页面显示“—”。
 */
export function rolloutProgress(rollout: AgentRollout) {
  let total = 0;
  let verified = 0;
  let failed = 0;
  let settled = 0;
  for (const wave of rollout.waves ?? []) {
    total += wave.total;
    verified += wave.counts.verified ?? 0;
    failed += wave.counts.failed ?? 0;
    for (const status of SETTLED_STATUSES) {
      settled += wave.counts[status] ?? 0;
    }
  }
  return {
    total,
    verified,
    failed,
    settled,
    percent: total > 0 ? Math.round((verified / total) * 100) : 0,
  };
}

/**
 * 解析后端错误体。预检失败为 400 `rollout_preflight_failed`，
 * issues 在 `details.issues`；其他错误返回空 issues 交给 apiErrorMessage。
 */
export function rolloutErrorBody(error: unknown) {
  const data = (
    error as {
      response?: {
        data?: {
          code?: string;
          error?: string;
          message?: string;
          details?: { issues?: RolloutIssue[] };
        };
      };
    }
  )?.response?.data;
  const issues = Array.isArray(data?.details?.issues)
    ? data.details.issues
    : [];
  return {
    code: data?.code || data?.error || '',
    message: data?.message || '',
    issues,
  };
}
