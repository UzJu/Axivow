import { request } from '@umijs/max';
import { mutationHeaders } from './mutations';

/**
 * Agent 委派（父 Agent -> 子 Agent）API，契约来源 api/openapi/axivow.yaml。
 * 子委派的动作、资源范围和剩余有效期都不能超过父委派。
 */

export type DelegationScope = {
  paths?: string[];
  hosts?: string[];
  data_classes?: string[];
};

export type AgentDelegation = {
  id: string;
  organization_id?: string;
  parent_agent_id: string;
  child_agent_id: string;
  product?: string;
  allowed_actions: string[];
  resource_scope?: DelegationScope;
  max_ttl_seconds: number;
  parent_delegation_id?: string;
  created_by?: string;
  created_at: string;
  expires_at: string;
  revoked_at?: string | null;
};

export type AgentDelegationCreate = {
  parent_agent_id: string;
  child_agent_id: string;
  product?: string;
  allowed_actions: string[];
  resource_scope?: DelegationScope;
  ttl_seconds?: number;
  expires_at?: string;
  parent_delegation_id?: string;
};

export type AgentDelegationList = {
  items: AgentDelegation[];
  next_cursor?: string | null;
};

export type AgentDelegationListParams = {
  cursor?: string;
  limit?: number;
  parent_agent_id?: string;
  child_agent_id?: string;
  product?: string;
  active?: boolean;
};

export function listAgentDelegations(params: AgentDelegationListParams = {}) {
  return request<AgentDelegationList>('/api/v1/agent-delegations', {
    method: 'GET',
    params,
  });
}

export async function createAgentDelegation(input: AgentDelegationCreate) {
  return request<AgentDelegation>('/api/v1/agent-delegations', {
    method: 'POST',
    headers: await mutationHeaders(),
    data: input,
  });
}

export async function revokeAgentDelegation(id: string, reason?: string) {
  return request<AgentDelegation>(
    `/api/v1/agent-delegations/${encodeURIComponent(id)}/revoke`,
    {
      method: 'POST',
      headers: await mutationHeaders(),
      data: reason ? { reason } : {},
    },
  );
}
