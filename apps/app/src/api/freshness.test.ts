import { ApiError, type Meta } from '@myfantasyprem/api-client';

import { computeFreshness, type FreshnessQuery } from './freshness';

const NOW = Date.parse('2026-12-11T12:00:00Z');

function meta(over: Partial<Meta> = {}): Meta {
  return {
    serverTime: '2026-12-11T11:00:00Z',
    dataAsOf: '2026-12-11T10:59:00Z',
    staleAt: '2026-12-11T11:30:00Z',
    ...over,
  } as Meta;
}

function query(over: Partial<FreshnessQuery> = {}): FreshnessQuery {
  return {
    data: { meta: meta() },
    dataUpdatedAt: NOW - 60_000,
    errorUpdatedAt: 0,
    isRefetchError: false,
    ...over,
  };
}

describe('computeFreshness', () => {
  it('flags data past staleAt', () => {
    const f = computeFreshness(query({ dataUpdatedAt: NOW - 3_600_000 }), NOW, true);
    expect(f.kind).toBe('upstreamStale');
  });

  it('never judges placeholder data', () => {
    const f = computeFreshness(query({ isPlaceholderData: true, dataUpdatedAt: 0 }), NOW, true);
    expect(f).toEqual({ kind: 'fresh' });
  });

  it('treats dataUpdatedAt 0 as fresh, never since 0', () => {
    expect(computeFreshness(query({ dataUpdatedAt: 0 }), NOW, true)).toEqual({ kind: 'fresh' });
    expect(
      computeFreshness(
        query({ dataUpdatedAt: 0, data: { meta: meta({ stale: true }) } }),
        NOW,
        true,
      ),
    ).toEqual({ kind: 'fresh' });
  });

  it('still reports offline for placeholder data', () => {
    expect(
      computeFreshness(query({ isPlaceholderData: true, dataUpdatedAt: 0 }), NOW, false).kind,
    ).toBe('offline');
  });
});

describe('a failed refetch', () => {
  it('is a server error for a 5xx, unreachable otherwise', () => {
    const at = NOW - 60_000;
    expect(
      computeFreshness(query({ isRefetchError: true, error: new ApiError(500) }), NOW, true),
    ).toEqual({ kind: 'serverError', lastUpdatedAt: at });
    expect(
      computeFreshness(query({ isRefetchError: true, error: new TypeError('fetch') }), NOW, true),
    ).toEqual({ kind: 'serverUnreachable', lastUpdatedAt: at });
    expect(
      computeFreshness(query({ isRefetchError: true, error: new ApiError(404) }), NOW, true).kind,
    ).toBe('serverUnreachable');
  });
});
