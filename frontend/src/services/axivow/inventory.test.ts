import { beforeEach, describe, expect, it, vi } from 'vitest';
import { request } from '@umijs/max';
import { deleteEndpoint } from './inventory';

const headers = { 'X-CSRF-Token': 'csrf-test' };

vi.mock('@/services/axivow/mutations', () => ({
  mutationHeaders: vi.fn(async () => headers),
}));

vi.mock('@umijs/max', () => ({ request: vi.fn() }));

describe('endpoint delete API client', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('sends the audit reason with the CSRF header', async () => {
    vi.mocked(request).mockResolvedValue(undefined);

    await deleteEndpoint('ep-1', '测试机下线');

    expect(request).toHaveBeenCalledWith('/api/v1/endpoints/ep-1', {
      method: 'DELETE',
      data: { reason: '测试机下线' },
      headers,
    });
  });

  it('sends an empty body when no reason is given', async () => {
    vi.mocked(request).mockResolvedValue(undefined);

    await deleteEndpoint('ep-1');

    expect(request).toHaveBeenCalledWith('/api/v1/endpoints/ep-1', {
      method: 'DELETE',
      data: {},
      headers,
    });
  });
});
