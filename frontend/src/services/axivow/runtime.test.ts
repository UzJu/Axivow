import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const api = vi.hoisted(() => ({ request: vi.fn() }));

vi.mock('@umijs/max', () => ({ request: api.request }));

import {
  ALERT_CONVERSATION_PAGE_LIMIT,
  getAlertConversation,
  openSessionStream,
} from './runtime';

class FakeEventSource {
  static instances: FakeEventSource[] = [];
  url: string;
  closed = false;
  listeners = new Map<string, Array<() => void>>();

  constructor(url: string) {
    this.url = url;
    FakeEventSource.instances.push(this);
  }

  addEventListener(name: string, callback: () => void) {
    const list = this.listeners.get(name) ?? [];
    list.push(callback);
    this.listeners.set(name, list);
  }

  close() {
    this.closed = true;
  }

  emit(name: string) {
    for (const callback of this.listeners.get(name) ?? []) callback();
  }
}

beforeEach(() => {
  FakeEventSource.instances = [];
  vi.stubGlobal('EventSource', FakeEventSource);
  vi.clearAllMocks();
  api.request.mockResolvedValue({ items: [] });
});

afterEach(() => {
  vi.unstubAllGlobals();
});

it('closes on end and reports it once', () => {
  const onEvent = vi.fn();
  const onEnd = vi.fn();
  openSessionStream('s1', onEvent, onEnd);
  const source = FakeEventSource.instances[0];
  expect(source.url).toBe('/api/v1/sessions/s1/stream');

  source.emit('runtime-event');
  expect(onEvent).toHaveBeenCalledTimes(1);

  source.emit('end');
  expect(onEnd).toHaveBeenCalledTimes(1);
  expect(source.closed).toBe(true);
});

it('closes and reports cursor_expired so the caller can fully re-query', () => {
  const onCursorExpired = vi.fn();
  openSessionStream('s1', () => {}, undefined, onCursorExpired);
  const source = FakeEventSource.instances[0];
  source.emit('cursor_expired');
  expect(onCursorExpired).toHaveBeenCalledTimes(1);
  expect(source.closed).toBe(true);
});

it('the returned disposer closes the connection', () => {
  const close = openSessionStream('s1', () => {});
  const source = FakeEventSource.instances[0];
  close();
  expect(source.closed).toBe(true);
});

describe('getAlertConversation', () => {
  it('calls the alert conversation endpoint instead of a session endpoint', async () => {
    await getAlertConversation('alert-1');

    expect(api.request).toHaveBeenCalledTimes(1);
    const [url, options] = api.request.mock.calls[0];
    expect(url).toBe('/api/v1/runtime/alerts/alert-1/conversation');
    expect(options).toEqual({
      method: 'GET',
      params: { cursor: undefined, limit: ALERT_CONVERSATION_PAGE_LIMIT },
    });
  });

  it('forwards the cursor and a bounded limit', async () => {
    await getAlertConversation('alert-1', 'cursor-2', 50);

    const [, options] = api.request.mock.calls[0];
    expect(options).toEqual({
      method: 'GET',
      params: { cursor: 'cursor-2', limit: 50 },
    });
  });
});
