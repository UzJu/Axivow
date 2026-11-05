import { beforeEach, describe, expect, it, vi } from 'vitest';

const api = vi.hoisted(() => ({ request: vi.fn() }));

vi.mock('@umijs/max', () => ({ request: api.request }));

import { getDetectionQualityByArm } from './detection-quality';

beforeEach(() => {
  vi.clearAllMocks();
  api.request.mockResolvedValue({ groups: [] });
});

describe('getDetectionQualityByArm', () => {
  it('sends arm/experiment/product filters', async () => {
    await getDetectionQualityByArm({
      days: 7,
      arm: 'control_no_alert',
      experiment: 'exp-1',
      product: 'claude-code',
    });

    const [url, options] = api.request.mock.calls[0];
    expect(url).toBe('/api/v1/runtime/detection-quality');
    expect(options).toEqual({
      method: 'GET',
      params: {
        days: 7,
        arm: 'control_no_alert',
        experiment: 'exp-1',
        product: 'claude-code',
      },
    });
  });
});
