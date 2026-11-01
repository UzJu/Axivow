import { request } from '@umijs/max';
import {
  getCsrfToken,
  setCsrfToken,
} from '@/services/ant-design-pro/api';

export type SensitiveRevealResponse = {
  value: string;
  truncated: boolean;
};

/**
 * 读取敏感数据事件中被捕获的原文样本。
 * 服务端要求 dlp:reveal 权限，且每次成功调用都会写入审计。
 */
export async function revealSensitiveOriginal(
  eventId: string,
  field: string,
  category: string,
): Promise<SensitiveRevealResponse> {
  let token = getCsrfToken();
  if (!token) {
    try {
      const resp = await fetch('/api/v1/auth/me', {
        credentials: 'include',
        headers: { Accept: 'application/json' },
      });
      if (resp.ok) {
        const data = (await resp.json()) as { csrf_token?: string };
        if (data.csrf_token) {
          token = data.csrf_token;
          setCsrfToken(token);
        }
      }
    } catch {
      // 未登录时保持空 token，由后端返回 401。
    }
  }
  return request<SensitiveRevealResponse>(
    `/api/v1/sensitive-events/${encodeURIComponent(eventId)}/reveal`,
    {
      method: 'POST',
      data: { field, category },
      headers: token ? { 'X-CSRF-Token': token } : undefined,
    },
  );
}
