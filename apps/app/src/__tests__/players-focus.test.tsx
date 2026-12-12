/**
 * The Players tab's ?focus= (a free agent long-pressed on SCORES) against
 * the MSW handlers: a second focus on the same player clears the filters
 * again, a failed page or a missing player ends the search with a notice
 * and his card, and the user changing the list drops a pending focus.
 */
import AsyncStorage from '@react-native-async-storage/async-storage';
import type { QueryClient } from '@tanstack/react-query';
import { act, fireEvent, screen } from '@testing-library/react-native';
import { router } from 'expo-router';
import { renderRouter, waitFor } from 'expo-router/testing-library';
import { getResponse } from 'msw';

import { memorySessionStore, tokens, type StoredSession } from '@/auth/session';
import * as data from '@/mocks/data';
import { handlers, resetMocks } from '@/mocks/handlers';

jest.mock('@/api/config', () => ({ API_BASE_URL: 'http://api.test' }));

// jest.setup.js gives FlashList a 20000px window so most lists draw every
// row. Here that window is never full: the Players list would page through
// the whole player pool, re-rendering every row for each page, before (and
// while) a test gets to what it checks. A phone-sized window pages only when
// asked, as on a device.
jest.mock('@shopify/flash-list/dist/recyclerview/utils/measureLayout', () => {
  const actual = jest.requireActual('@shopify/flash-list/dist/recyclerview/utils/measureLayout');
  const box = (width: number, height: number) => jest.fn(() => ({ x: 0, y: 0, width, height }));
  return {
    ...actual,
    measureParentSize: box(400, 900),
    measureFirstChildLayout: box(400, 900),
    measureItemLayout: box(400, 60),
  };
});

let mockStore = memorySessionStore();
jest.mock('@/auth/session-store', () => ({
  get platformSessionStore() {
    return mockStore;
  },
}));

let mockClient: QueryClient | null = null;
jest.mock('@/api/query-client', () => {
  const actual = jest.requireActual('@/api/query-client');
  return {
    ...actual,
    createQueryClient: () => {
      mockClient = actual.createQueryClient();
      return mockClient;
    },
  };
});

const SESSION: StoredSession = {
  accessToken: 'mock-access-token',
  refreshToken: 'mock-refresh-token-0001',
  expiresAt: '2099-01-01T00:00:00Z',
  refreshExpiresAt: '2099-01-01T00:00:00Z',
  user: {
    id: data.DEMO_USER_ID,
    displayName: data.DEMO_USER_NAME,
    email: 'sam@example.com',
    avatarColor: '#2f6fed',
    authProviders: ['email'],
    createdAt: '2026-07-01T09:00:00Z',
  },
};

const PLAYERS = `/leagues/${data.LEAGUE_ID}/players`;
// A free agent in the Sunday league (Available lists him) and a player on
// another manager's team (it never does).
// The best of them, so his row is near the top (the test window draws few rows).
const FREE = data.PLAYERS.filter((p) => !data.ownerOf(p.id) && p.availability === 'available').sort(
  (a, b) => b.quality - a.quality,
)[0]!.id;
const OWNED = data.PLAYERS.find((p) => {
  const o = data.ownerOf(p.id);
  return o && o.id !== data.TEAMS[0]!.id;
})!.id;
const MISSING = 'Not in the Available list. Showing the player card.';

/** Every players list request with a cursor (a further page), in order. */
const pageRequests: URLSearchParams[] = [];
/** When set, a further page is held until this resolves. */
let hold: Promise<void> | null = null;
/** When set, a further page answers 400 (not retried). */
let failPages = false;

const realFetch = globalThis.fetch;
beforeAll(() => {
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const request = new Request(input, init);
    const url = new URL(request.url);
    if (url.pathname.endsWith('/players') && url.searchParams.has('cursor')) {
      pageRequests.push(url.searchParams);
      if (hold) await hold;
      if (failPages) {
        return new Response(JSON.stringify({ title: 'Bad cursor', status: 400 }), {
          status: 400,
          headers: { 'content-type': 'application/problem+json' },
        });
      }
    }
    const response = await getResponse(handlers, request);
    if (!response) throw new Error(`No mock handler for ${request.method} ${request.url}`);
    return response;
  }) as typeof fetch;
});
afterAll(() => {
  globalThis.fetch = realFetch;
});
beforeEach(async () => {
  resetMocks();
  tokens.set(null);
  mockStore = memorySessionStore(SESSION);
  mockClient = null;
  hold = null;
  failPages = false;
  pageRequests.length = 0;
  await AsyncStorage.clear();
});

/** renderRouter runs fake timers: let any follow-up request and render happen. */
const settle = () =>
  act(async () => {
    await jest.advanceTimersByTimeAsync(500);
  });
const title = () => screen.getByTestId('players-scope-title');

describe('the Players tab ?focus=', () => {
  it('focuses the same player again after the user changed the filters', async () => {
    await renderRouter('./src/app', { initialUrl: `${PLAYERS}?focus=${FREE}` });
    expect(await screen.findByTestId('player-focused', {}, { timeout: 10_000 })).toBeTruthy();
    await waitFor(() => expect(screen.queryByTestId('player-focused')).toBeNull(), {
      timeout: 5_000,
    });
    // The user narrows the list to the watchlist: he is not in it.
    await act(async () => fireEvent.press(screen.getByTestId('filter-watchlist')));
    await waitFor(() => expect(title()).toHaveTextContent('Watchlist'));
    // A second long press on SCORES: the filters clear again and he is found.
    await act(async () => router.setParams({ focus: FREE }));
    await waitFor(() => expect(title()).toHaveTextContent('Available'));
    expect(await screen.findByTestId('player-focused', {}, { timeout: 10_000 })).toBeTruthy();
  }, 30_000);

  it('a player Available never lists: a notice and his card', async () => {
    failPages = false;
    await renderRouter('./src/app', { initialUrl: `${PLAYERS}?focus=${OWNED}` });
    expect(await screen.findByText(MISSING, {}, { timeout: 20_000 })).toBeTruthy();
    expect(screen.getByTestId('player-card')).toBeTruthy();
    expect(screen.queryByTestId('player-focused')).toBeNull();
  }, 30_000);

  it('a page failing ends the search after that one request', async () => {
    failPages = true;
    await renderRouter('./src/app', { initialUrl: `${PLAYERS}?focus=${OWNED}` });
    expect(await screen.findByText(MISSING, {}, { timeout: 10_000 })).toBeTruthy();
    // No more pages asked for: the search does not start over.
    await settle();
    expect(pageRequests).toHaveLength(1);
  }, 30_000);

  it('the user changing the list drops a focus still looking for him', async () => {
    let release = () => {};
    hold = new Promise<void>((r) => (release = r));
    // renderRouter's result is a promise that also carries the router getters.
    const r = renderRouter('./src/app', { initialUrl: `${PLAYERS}?focus=${OWNED}` });
    await r;
    await waitFor(() => expect(pageRequests.length).toBeGreaterThan(0), { timeout: 10_000 });
    await act(async () => fireEvent.press(screen.getByTestId('filter-watchlist')));
    await waitFor(() => expect(title()).toHaveTextContent('Watchlist'));
    // The focus is over: ?focus= is dropped.
    await waitFor(() => expect(r.getSearchParams().focus).toBeUndefined());
    release();
    hold = null;
    await settle();
    // Back to Available: the old focus does not pick up again (no paging
    // through for him, no notice).
    const asked = pageRequests.length;
    await act(async () => fireEvent.press(screen.getByTestId('filter-watchlist')));
    await waitFor(() => expect(title()).not.toHaveTextContent('Watchlist'));
    await settle();
    await settle();
    expect(pageRequests).toHaveLength(asked);
    expect(screen.queryByText(MISSING)).toBeNull();
  }, 30_000);
});
