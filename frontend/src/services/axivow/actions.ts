import { request } from '@umijs/max';
import type { ApprovalRequest } from './approvals';
import { mutationHeaders } from './mutations';

/**
 * 响应动作 API：对应 /api/v1/actions 列表、详情、cancel 与 recover。
 * 后端返回规范状态机词汇 `state`；早期端点可能返回 `type`/`status`，
 * 页面用 actionTypeOf/actionStateOf 统一取值，不自行推断状态。
 */

export type ActionState =
  | 'requested'
  | 'pending_approval'
  | 'approved'
  | 'dispatched'
  | 'acknowledged'
  | 'executing'
  | 'succeeded'
  | 'partial'
  | 'failed'
  | 'unsupported'
  | 'expired'
  | 'recovery_requested'
  | 'recovering'
  | 'recovered'
  | 'verified'
  | 'denied'
  | 'cancelled';

export type UninstallReport = {
  observed_at: string;
  service: string;
  processes: string;
  files: string;
};

export type UninstallTarget = {
  action_id: string;
  endpoint_id: string;
  installation_id: string;
  os: string;
  delivered_at: string;
  state_version: number;
  last_heartbeat_at?: string;
  credential_state: 'active' | 'revoked' | 'replaced' | 'unavailable';
};

export type ActionEvent = {
  id: string;
  action_id: string;
  seq: number;
  state: string;
  outcome?: string;
  source?: 'http' | 'agent_grpc' | 'worker' | 'system';
  actor_type?: 'user' | 'agent' | 'system';
  actor_id?: string;
  reason?: string;
  occurred_at: string;
  uninstall_evidence?: { report?: UninstallReport; installation_id?: string; source?: string; legacy_uninstall_status?: string };
};

export type ControlActionIntent = {
  id: string;
  organization_id?: string;
  action: string;
  action_version?: string;
  target_type: string;
  target_id: string;
  product?: string;
  reason?: string;
  reason_code?: string;
  parameters?: Record<string, unknown>;
  params_hash?: string;
  intent_hash?: string;
  required_capability?: string;
  state: string;
  approval_request_id?: string;
  approval_grant_id?: string;
  command_id?: string;
  parent_batch_id?: string;
  idempotency_key?: string;
  created_by?: string;
  created_at: string;
  expires_at?: string;
  completed_at?: string;
  /** 仅详情接口返回；列表不返回事件时间线。 */
  events?: ActionEvent[];
  uninstall_target?: UninstallTarget;
  uninstall_pending_reboot?: boolean;
  /** 兼容早期端点返回的 Action 形状。 */
  type?: string;
  status?: string;
};

export type ActionList = {
  items: ControlActionIntent[];
  next_cursor?: string | null;
};

export type ActionQuery = {
  /** 可重复传入；多个状态之间是 OR 关系。 */
  status?: string[];
  type?: string;
  target_type?: string;
  target_id?: string;
  approval_request_id?: string;
  command_id?: string;
  cursor?: string;
  limit?: number;
};

export type ActionCancelInput = {
  reason: string;
  idempotency_key?: string;
};

export type ActionRecoverInput = {
  reason: string;
  idempotency_key: string;
};

export type ActionRecoverResult = {
  action: ControlActionIntent;
  approval_request?: ApprovalRequest;
};

export function apiErrorMessage(error: unknown, fallback = '请求失败') {
  const candidate = error as {
    response?: { data?: { message?: string } };
    message?: string;
  };
  return candidate?.response?.data?.message || candidate?.message || fallback;
}

/** 列表条目统一取动作类型；不把缺失值猜成某个具体动作。 */
export function actionTypeOf(action: ControlActionIntent) {
  return action.action || action.type || '';
}

/** 列表条目统一取状态机状态。 */
export function actionStateOf(action: ControlActionIntent) {
  return action.state || action.status || '';
}

function buildQuery(params?: ActionQuery) {
  if (!params) return '';
  const query = new URLSearchParams();
  for (const status of params.status ?? []) {
    if (status) query.append('status', status);
  }
  const stringKeys = [
    'type',
    'target_type',
    'target_id',
    'approval_request_id',
    'command_id',
    'cursor',
  ] as const;
  for (const key of stringKeys) {
    const value = params[key];
    if (value) query.set(key, String(value));
  }
  if (params.limit !== undefined) query.set('limit', String(params.limit));
  return query.toString();
}

/** GET /api/v1/actions：按组织作用域列出控制动作，cursor 分页。 */
export async function listControlActions(params?: ActionQuery) {
  const suffix = buildQuery(params);
  return request<ActionList>(
    `/api/v1/actions${suffix ? `?${suffix}` : ''}`,
    { method: 'GET' },
  );
}

/** GET /api/v1/actions/{id}：动作字段与有界事件时间线。 */
export async function getControlAction(actionId: string) {
  return request<ControlActionIntent>(
    `/api/v1/actions/${encodeURIComponent(actionId)}`,
    { method: 'GET' },
  );
}

/** POST /api/v1/actions/{id}/cancel：取消尚未分发的动作意图。 */
export async function cancelControlAction(
  actionId: string,
  input: ActionCancelInput,
) {
  return request<ControlActionIntent>(
    `/api/v1/actions/${encodeURIComponent(actionId)}/cancel`,
    {
      method: 'POST',
      headers: await mutationHeaders(),
      data: input,
    },
  );
}

/**
 * POST /api/v1/actions/{id}/recover：创建一条恢复命令。原动作只会进入
 * recovery_requested，Agent 确认后才到达 recovered，不能提前声称已恢复。
 */
export async function recoverControlAction(
  actionId: string,
  input: ActionRecoverInput,
) {
  return request<ActionRecoverResult>(
    `/api/v1/actions/${encodeURIComponent(actionId)}/recover`,
    {
      method: 'POST',
      headers: await mutationHeaders(),
      data: input,
    },
  );
}

export type ActionOverview = {
  total: number;
  awaitingApproval: number;
  executing: number;
  failed: number;
  loaded: number;
  /** true 表示动作数量超过统计上限，指标只覆盖最近加载的一部分。 */
  truncated: boolean;
};

const OVERVIEW_PAGE_SIZE = 200;
const OVERVIEW_MAX_PAGES = 5;

/**
 * 动作概览。后端没有动作指标端点，这里按最新顺序翻页统计（最多
 * 5×200 条）；超过上限时 truncated=true，页面必须说明统计范围，
 * 不能把截断后的数量当作全量。
 */
export async function loadActionOverview(): Promise<ActionOverview> {
  let cursor: string | undefined;
  let loaded = 0;
  let awaitingApproval = 0;
  let executing = 0;
  let failed = 0;
  const seenCursors = new Set<string>();

  for (let page = 0; page < OVERVIEW_MAX_PAGES; page += 1) {
    const data = await listControlActions({
      cursor,
      limit: OVERVIEW_PAGE_SIZE,
    });
    for (const action of data.items ?? []) {
      loaded += 1;
      const state = actionStateOf(action);
      if (state === 'pending_approval') awaitingApproval += 1;
      if (state === 'executing') executing += 1;
      if (state === 'failed') failed += 1;
    }
    const next = data.next_cursor ?? undefined;
    if (!next) {
      return {
        total: loaded,
        awaitingApproval,
        executing,
        failed,
        loaded,
        truncated: false,
      };
    }
    if (seenCursors.has(next)) break;
    seenCursors.add(next);
    cursor = next;
  }

  return {
    total: loaded,
    awaitingApproval,
    executing,
    failed,
    loaded,
    truncated: true,
  };
}

export async function submitUninstallOperatorReport(action: ControlActionIntent, report: unknown) {
  return request(uninstallJobPath(action, 'verification'), {
    method: 'POST', headers: await mutationHeaders(), data: report,
  });
}

export async function revokeUninstallCredential(action: ControlActionIntent, installationId: string) {
  return request(uninstallJobPath(action, 'revoke'), {
    method: 'POST', headers: await mutationHeaders(), data: { installation_id: installationId },
  });
}

function uninstallJobPath(action: ControlActionIntent, operation: 'verification' | 'revoke') {
  return `/api/v1/endpoints/${encodeURIComponent(action.target_id)}/uninstall-jobs/${encodeURIComponent(action.id)}/${operation}`;
}
