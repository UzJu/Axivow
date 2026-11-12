import { describe, expect, it } from 'vitest';
import { buildErrorMessage } from './requestErrorConfig';

describe('buildErrorMessage', () => {
  it('shows the control-plane reason together with request_id', () => {
    expect(
      buildErrorMessage({
        response: {
          data: {
            code: 'invalid_request',
            message: '请求体不合法',
            request_id: 'req-123',
          },
        },
      }),
    ).toBe('请求体不合法（request_id: req-123）');
  });

  it('handles the gateway {error} body', () => {
    expect(
      buildErrorMessage({
        response: { data: { error: 'publish_failed' } },
      }),
    ).toBe('publish_failed');
  });

  it('handles nested gateway {error:{message,code}} bodies', () => {
    expect(
      buildErrorMessage({
        response: {
          data: { error: { message: 'invalid_api_key', code: 'invalid_api_key' } },
        },
      }),
    ).toBe('invalid_api_key');
  });

  it('falls back to the x-request-id header and plain errors', () => {
    expect(
      buildErrorMessage({
        response: {
          status: 500,
          data: { code: 'internal_error' },
          headers: { 'x-request-id': 'hdr-1' },
        },
      }),
    ).toBe('internal_error（request_id: hdr-1）');
    expect(buildErrorMessage(new Error('network down'))).toBe('network down');
    expect(buildErrorMessage(undefined)).toBe('请求失败');
  });
});
