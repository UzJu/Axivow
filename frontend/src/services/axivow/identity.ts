import { getIntl, request } from '@umijs/max';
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
  const payload = (await queryMe(options)) as unknown;
  // 代理/网关异常时可能返回 HTML 或空响应；不能把非用户对象当成“已登录但无权限”，
  // 否则 access 会渲染 403 页而不是回到登录页。
  if (!payload || typeof payload !== 'object' || Array.isArray(payload)) {
    throw new Error(
      getIntl().formatMessage({
        id: 'service.identity.invalidResponse',
        defaultMessage: '当前用户响应无效',
      }),
    );
  }
  const raw = payload as MeResponse;
  const nested = raw.user;
  const user: MeUser =
    nested && typeof nested === 'object' && !Array.isArray(nested)
      ? nested
      : {};
  const permissions = raw.permissions ?? user.permissions;
  const current: CurrentUser = {
    id: user.id ?? raw.id ?? '',
    username: user.username ?? raw.username ?? '',
    display_name: user.display_name ?? raw.display_name ?? '',
    role: user.role ?? raw.role ?? '',
    disabled: user.disabled ?? raw.disabled ?? false,
    must_change_password: raw.must_change_password ?? user.must_change_password ?? false,
    permissions: Array.isArray(permissions)
      ? permissions.filter((item): item is string => typeof item === 'string')
      : [],
    organization: raw.organization ?? user.organization ?? { id: '', name: '' },
    csrf_token: raw.csrf_token ?? user.csrf_token ?? '',
  };
  if (!current.username && !current.id) {
    throw new Error(
      getIntl().formatMessage({
        id: 'service.identity.missingIdentity',
        defaultMessage: '当前用户响应缺少身份信息',
      }),
    );
  }
  if (current.csrf_token) setCsrfToken(current.csrf_token);
  return current;
}

function csrfHeaders() {
  const token = getCsrfToken();
  return token ? { 'X-CSRF-Token': token } : undefined;
}

/**
 * 修改当前账号密码。
 *
 * 强制改密页在整页刷新后进入，内存中的 CSRF token 已丢失；这里先重新
 * 拉取 /auth/me，再用显式 fetch 发送 X-CSRF-Token，避免生成客户端封装
 * 丢掉自定义头后又被后端以 invalid_csrf 拒绝。
 */
export async function changeOwnPassword(
  currentPassword: string,
  newPassword: string,
): Promise<void> {
  await fetchCurrentUser();
  const csrf = getCsrfToken();
  const response = await fetch('/api/v1/auth/change-password', {
    method: 'POST',
    credentials: 'include',
    headers: {
      'Content-Type': 'application/json',
      Accept: 'application/json',
      ...(csrf ? { 'X-CSRF-Token': csrf } : {}),
    },
    body: JSON.stringify({
      current_password: currentPassword,
      new_password: newPassword,
    }),
  });
  if (!response.ok) {
    let message = getIntl().formatMessage(
      {
        id: 'service.identity.changePasswordFailed',
        defaultMessage: '修改密码失败（{status}）',
      },
      { status: response.status },
    );
    try {
      const body = (await response.json()) as { message?: string };
      if (body.message) message = body.message;
    } catch {
      /* 非 JSON 错误体 */
    }
    throw new Error(message);
  }
}

/** 管理端用户列表；Backend 单页上限 200。 */
export async function listAllUsers(limit = 200) {
  return request<List<ManagedUser>>(`/api/v1/users?limit=${limit}`, { method: 'GET' });
}

export type UsersPage = {
  items: ManagedUser[];
  total: number;
  page: number;
  page_size: number;
  summary: { total: number; enabled: number; pending_password: number };
};

/** 管理端用户分页列表：服务端筛选、分页并返回筛选总数与组织统计。 */
export async function listUsersPage(params: {
  page: number;
  pageSize: number;
  query?: string;
  role?: string;
  status?: 'active' | 'disabled';
}) {
  const search = new URLSearchParams({
    page: String(params.page),
    page_size: String(params.pageSize),
  });
  if (params.query?.trim()) search.set('query', params.query.trim());
  if (params.role) search.set('role', params.role);
  if (params.status) search.set('status', params.status);
  return request<UsersPage>(`/api/v1/users?${search.toString()}`, {
    method: 'GET',
  });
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
