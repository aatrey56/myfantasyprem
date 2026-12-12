/**
 * A league that follows FPL Draft (ADR 0018), on the mocks: every screen
 * where a lineup, waiver or free agent move would be made says it is made
 * in FPL Draft and has no move controls, while trades are made here (ADR
 * 0019); Status says when it last synced; the commissioner turns
 * following off in settings, and the controls come back. A league played
 * here shows none of it.
 */
import { fireEvent, screen, within } from '@testing-library/react-native';
import { renderRouter, waitFor } from 'expo-router/testing-library';
import { getResponse } from 'msw';

import { memorySessionStore, tokens, type StoredSession } from '@/auth/session';
import * as data from '@/mocks/data';
import { handlers, resetMocks } from '@/mocks/handlers';

jest.mock('@/api/config', () => ({ API_BASE_URL: 'http://api.test' }));

let mockStore = memorySessionStore();
jest.mock('@/auth/session-store', () => ({
  get platformSessionStore() {
    return mockStore;
  },
}));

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

const realFetch = globalThis.fetch;
beforeAll(() => {
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const response = await getResponse(handlers, new Request(input, init));
    if (!response) throw new Error(`No mock handler for ${String(input)}`);
    return response;
  }) as typeof fetch;
});
afterAll(() => {
  globalThis.fetch = realFetch;
});
beforeEach(() => {
  resetMocks();
  tokens.set(null);
  mockStore = memorySessionStore(SESSION);
});

const FOLLOW = `/leagues/${data.FOLLOW_LEAGUE_ID}`;
const NOTE =
  'Lineups, waivers and free agents are made in FPL Draft; trades are made here. This league updates from FPL Draft automatically.';
const LONG = { timeout: 20_000 };
// Whole screens on the mocks: slow on a busy machine.
jest.setTimeout(90_000);

describe('a league that follows FPL Draft', () => {
  it('Players: the note, every player listed, no sign or claim buttons', async () => {
    await renderRouter('./src/app', { initialUrl: `${FOLLOW}/players` });
    expect(await screen.findByTestId('follow-fpl-note', {}, LONG)).toHaveTextContent(NOTE);
    expect((await screen.findAllByTestId(/^player-plr_/, {}, LONG)).length).toBeGreaterThan(5);
    expect(screen.queryAllByTestId(/^move-plr_/)).toHaveLength(0);
  });

  it('Trades: made here (ADR 0019), with the Trade button and the builder', async () => {
    await renderRouter('./src/app', { initialUrl: `${FOLLOW}/players/trades` });
    expect(await screen.findByTestId('trades-in-app-note', {}, LONG)).toHaveTextContent(
      /^Trades made here change rosters in this app only/,
    );
    expect(screen.queryByTestId('follow-fpl-note')).toBeNull();
    expect(screen.getByTestId('new-trade')).toBeOnTheScreen();
    await renderRouter('./src/app', { initialUrl: `${FOLLOW}/players/trades/new` });
    expect(await screen.findByTestId('trade-teams', {}, LONG)).toBeOnTheScreen();
    expect(screen.queryByTestId('trade-follows-fpl')).toBeNull();
  });

  it('Team: the note over a lineup that cannot be edited', async () => {
    await renderRouter('./src/app', { initialUrl: `${FOLLOW}/team` });
    expect(await screen.findByTestId('follow-fpl-note', {}, LONG)).toHaveTextContent(NOTE);
    expect(await screen.findByTestId('lineup-open', {}, LONG)).toBeOnTheScreen();
    expect(screen.queryByTestId('swap-hint')).toBeNull();
  });

  it('Status: when it last synced from FPL Draft and when the next sync is', async () => {
    await renderRouter('./src/app', { initialUrl: FOLLOW });
    expect(await screen.findByText(/^Last synced from FPL Draft: 1[23]m ago$/, {}, LONG));
    expect(screen.getByTestId('fpl-next-sync')).toHaveTextContent(/^Next sync in \d+m$/);
    expect(screen.queryByTestId('fpl-sync-failure')).toBeNull();
  });

  it('Settings: the commissioner stops following, and the settings open up', async () => {
    await renderRouter('./src/app', { initialUrl: `${FOLLOW}/settings` });
    const toggle = await screen.findByTestId('follow-fpl-switch', {}, LONG);
    expect(toggle.props.value).toBe(true);
    expect(screen.getByTestId('trade-review-fpl')).toHaveTextContent('Set in FPL Draft');
    expect(screen.queryByTestId('trades-in-app-setting')).toBeNull();
    expect(screen.getByTestId('settings-name-fpl')).toHaveTextContent('Set in FPL Draft');
    expect(screen.getByTestId('waiver-order-fpl')).toHaveTextContent('Set in FPL Draft');
    expect(screen.queryByTestId('trade-review')).toBeNull();
    expect(screen.queryByTestId('settings-name')).toBeNull();
    expect(screen.queryByTestId('save-settings')).toBeNull();

    await fireEvent(toggle, 'valueChange', false);
    const dialog = screen.getByTestId('follow-fpl-confirm');
    expect(dialog).toHaveTextContent(/automatic syncs stop/);
    await fireEvent.press(within(dialog).getByTestId('confirm-ok'));

    expect(await screen.findByTestId('trade-review', {}, LONG)).toBeOnTheScreen();
    expect(screen.getByTestId('follow-fpl-switch').props.value).toBe(false);
    expect(screen.getByTestId('settings-name')).toBeOnTheScreen();
    expect(screen.getByTestId('save-settings')).toBeOnTheScreen();
    expect(
      await screen.findByText(
        'Changed the league to stop following FPL Draft (moves are made here).',
        {},
        LONG,
      ),
    ).toBeOnTheScreen();
  });
});

describe('an imported league played here', () => {
  it('has no note and keeps its move buttons', async () => {
    await renderRouter('./src/app', { initialUrl: `/leagues/${data.IMPORTED_LEAGUE_ID}/players` });
    await waitFor(
      () => expect(screen.getAllByTestId(/^move-plr_/).length).toBeGreaterThan(0),
      LONG,
    );
    expect(screen.queryByTestId('follow-fpl-note')).toBeNull();
  });
});
