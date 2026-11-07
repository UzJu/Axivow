import { request } from '@umijs/max';
import { mutationHeaders } from './mutations';

/**
 * 工具与数据授权（ToolGrant）API，契约来源 api/openapi/axivow.yaml。
 * 授权只回答“哪个 principal 可以在什么资源上执行哪个动作”，不携带检测结论。
 */

export type ToolGrantPrincipalType = 'agent' | 'user' | 'system';

export type ToolGrantAction =
  | 'execute'
  | 'read'
  | 'write'
  | 'network'
  | 'data:read'
  | 'data:egress';

export type ToolGrantEffect = 'allow' | 'deny';

export type ToolGrantSource = 'policy' | 'approval' | 'builtin_safe';

export type ToolGrantResourceScope = {
  paths?: string[];
  hosts?: string[];
  asset_ids?: string[];
  data_classes?: string[];
};

export type ToolGrantConstraints = {
  max_bytes?: number;
  ttl_seconds?: number;
  approval_required?: boolean;
  max_calls?: number;
};

export type ToolGrant = {
  id: string;
  organization_id?: string;
  principal_type: ToolGrantPrincipalType;
  principal_id: string;
  product: string;
  tool_pattern: string;
  allowed_actions: ToolGrantAction[];
  effect: ToolGrantEffect;
  resource_scope?: ToolGrantResourceScope;
  constraints?: ToolGrantConstraints;
  source: ToolGrantSource;
  params_hash?: string;
  approval_request_id?: string;
  expires_at?: string | null;
  revoked_at?: string | null;
  created_by?: string;
  created_at: string;
};

export type ToolGrantCreate = {
  principal_type: ToolGrantPrincipalType;
  principal_id: string;
  product: string;
  tool_pattern: string;
  allowed_actions: ToolGrantAction[];
  effect?: ToolGrantEffect;
  resource_scope?: ToolGrantResourceScope;
  constraints?: ToolGrantConstraints;
  expires_at?: string;
};

export type ToolGrantList = {
  items: ToolGrant[];
  next_cursor?: string | null;
};

export type ToolGrantListParams = {
  cursor?: string;
  limit?: number;
  principal_type?: ToolGrantPrincipalType;
  principal_id?: string;
  product?: string;
  tool_pattern?: string;
  source?: ToolGrantSource;
  active?: boolean;
};

export function listToolGrants(params: ToolGrantListParams = {}) {
  return request<ToolGrantList>('/api/v1/tool-grants', {
    method: 'GET',
    params,
  });
}

export async function createToolGrant(input: ToolGrantCreate) {
  return request<ToolGrant>('/api/v1/tool-grants', {
    method: 'POST',
    headers: await mutationHeaders(),
    data: input,
  });
}

export async function revokeToolGrant(id: string, reason?: string) {
  return request<ToolGrant>(
    `/api/v1/tool-grants/${encodeURIComponent(id)}/revoke`,
    {
      method: 'POST',
      headers: await mutationHeaders(),
      data: reason ? { reason } : {},
    },
  );
}
