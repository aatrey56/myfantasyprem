import type { Schemas } from '@myfantasyprem/api-client';
import { render, screen, within } from '@testing-library/react-native';

import { ordinal, setPieceItems, SetPiecesXg, signedTwo, xgSummary } from './SetPiecesXg';
import { NO_STATS } from '@/mocks/data';

type Gameweek = Schemas['PlayerGameweek'];

const gw = (
  gameweek: number,
  minutes: number,
  stats: Partial<Schemas['PlayerGameStats']>,
): Gameweek => ({
  gameweek,
  points: 0,
  minutes,
  fixtures: [],
  stats: { ...NO_STATS, ...stats },
});

// 180 minutes; xG 0.45 + 0.30 + 0.15 = 0.90, xA 0.10 + 0.25 + 0.05 = 0.40,
// 2 goals. A blank gameweek (no expected stats) adds nothing.
const gameweeks: Gameweek[] = [
  gw(4, 0, {}),
  gw(3, 30, {
    goalsScored: 1,
    expectedGoals: 0.15,
    expectedAssists: 0.05,
    expectedGoalInvolvements: 0.2,
    expectedGoalsConceded: 0.4,
  }),
  gw(2, 60, {
    goalsScored: 0,
    expectedGoals: 0.3,
    expectedAssists: 0.25,
    expectedGoalInvolvements: 0.55,
    expectedGoalsConceded: 0.6,
  }),
  gw(1, 90, {
    goalsScored: 1,
    expectedGoals: 0.45,
    expectedAssists: 0.1,
    expectedGoalInvolvements: 0.55,
    expectedGoalsConceded: 1.1,
  }),
];

const player = (position: Schemas['Position']) =>
  ({ id: 'plr_1', displayName: 'Test', position }) as Schemas['PlayerRef'];

const noPieces = { penalties: null, cornersAndIndirectFreekicks: null, directFreekicks: null };

describe('ordinal', () => {
  it.each([
    [1, '1st'],
    [2, '2nd'],
    [3, '3rd'],
    [4, '4th'],
    [11, '11th'],
    [12, '12th'],
    [13, '13th'],
    [21, '21st'],
    [22, '22nd'],
    [23, '23rd'],
    [101, '101st'],
    [111, '111th'],
  ])('%i -> %s', (n, want) => expect(ordinal(n)).toBe(want));
});

describe('setPieceItems', () => {
  it('is null when the player is on no list', () => {
    expect(setPieceItems(noPieces)).toBeNull();
    expect(setPieceItems(undefined)).toBeNull();
  });
  it('gives every list, a dash where the player is not on it', () => {
    expect(
      setPieceItems({ penalties: 1, cornersAndIndirectFreekicks: 2, directFreekicks: null }),
    ).toEqual([
      { label: 'Penalties', value: '1st' },
      { label: 'Corners', value: '2nd' },
      { label: 'Direct FKs', value: '–' },
    ]);
  });
});

describe('xgSummary', () => {
  it('sums the gameweeks and works out per 90 and goals minus xG', () => {
    const x = xgSummary(gameweeks)!;
    expect(x.minutes).toBe(180);
    expect(x.goals).toBe(2);
    expect(x.xg).toBeCloseTo(0.9, 10);
    expect(x.xa).toBeCloseTo(0.4, 10);
    expect(x.xgi).toBeCloseTo(1.3, 10);
    expect(x.xgc).toBeCloseTo(2.1, 10);
    // 0.90 / 180 * 90 = 0.45; 0.40 / 180 * 90 = 0.20; 2 - 0.90 = 1.10.
    expect(x.xgPer90).toBeCloseTo(0.45, 10);
    expect(x.xaPer90).toBeCloseTo(0.2, 10);
    expect(x.goalsMinusXg).toBeCloseTo(1.1, 10);
  });
  it('is null when no gameweek sent expected goals', () => {
    expect(xgSummary([gw(1, 90, {})])).toBeNull();
    expect(xgSummary([])).toBeNull();
  });
  it('has no per 90 before any minutes', () => {
    const x = xgSummary([gw(1, 0, { expectedGoals: 0, expectedAssists: 0 })])!;
    expect(x.xgPer90).toBeNull();
    expect(x.xaPer90).toBeNull();
  });
});

describe('signedTwo', () => {
  it('signs a delta and leaves zero bare', () => {
    expect(signedTwo(1.1)).toBe('+1.10');
    expect(signedTwo(-0.456)).toBe('−0.46');
    expect(signedTwo(0)).toBe('0.00');
    expect(signedTwo(-0.001)).toBe('0.00');
  });
});

describe('SetPiecesXg', () => {
  it('renders nothing without set pieces or xG', async () => {
    await render(
      <SetPiecesXg
        d={{ player: player('MID'), gameweeks: [gw(1, 90, {})], setPieces: noPieces }}
      />,
    );
    expect(screen.queryByTestId('card-extras')).toBeNull();
  });

  it('shows the set-piece line and the xG tiles', async () => {
    await render(
      <SetPiecesXg
        d={{
          player: player('MID'),
          gameweeks,
          setPieces: { penalties: 1, cornersAndIndirectFreekicks: 2, directFreekicks: null },
        }}
      />,
    );
    const pieces = screen.getByTestId('card-setpieces');
    expect(within(pieces).getByText('Penalties 1st · Corners 2nd · Direct FKs –')).toBeTruthy();
    expect(within(screen.getByTestId('xg-tile-xg')).getByText('0.90')).toBeTruthy();
    expect(within(screen.getByTestId('xg-tile-xg90')).getByText('0.45')).toBeTruthy();
    expect(within(screen.getByTestId('xg-tile-xa90')).getByText('0.20')).toBeTruthy();
    expect(screen.getByTestId('xg-tile-gxg').props.accessibilityLabel).toBe('G−xG: +1.10');
    // xGC is for goalkeepers and defenders.
    expect(screen.queryByTestId('xg-tile-xgc')).toBeNull();
    expect(screen.getByText('FPL/Opta')).toBeTruthy();
  });

  it('hides the set-piece line when all null, and shows xGC for a defender', async () => {
    await render(<SetPiecesXg d={{ player: player('DEF'), gameweeks, setPieces: noPieces }} />);
    expect(screen.queryByTestId('card-setpieces')).toBeNull();
    expect(within(screen.getByTestId('xg-tile-xgc')).getByText('2.10')).toBeTruthy();
  });
});
