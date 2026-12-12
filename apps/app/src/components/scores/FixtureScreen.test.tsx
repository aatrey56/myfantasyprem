import type { Schemas } from '@myfantasyprem/api-client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react-native';
import { Dimensions } from 'react-native';
import { SafeAreaProvider } from 'react-native-safe-area-context';

import { FixtureScreen } from './FixtureScreen';

const mockPush = jest.fn();
jest.mock('@/api/config', () => ({ API_BASE_URL: 'http://api.test' }));
jest.mock('expo-router', () => ({
  ...jest.requireActual('expo-router'),
  useRouter: () => ({
    push: mockPush,
    replace: jest.fn(),
    navigate: jest.fn(),
    setParams: jest.fn(),
  }),
  useIsFocused: () => true,
}));

const LG = 'lg_01k7m2xq800000000000000001';
const MY_TEAM = 'tm_01k7m2xq800000000000000001';
const RIVAL = 'tm_01k7m2xq800000000000000002';
const FX = 'fx_01k7m2xq800000000000000001';
const MU = 'mu_01k7m2xq800000000000000002';

const PHONE = {
  frame: { x: 0, y: 0, width: 390, height: 844 },
  insets: { top: 47, left: 0, right: 0, bottom: 34 },
};
const meta = {
  dataAsOf: '2026-10-17T10:00:00Z',
  serverTime: '2026-10-17T10:00:00Z',
  stale: false,
};
const NONE = {
  goalsScored: 0,
  assists: 0,
  ownGoals: 0,
  yellowCards: 0,
  redCards: 0,
  saves: 0,
  penaltiesSaved: 0,
  penaltiesMissed: 0,
  bonus: 0,
};
const NOR = { code: 'NOR', name: 'Northgate' };
const SOU = { code: 'SOU', name: 'Southmere' };
const ref = (id: string, name: string, position: Schemas['Position']) => ({
  id,
  displayName: name,
  club: NOR,
  position,
  availability: 'available' as const,
});
const team = (id: string, name: string) => ({ id, name, managerName: name });
const owned = (teamId: string, name: string, mine: boolean) => ({
  leagueId: LG,
  leagueName: 'The Sunday Draft',
  team: team(teamId, name),
  mine,
});

// A forward's 90 minutes, a goal, an assist and 3 bonus: 2 + 4 + 3 + 3 = 12.
const SCORER = {
  player: ref('plr_scorer', 'R. Calder', 'FWD'),
  minutes: 90,
  points: 12,
  bonusProvisional: false,
  stats: { ...NONE, goalsScored: 1, assists: 1, bonus: 3 },
  breakdown: [
    { stat: 'minutes', value: 90, points: 2 },
    { stat: 'goals_scored', value: 1, points: 4 },
    { stat: 'assists', value: 1, points: 3 },
    { stat: 'bonus', value: 3, points: 3 },
  ],
  owners: [owned(RIVAL, 'Rivals FC', false)],
};
// A defender's 62 minutes, a clean sheet and a yellow card: 2 + 4 - 1 = 5.
const MINE = {
  player: ref('plr_mine', 'T. Holt', 'DEF'),
  minutes: 62,
  points: 5,
  bonusProvisional: false,
  stats: { ...NONE, yellowCards: 1 },
  breakdown: [
    { stat: 'minutes', value: 62, points: 2 },
    { stat: 'clean_sheets', value: 1, points: 4 },
    { stat: 'yellow_cards', value: 1, points: -1 },
  ],
  owners: [owned(MY_TEAM, 'My XI', true)],
};
const FREE = {
  player: ref('plr_free', 'J. Free', 'MID'),
  minutes: 0,
  points: 0,
  bonusProvisional: false,
  stats: NONE,
  breakdown: [],
  owners: [],
};
const detail = {
  fixture: {
    fixtureId: FX,
    gameweek: 7,
    kickoffAt: '2026-10-17T14:00:00Z',
    status: 'finished',
    home: NOR,
    away: SOU,
    homeScore: 2,
    awayScore: 0,
    minute: 90,
    period: 'full_time',
  },
  home: { club: NOR, players: [SCORER, MINE, FREE] },
  away: { club: SOU, players: [] },
};
const myLeagues = [{ league: { id: LG, name: 'The Sunday Draft', status: 'in_season' } }];
const side = (id: string) => ({ kind: 'team', team: team(id, id), points: 0 });
const matchups = [
  {
    id: 'mu_01k7m2xq800000000000000001',
    gameweek: 7,
    state: 'final',
    home: side('tm_x'),
    away: side('tm_y'),
  },
  { id: MU, gameweek: 7, state: 'final', home: side(MY_TEAM), away: side(RIVAL) },
];

const realFetch = globalThis.fetch;
let client: QueryClient;
beforeEach(() => {
  mockPush.mockClear();
  jest
    .spyOn(Dimensions, 'get')
    .mockReturnValue({ width: 390, height: 844, scale: 3, fontScale: 1 });
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new Request(input, init).url;
    const data = url.endsWith(`/v1/fixtures/${FX}`)
      ? detail
      : url.endsWith('/v1/me/leagues')
        ? myLeagues
        : url.endsWith(`/v1/leagues/${LG}/gameweeks/7/matchups`)
          ? matchups
          : null;
    return new Response(JSON.stringify(data === null ? {} : { data, meta }), {
      status: data === null ? 404 : 200,
      headers: { 'content-type': 'application/json' },
    });
  }) as typeof fetch;
});
afterEach(() => {
  client.clear();
  globalThis.fetch = realFetch;
  jest.restoreAllMocks();
});

async function renderScreen() {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  await render(
    <SafeAreaProvider initialMetrics={PHONE}>
      <QueryClientProvider client={client}>
        <FixtureScreen fixtureId={FX} />
      </QueryClientProvider>
    </SafeAreaProvider>,
  );
  await screen.findByTestId('fixture-detail');
  // The free agent's league is my first league: wait for the list.
  await waitFor(() => expect(client.getQueryData(['me', 'leagues'])).toBeDefined());
}

const row = (id: string) => within(screen.getByTestId(`fx-player-${id}`));
const longPress = (id: string) => fireEvent(row(id).getByTestId('fx-player-main'), 'longPress');
const menu = () => screen.getByTestId('row-actions', { includeHiddenElements: true });

describe('box-score row long press', () => {
  it("another manager's player: Go to matchup (his matchup) and Trade for him", async () => {
    await renderScreen();
    await longPress('plr_scorer');
    const items = within(menu()).getAllByRole('button', { includeHiddenElements: true });
    const labels = items.map((b) => b.props.accessibilityLabel).filter(Boolean);
    expect(labels).toEqual(expect.arrayContaining(['Go to matchup', 'Trade for R. Calder']));
    expect(labels).not.toContain('Go to my matchup');

    await fireEvent.press(within(menu()).getByTestId('row-action-matchup'));
    await waitFor(() => expect(mockPush).toHaveBeenCalledWith(`/leagues/${LG}/matchup/7/${MU}`));
  });

  it('Trade for opens the composer with him on the other side', async () => {
    await renderScreen();
    await longPress('plr_scorer');
    await fireEvent.press(within(menu()).getByTestId('row-action-trade'));
    expect(mockPush).toHaveBeenCalledWith(
      `/leagues/${LG}/players/trades/new?teamId=${RIVAL}&playerId=plr_scorer`,
    );
  });

  it('my player: only Go to my matchup', async () => {
    await renderScreen();
    await longPress('plr_mine');
    expect(within(menu()).queryByTestId('row-action-trade')).toBeNull();
    expect(within(menu()).queryByTestId('row-action-matchup')).toBeNull();
    await fireEvent.press(within(menu()).getByTestId('row-action-my-matchup'));
    await waitFor(() => expect(mockPush).toHaveBeenCalledWith(`/leagues/${LG}/matchup/7/${MU}`));
  });

  it('a free agent: straight to the Players tab focused on him, no menu', async () => {
    await renderScreen();
    await longPress('plr_free');
    expect(mockPush).toHaveBeenCalledWith(`/leagues/${LG}/players?focus=plr_free`);
    expect(screen.queryByTestId('row-action-matchup', { includeHiddenElements: true })).toBeNull();
  });

  it('VoiceOver reaches the long press as an action', async () => {
    await renderScreen();
    const main = row('plr_scorer').getByTestId('fx-player-main');
    expect(main.props.accessibilityActions).toEqual([{ name: 'longpress', label: 'More actions' }]);
    await fireEvent(main, 'accessibilityAction', { nativeEvent: { actionName: 'longpress' } });
    expect(within(menu()).getByTestId('row-action-trade')).toBeTruthy();
    expect(row('plr_free').getByTestId('fx-player-main').props.accessibilityActions[0].label).toBe(
      'Show in Players',
    );
  });

  it('a tap on the row still opens the card, not the menu', async () => {
    await renderScreen();
    await fireEvent.press(row('plr_scorer').getByTestId('fx-player-main'));
    expect(screen.queryByTestId('row-action-trade', { includeHiddenElements: true })).toBeNull();
    expect(mockPush).not.toHaveBeenCalled();
  });
});

describe('points breakdown pop-up', () => {
  const lines = () =>
    screen
      .getAllByTestId('breakdown-line', { includeHiddenElements: true })
      .map((l) => l.props.accessibilityLabel);

  it("a tap on the points lists that fixture's lines and the total", async () => {
    await renderScreen();
    const points = row('plr_scorer').getByTestId('fx-player-points-button');
    expect(points.props.accessibilityHint).toBe('Show points breakdown');
    expect(points.props.accessibilityLabel).toBe('12 points');
    await fireEvent.press(points);
    const sheet = within(screen.getByTestId('fixture-breakdown', { includeHiddenElements: true }));
    expect(sheet.getByTestId('breakdown-total', { includeHiddenElements: true })).toHaveTextContent(
      '12',
    );
    expect(
      sheet.getByTestId('fixture-breakdown-match', { includeHiddenElements: true }),
    ).toHaveTextContent('NOR v SOU · 2-0');
    expect(lines()).toEqual([
      'Minutes played: 90, 2 points',
      'Goals: 1, 4 points',
      'Assists: 1, 3 points',
      'Bonus: 3, 3 points',
    ]);
  });

  it('shows a deduction as negative', async () => {
    await renderScreen();
    await fireEvent.press(row('plr_mine').getByTestId('fx-player-points-button'));
    expect(lines()).toEqual([
      'Minutes played: 62, 2 points',
      'Clean sheet: 1, 4 points',
      'Yellow card: 1, -1 points',
    ]);
    expect(screen.getByText('-1', { includeHiddenElements: true })).toBeTruthy();
    expect(screen.getByText('+4', { includeHiddenElements: true })).toBeTruthy();
  });

  it('a player who did not play says so', async () => {
    await renderScreen();
    await fireEvent.press(row('plr_free').getByTestId('fx-player-points-button'));
    expect(
      screen.getByTestId('breakdown-blank', { includeHiddenElements: true }),
    ).toHaveTextContent('Did not play.');
  });
});
