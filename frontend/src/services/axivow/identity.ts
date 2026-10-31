import { request } from '@umijs/max';
import { currentUser as queryMe, getCsrfToken, setCsrfToken } from '@/services/ant-design-pro/api';
import type { CurrentUser, List, User } from '@/services/ant-design-pro/api';

/** 用户列表项：Backend 额外返回最近登录时间。 */
export type ManagedUser = User & { last_login_at?: string | null };

export type UserPatch = {
  display_name?: string;
  role?: string;
  disabled?: boolean;
};

type MeUser = {
  id?: string;
  username?: string;
  display_name?: string;
  role?: string;
  disabled?: boolean;
  must_change_password?: boolean;
  permissions?: string[];
  organization?: CurrentUser['organization'];
  csrf_token?: string;
};

type MeResponse = Partial<CurrentUser> & { user?: MeUser };

/**
 * /auth/me 把用户字段嵌套在 user 下，而 CurrentUser 是扁平结构。
 * 在 API 边界统一归一化，避免布局、访问控制读到 undefined。
 */
export async function fetchCurrentUser(options?: { [key: string]: any }): Promise<CurrentUser> {
  const raw = (await queryMe(options)) as unknown as MeResponse;
  const user = raw.user ?? {};
  const current: CurrentUser = {
    id: user.id ?? raw.id ?? '',
    username: user.username ?? raw.username ?? '',
    display_name: user.display_name ?? raw.display_name ?? '',
    role: user.role ?? raw.role ?? '',
    disabled: user.disabled ?? raw.disabled ?? false,
    must_change_password: raw.must_change_password ?? user.must_change_password ?? false,
    permissions: raw.permissions ?? user.permissions ?? [],
    organization: raw.organization ?? user.organization ?? { id: '', name: '' },
    csrf_token: raw.csrf_token ?? user.csrf_token ?? '',
  };
  if (current.csrf_token) setCsrfToken(current.csrf_token);
  return current;
}

function csrfHeaders() {
  const token = getCsrfToken();
  return token ? { 'X-CSRF-Token': token } : undefined;
}

/** 管理端用户列表；Backend 单页上限 200。 */
export async function listAllUsers(limit = 200) {
  return request<List<ManagedUser>>(`/api/v1/users?limit=${limit}`, { method: 'GET' });
}

/** 更新显示名、角色或启用状态 PATCH /api/v1/users/{id} */
export async function updateUser(
  id: string,
  patch: UserPatch,
  options?: { silent?: boolean },
): Promise<ManagedUser> {
  return request<ManagedUser>(`/api/v1/users/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    data: patch,
    headers: csrfHeaders(),
    // 批量操作时由调用方汇总失败数量，避免逐个弹出错误提示。
    skipErrorHandler: options?.silent,
  });
}
