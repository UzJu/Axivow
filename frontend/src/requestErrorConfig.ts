import type { RequestConfig } from '@umijs/max';
import { getIntl, history } from '@umijs/max';
import { message } from 'antd';

const loginPath = '/user/login';
const changePasswordPath = '/user/force-change-password';

/**
 * 认证失效时统一回到登录页。不能只依赖路由切换：页面内发起的请求
 * （刷新、轮询、SSE 重连）返回 401 或认证类 403 时，也必须立即离开受保护页面。
 */
function redirectToLogin() {
  const { pathname, search, hash } = history.location;
  // 目录路由经反向代理补斜杠（/user/login/），归一化后再比较，避免登录页自跳转循环。
  const normalized = pathname.replace(/\/+$/, '') || '/';
  if (normalized === loginPath || normalized === changePasswordPath) return;
  history.replace(
    `${loginPath}?redirect=${encodeURIComponent(pathname + search + hash)}`,
  );
}

/**
 * 提取统一错误提示文本。后端存在两种错误体：
 * - 控制面：{code, message, request_id}
 * - 网关数据面：{error} / {error:{message,code}}
 * 优先展示可读原因，并附带 request_id 便于排查。
 */
export function buildErrorMessage(error: any): string {
  const body = error?.response?.data;
  const nested = body?.error;
  const nestedText =
    typeof nested === 'string' ? nested : nested?.message || nested?.code;
  const reason: string =
    body?.message ||
    nestedText ||
    body?.code ||
    error?.message ||
    getIntl().formatMessage({
      id: 'request.failed',
      defaultMessage: '请求失败',
    });
  const requestId: string | undefined =
    body?.request_id ||
    error?.response?.headers?.['x-request-id'] ||
    error?.response?.headers?.['x-axivow-request-id'];
  if (requestId && !reason.includes(requestId)) {
    return getIntl().formatMessage(
      {
        id: 'request.withRequestId',
        defaultMessage: '{reason}（request_id: {requestId}）',
      },
      { reason, requestId },
    );
  }
  return reason;
}

/**
 * AbortSignal 取消的请求（查询切换、组件卸载、行内刷新）不是用户可见错误。
 * Umi request 仍会把 axios 的取消异常交给 errorHandler，这里统一静默忽略，
 * 避免把内部的 "canceled" 暴露成错误提示。
 */
function isCanceledRequest(error: any): boolean {
  return (
    error?.code === 'ERR_CANCELED' ||
    error?.name === 'CanceledError' ||
    error?.name === 'AbortError' ||
    error?.message === 'canceled'
  );
}

/**
 * Axivow 请求错误处理。后端使用 HTTP 状态码表达错误，响应体为
 * {code, message, request_id} 或网关的 {error}。axios 默认对非 2xx 抛错，这里统一处理：
 * 401 / unauthenticated 回登录页；password_change_required 回改密页；
 * invalid_csrf 视为会话失效；其余权限错误保留在页面并提示。
 */
export const errorConfig: RequestConfig = {
  errorConfig: {
    errorThrower: () => {
      // 后端不使用 success 字段，2xx 即成功；错误由 axios 状态码抛错处理。
    },
    errorHandler: (error: any, opts: any) => {
      if (opts?.skipErrorHandler) throw error;
      if (isCanceledRequest(error)) return;
      const status = error?.response?.status;
      const body = error?.response?.data;
      const nested = body?.error;
      const code = body?.code ?? (typeof nested === 'object' ? nested?.code : undefined);
      if (status === 401 || code === 'unauthenticated') {
        redirectToLogin();
        return;
      }
      if (status === 403) {
        if (code === 'password_change_required') {
          history.replace(changePasswordPath);
          return;
        }
        if (code === 'invalid_csrf') {
          redirectToLogin();
          return;
        }
      }
      message.error(buildErrorMessage(error));
    },
  },
};
