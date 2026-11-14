import { request } from '@umijs/max';

/**
 * 跨模块引用目录：表单选择已配置资源时使用这些接口，而不是借用管理端
 * 配置接口。后端只返回选择所需的最小字段，权限为 references:read。
 */

export type ReferenceList<T> = {
  items: T[];
  next_cursor?: string | null;
};

export type ModelProfileReference = {
  id: string;
  name?: string;
  model: string;
  kind: 'text' | 'embedding';
  default: boolean;
};

export type UserReference = {
  id: string;
  username: string;
  display_name?: string;
  role: string;
  disabled: boolean;
};

export type AgentReference = {
  id: string;
  type: 'installation' | 'instance';
  product?: string;
  hostname?: string;
};

export type EndpointReference = {
  id: string;
  hostname: string;
  status: string;
  installation_id?: string;
};

function listReferences<T>(
  path: string,
  params: Record<string, unknown> | undefined,
  options?: { silent?: boolean },
) {
  return request<ReferenceList<T>>(path, {
    params,
    skipErrorHandler: options?.silent,
  });
}

export function listModelProfileReferences(
  kind?: 'text' | 'embedding',
  options?: { silent?: boolean },
) {
  return listReferences<ModelProfileReference>(
    '/api/v1/references/model-profiles',
    kind ? { kind } : undefined,
    options,
  );
}

/** 用户目录按 cursor 翻页汇总，避免大组织只看到第一页。 */
export async function listUserReferences(options?: { silent?: boolean }) {
  const items: UserReference[] = [];
  let cursor: string | undefined;
  for (let page = 0; page < 10; page += 1) {
    const result = await listReferences<UserReference>(
      '/api/v1/references/users',
      { limit: 200, cursor },
      options,
    );
    items.push(...(result.items ?? []));
    if (!result.next_cursor) break;
    cursor = result.next_cursor;  }
  return { items };
}

export function listAgentReferences(options?: { silent?: boolean }) {
  return listReferences<AgentReference>(
    '/api/v1/references/agents',
    undefined,
    options,
  );
}

export function listEndpointReferences(options?: { silent?: boolean }) {
  return listReferences<EndpointReference>(
    '/api/v1/references/endpoints',
    undefined,
    options,
  );
}
