import { request } from '@umijs/max';
import { getCsrfToken, setCsrfToken } from '@/services/ant-design-pro/api';

export async function mutationHeaders() {
  if (!getCsrfToken()) {
    const me = await request<{ csrf_token: string }>('/api/v1/auth/me');
    setCsrfToken(me.csrf_token);
  }
  return { 'X-CSRF-Token': getCsrfToken() ?? '' };
}
