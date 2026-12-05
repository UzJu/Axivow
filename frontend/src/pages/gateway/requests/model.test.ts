import { describe, expect, it } from 'vitest';
import {
  belongsToRequest,
  buildQueryString,
  describeRawLogFailure,
  matchHttpStatus,
  parseSearchParams,
  recordKind,
} from './model';

describe('gateway request record model', () => {
  it('classifies the three audit shapes by server ID and action', () => {
    expect(
      recordKind({
        event_id: 'req-1',
        request_id: 'req-1',
        occurred_at: '2026-12-05T00:00:00Z',
      }),
    ).toBe('request');
    expect(
      recordKind({
        event_id: 'trace-content:req-1:abc',
        request_id: 'req-1',
        occurred_at: '2026-12-05T00:00:00Z',
        action: 'trace_content_read',
      }),
    ).toBe('body_read');
    expect(
      recordKind({
        event_id: 'reqlog:req-1:abc',
        request_id: 'req-1',
        occurred_at: '2026-12-05T00:00:00Z',
        action: 'request_log_read',
      }),
    ).toBe('body_read');
    expect(
      recordKind({
        event_id: 'gateway.key.create:key-1:abc',
        occurred_at: '2026-12-05T00:00:00Z',
        action: 'gateway.key.create',
      }),
    ).toBe('management');
  });

  it('keeps a request a request even without model, status or body fields', () => {
    expect(
      recordKind({
        event_id: 'req-2',
        request_id: 'req-2',
        occurred_at: '2026-12-05T00:00:00Z',
      }),
    ).toBe('request');
  });

  it('matches exact and family HTTP status filters', () => {
    const row = {
      event_id: 'req-3',
      occurred_at: '2026-12-05T00:00:00Z',
      http_status: 504,
    };
    expect(matchHttpStatus(row, '')).toBe(true);
    expect(matchHttpStatus(row, '504')).toBe(true);
    expect(matchHttpStatus(row, '5xx')).toBe(true);
    expect(matchHttpStatus(row, '200')).toBe(false);
    expect(matchHttpStatus(row, '2xx')).toBe(false);
  });

  it('parses and serializes list query state from the URL', () => {
    const parsed = parseSearchParams(
      new URLSearchParams(
        'q=key-1&scope=key&decision=alert&kind=all&status=504&page=2&size=100',
      ),
    );
    expect(parsed.input).toMatchObject({
      search: 'key-1',
      scope: 'key',
      decision: 'alert',
      kind: 'all',
      status: '504',
    });
    expect(parsed.page).toBe(2);
    expect(parsed.pageSize).toBe(100);

    expect(buildQueryString(parsed.input, parsed.page, parsed.pageSize)).toBe(
      '?q=key-1&scope=key&decision=alert&status=504&kind=all&page=2&size=100',
    );
  });

  it('uses request, 24h and 50 as the default view', () => {
    const parsed = parseSearchParams(new URLSearchParams());
    expect(parsed.input.kind).toBe('request');
    expect(parsed.input.rangeKey).toBe('24h');
    expect(parsed.pageSize).toBe(50);
    expect(buildQueryString(parsed.input, 1, 50)).toBe('');
  });

  it('keeps the route filter in the URL alongside the search', () => {
    const parsed = parseSearchParams(
      new URLSearchParams('route_id=rt_abc&route_label=deepseek&q=app-a'),
    );
    expect(parsed.input).toMatchObject({
      routeId: 'rt_abc',
      routeLabel: 'deepseek',
      search: 'app-a',
    });
    expect(buildQueryString(parsed.input, 1, 50)).toBe(
      '?q=app-a&route_id=rt_abc&route_label=deepseek',
    );
  });

  it('associates related events only by the authoritative Request ID', () => {
    expect(
      belongsToRequest(
        {
          event_id: 'trace-content:req-1:abc',
          request_id: 'req-1',
          occurred_at: '2026-12-05T00:00:00Z',
        },
        'req-1',
      ),
    ).toBe(true);
    expect(
      belongsToRequest(
        {
          event_id: 'req-other',
          request_id: 'req-other',
          occurred_at: '2026-12-05T00:00:00Z',
        },
        'req-1',
      ),
    ).toBe(false);
  });

  it('maps body read errors to explicit states', () => {
    expect(
      describeRawLogFailure({
        response: { status: 404, data: { error: 'request_log_not_found' } },
      }).kind,
    ).toBe('missing');
    expect(
      describeRawLogFailure({
        response: { status: 404, data: { error: 'request_log_expired' } },
      }).kind,
    ).toBe('expired');
    expect(
      describeRawLogFailure({
        response: { status: 404, data: { error: 'request_log_not_captured' } },
      }).kind,
    ).toBe('not_captured');
    expect(describeRawLogFailure({ response: { status: 403 } }).kind).toBe(
      'forbidden',
    );
    expect(
      describeRawLogFailure({
        response: { status: 503, data: { error: 'request_log_disabled' } },
      }).kind,
    ).toBe('disabled');
    expect(describeRawLogFailure({ response: { status: 500 } }).kind).toBe(
      'failed',
    );
  });
});
