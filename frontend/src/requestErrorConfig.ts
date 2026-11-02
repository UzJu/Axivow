import type { RequestConfig } from '@umijs/max';
import { history } from '@umijs/max';
import { message } from 'antd';

const loginPath = '/user/login';
const changePasswordPath = '/user/force-change-password';

/**
 * 认证失效时统一回到登录页。不能只依赖路由切换：页面内发起的请求
 * （刷新、轮询、SSE 重连）返回 401 或认证类 403 时，也必须立即离开受保护页面。
 */
function redirectToLogin() {
  const { pathname, search, hash } = history.location;
  if (pathname === loginPath || pathname === changePasswordPath) return;
  history.replace(
    `${loginPath}?redirect=${encodeURIComponent(pathname + search + hash)}`,
  );
}

/**
 * Axivow 请求错误处理。后端使用 HTTP 状态码表达错误，响应体为
 * {code, message, request_id}。axios 默认对非 2xx 抛错，这里统一处理：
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
      const status = error?.response?.status;
      const body = error?.response?.data;
      if (status === 401 || body?.code === 'unauthenticated') {
        redirectToLogin();
        return;
      }
      if (status === 403) {
        if (body?.code === 'password_change_required') {
          history.replace(changePasswordPath);
          return;
        }
        if (body?.code === 'invalid_csrf') {
          redirectToLogin();
          return;
        }
      }
      const msg = body?.message || error?.message || '请求失败';
      message.error(msg);
    },
  },
};
