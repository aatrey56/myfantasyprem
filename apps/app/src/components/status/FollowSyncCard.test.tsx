import type { Schemas } from '@myfantasyprem/api-client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render, screen } from '@testing-library/react-native';
import type { ReactNode } from 'react';

import { FollowSyncCard } from './FollowSyncCard';

jest.mock('@/api/config', () => ({ API_BASE_URL: 'http://api.test' }));

const LEAGUE = 'lg_01k7m2xq800000000000000001';
let body: Schemas['LeagueSync'];

const realFetch = globalThis.fetch;
beforeAll(() => {
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const { pathname } = new URL(new Request(input, init).url);
    if (pathname !== `/v1/leagues/${LEAGUE}/sync`) throw new Error(`unexpected ${pathname}`);
    const now = new Date().toISOString();
    return new Response(
      JSON.stringify({ data: body, meta: { dataAsOf: now, serverTime: now, stale: false } }),
      { status: 200, headers: { 'content-type': 'application/json' } },
    );
  }) as typeof fetch;
});
afterAll(() => {
  globalThis.fetch = realFetch;
});

const minutes = (n: number) => new Date(Date.now() + n * 60_000).toISOString();
beforeEach(() => {
  body = {
    fplLeagueId: 56789,
    lastSyncedAt: minutes(-12),
    lastAttemptAt: minutes(-12),
    nextSyncAt: minutes(40),
    autoSyncFailures: 0,
    pending: null,
    lastError: null,
    note: null,
    verification: null,
    shadow: null,
  };
});

function renderCard(isCommissioner: boolean) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  return render(<FollowSyncCard leagueId={LEAGUE} isCommissioner={isCommissioner} />, {
    wrapper,
  });
}

describe('FollowSyncCard', () => {
  it('shows when the league last synced from FPL Draft and when the next sync is', async () => {
    await renderCard(false);
    expect(await screen.findByText(/^Last synced from FPL Draft: 1[23]m ago$/)).toBeOnTheScreen();
    // In 40 minutes, give or take the time the test takes.
    expect(screen.getByTestId('fpl-next-sync')).toHaveTextContent(/^Next sync in (39|40)m$/);
    expect(
      screen.getByText(
        'Lineups, waivers and free agents are made in FPL Draft; trades are made here. This league updates from FPL Draft automatically.',
      ),
    ).toBeOnTheScreen();
    expect(screen.queryByTestId('fpl-sync-failure')).toBeNull();
  });

  it('tells the commissioner when automatic syncs keep failing', async () => {
    body = { ...body, autoSyncFailures: 2, lastError: 'FPL Draft did not answer' };
    await renderCard(true);
    expect(await screen.findByTestId('fpl-sync-failure')).toHaveTextContent(
      'Automatic sync failed (2 in a row): FPL Draft did not answer. Retrying automatically.',
    );
  });

  it('keeps the failures from members', async () => {
    body = { ...body, autoSyncFailures: 2, lastError: 'FPL Draft did not answer' };
    await renderCard(false);
    expect(await screen.findByText(/^Last synced from FPL Draft/)).toBeOnTheScreen();
    expect(screen.queryByTestId('fpl-sync-failure')).toBeNull();
  });

  it('has no next-sync line when none is scheduled', async () => {
    body = { ...body, nextSyncAt: null };
    await renderCard(true);
    expect(await screen.findByText(/^Last synced from FPL Draft/)).toBeOnTheScreen();
    expect(screen.queryByTestId('fpl-next-sync')).toBeNull();
  });
});
