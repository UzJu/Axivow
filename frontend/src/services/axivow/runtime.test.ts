import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { openSessionStream } from './runtime';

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
