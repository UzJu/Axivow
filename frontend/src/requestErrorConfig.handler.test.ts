import { beforeEach, describe, expect, it, vi } from 'vitest';

const messageError = vi.hoisted(() => vi.fn());

vi.mock('antd', () => ({ message: { error: messageError } }));
vi.mock('@umijs/max', () => ({
  getIntl: () => ({ formatMessage: () => '请求失败' }),
  history: {
    location: { pathname: '/', search: '', hash: '' },
    replace: vi.fn(),
  },
}));

import { errorConfig } from './requestErrorConfig';

const handler = errorConfig.errorConfig?.errorHandler as (
  error: unknown,
  opts: unknown,
) => void;

beforeEach(() => {
  messageError.mockClear();
});

describe('requestErrorConfig.errorHandler', () => {
  it('ignores requests canceled by AbortSignal instead of showing an error', () => {
    handler(
      { code: 'ERR_CANCELED', name: 'CanceledError', message: 'canceled' },
      {},
    );

    expect(messageError).not.toHaveBeenCalled();
  });

  it('still surfaces real request errors', () => {
    handler(
      {
        message: 'Request failed',
        response: { status: 500, data: { message: '后端内部错误' } },
      },
      {},
    );

    expect(messageError).toHaveBeenCalledWith('后端内部错误');
  });
});
