import { getIntl, request } from '@umijs/max';

/** OpenAPI 密钥元数据；secret 只在创建响应中出现一次，后端仅保存其哈希。 */
export type OpenAPIKey = {
  id: string;
  name: string;
  description?: string;
  key_id: string;
  prefix: string;
  scopes: string[];
  disabled: boolean;
  expires_at: string | null;
  last_used_at: string | null;
  created_by_id: string;
  created_by_name: string;
  created_at: string;
  updated_at: string;
};

export type OpenAPIKeyList = {
  items: OpenAPIKey[];
  next_cursor: string | null;
};

export type OpenAPIKeyCreate = {
  name: string;
  description?: string;
  scopes: string[];
  /** 省略或 null 表示永不过期；必须是未来时间。 */
  expires_at?: string | null;
};

/**
 * PATCH 语义：省略字段保持不变；`expires_at: null` 显式清除有效期；
 * 禁用/启用通过 `disabled` 切换。
 */
export type OpenAPIKeyPatch = {
  name?: string;
  description?: string;
  scopes?: string[];
  disabled?: boolean;
  expires_at?: string | null;
};

export type OpenAPIKeyCreateResponse = {
  key: OpenAPIKey;
  secret: string;
};

/** 单页列表；cursor 为空时返回第一页。 */
export async function listOpenAPIKeys(params?: {
  cursor?: string;
}): Promise<OpenAPIKeyList> {
  return request('/api/v1/openapi-keys', { method: 'GET', params });
}

/** 跟随 next_cursor 拉取全部密钥；最多 50 页，防止后端异常导致死循环。 */
export async function listAllOpenAPIKeys(): Promise<OpenAPIKey[]> {
  const items: OpenAPIKey[] = [];
  let cursor: string | null = null;
  for (let page = 0; page < 50; page += 1) {
    const result = await listOpenAPIKeys(cursor ? { cursor } : undefined);
    items.push(...(result.items ?? []));
    cursor = result.next_cursor ?? null;
    if (!cursor) break;
  }
  return items;
}

export async function getOpenAPIKey(id: string): Promise<OpenAPIKey> {
  return request(`/api/v1/openapi-keys/${encodeURIComponent(id)}`, {
    method: 'GET',
  });
}

export async function createOpenAPIKey(
  body: OpenAPIKeyCreate,
): Promise<OpenAPIKeyCreateResponse> {
  return request('/api/v1/openapi-keys', { method: 'POST', data: body });
}

export async function updateOpenAPIKey(
  id: string,
  patch: OpenAPIKeyPatch,
): Promise<OpenAPIKey> {
  return request(`/api/v1/openapi-keys/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    data: patch,
  });
}

export async function deleteOpenAPIKey(id: string): Promise<void> {
  return request(`/api/v1/openapi-keys/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  });
}

/** 提取后端统一错误体 {code, message, request_id} 中的可读文本。 */
export function openAPIKeyErrorText(err: unknown, fallback: string): string {
  const error = err as {
    response?: {
      data?: {
        error?: string;
        message?: string;
        code?: string;
        request_id?: string;
      };
    };
    message?: string;
  };
  const body = error?.response?.data;
  const text =
    body?.message ||
    body?.error ||
    body?.code ||
    (err instanceof Error ? err.message : '');
  if (!text) return fallback;
  return body?.request_id
    ? getIntl().formatMessage(
        {
          id: 'request.withRequestId',
          defaultMessage: '{reason}（request_id: {requestId}）',
        },
        { reason: text, requestId: body.request_id },
      )
    : text;
}
