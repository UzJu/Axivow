import { afterEach, describe, expect, it, vi } from 'vitest';
import { randomUUID } from './uuid';

const uuidV4 =
  /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

describe('randomUUID', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('uses crypto.randomUUID when the browser provides it', () => {
    vi.stubGlobal('crypto', { randomUUID: () => 'native-uuid' });
    expect(randomUUID()).toBe('native-uuid');
  });

  it('falls back to getRandomValues outside a secure context', () => {
    vi.stubGlobal('crypto', {
      getRandomValues: (bytes: Uint8Array) => {
        bytes.fill(0xab);
        return bytes;
      },
    });
    expect(randomUUID()).toMatch(uuidV4);
  });

  it('still produces a UUID v4 without any Web Crypto support', () => {
    vi.stubGlobal('crypto', undefined);
    expect(randomUUID()).toMatch(uuidV4);
  });
});
