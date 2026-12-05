import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fetchCurrentUser } from './identity';

const api = vi.hoisted(() => ({
  currentUser: vi.fn(),
  getCsrfToken: vi.fn(() => ''),
  setCsrfToken: vi.fn(),
}));

vi.mock('@/services/ant-design-pro/api', () => api);
vi.mock('@umijs/max', () => ({
  request: vi.fn(),
  getIntl: () => ({
    formatMessage: ({ defaultMessage }: any) => defaultMessage,
  }),
}));

describe('fetchCurrentUser', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('normalizes a nested user and stores the CSRF token', async () => {
    api.currentUser.mockResolvedValue({
      user: {
        id: 'u1',
        username: 'admin',
        role: 'platform_admin',
        permissions: ['runtime:read'],
        organization: { id: 'o1', name: 'Org' },
      },
      csrf_token: 'csrf-1',
    });

    const user = await fetchCurrentUser({ skipErrorHandler: true });

    expect(user.username).toBe('admin');
    expect(user.permissions).toEqual(['runtime:read']);
    expect(api.setCsrfToken).toHaveBeenCalledWith('csrf-1');
  });

  it('rejects an HTML or empty response instead of treating it as an empty user', async () => {
    api.currentUser.mockResolvedValue('<html>not the backend</html>');

    await expect(fetchCurrentUser()).rejects.toThrow('当前用户响应无效');
  });

  it('rejects a response without a usable identity', async () => {
    api.currentUser.mockResolvedValue({ user: {} });

    await expect(fetchCurrentUser()).rejects.toThrow(
      '当前用户响应缺少身份信息',
    );
  });
});
