import type { RequestConfig } from '@umijs/max';
import { message } from 'antd';

/**
 * Axivow 请求错误处理。后端使用 HTTP 状态码表达错误，响应体为
 * {code, message, request_id}。axios 默认对非 2xx 抛错，这里统一把 message
 * 提示给用户；401 交由 getInitialState / onPageChange 重定向登录。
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
      if (status === 401) {
        // 未登录：静默，由 getInitialState / onPageChange 重定向。
        return;
      }
      const msg = body?.message || error?.message || '请求失败';
      message.error(msg);
    },
  },
};
