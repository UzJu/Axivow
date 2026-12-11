import { request } from '@umijs/max';
import type { EndpointOwner } from '@/services/ant-design-pro/api';

/**
 * Skill 资产与运行时调用 / 告警的关联契约。
 *
 * 关联只使用真实证据：Skill 名称、已观测终端集合、事件 agent_product 和
 * 会话内 tool_input.skill 精确匹配。同会话出现同名 Skill 不等于该 Skill
 * 导致了告警。
 */

export type SkillRuntimeInvocation = {
  /** Backend 内部 agent_sessions.id。 */
  session_id: string;
  endpoint_id: string;
  endpoint_hostname: string;
  /** 组织登记的终端归属人；null 表示尚未登记。 */
  endpoint_owner?: EndpointOwner | null;
  agent_product: string;
  /** 适配器原生会话 ID。 */
  native_session_id: string;
  session_status: string;
  last_invoked_at: string;
  /** 最近一次调用的原生 tool-use ID；未上报时为空。 */
  tool_use_id?: string;
  /** 已确认加载（outcome=loaded）的调用次数。 */
  invocation_count: number;
  /** 加载失败次数；失败不算作已加载。 */
  failed_count: number;
  /** 只观察到尝试、尚无结果的次数。 */
  attempted_count: number;
  /** 与该会话关联的运行时告警总数。 */
  alert_count: number;
};

export type SkillRuntimeInvocationPage = {
  items: SkillRuntimeInvocation[];
  total: number;
  limit: number;
  offset: number;
};

export type SkillAssetCandidate = {
  asset_id: string;
  name: string;
  version?: string;
  source_path?: string;
  agent_product?: string;
};

export type AlertRelatedSkill = {
  asset_id: string;
  name: string;
  version?: string;
  source_path?: string;
  agent_product?: string;
  endpoint_id: string;
  endpoint_hostname: string;
  /** 组织登记的终端归属人；null 表示尚未登记。 */
  endpoint_owner?: EndpointOwner | null;
  session_id?: string;
  native_session_id?: string;
  invocation_count: number;
  last_invoked_at: string;
  alert_count: number;
  /** 可核查的匹配依据，例如 tool_input.skill=xxx。 */
  evidence: string[];
  /** 同名多资产/多产品时为 true；不得由前端自行选一个。 */
  ambiguous: boolean;
  candidates?: SkillAssetCandidate[];
};

export type UnmatchedSkillName = {
  name: string;
  invocation_count: number;
  last_invoked_at: string;
  endpoint_id?: string;
  endpoint_hostname?: string;
  /** 组织登记的终端归属人；null 表示尚未登记。 */
  endpoint_owner?: EndpointOwner | null;
  reason: string;
};

export type AlertRelatedSkills = {
  alert_id: string;
  session_id?: string;
  matched: AlertRelatedSkill[];
  unmatched: UnmatchedSkillName[];
  basis: string[];
  note: string;
};

export async function listSkillRuntimeInvocations(
  assetId: string,
  params?: { limit?: number; offset?: number },
) {
  return request<SkillRuntimeInvocationPage>(
    `/api/v1/assets/${encodeURIComponent(assetId)}/runtime-invocations`,
    { method: 'GET', params },
  );
}

export async function getAlertRelatedSkills(alertId: string, limit = 20) {
  return request<AlertRelatedSkills>(
    `/api/v1/runtime/alerts/${encodeURIComponent(alertId)}/related-skills`,
    { method: 'GET', params: { limit } },
  );
}
