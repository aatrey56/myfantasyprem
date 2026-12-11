import type { Schemas } from '@myfantasyprem/api-client';
import { render, screen, within } from '@testing-library/react-native';

import { MatchupList, nameMinHeight } from './MatchupList';
import { MAX_FONT_SCALE } from '../AppText';
import type { TeamRecord } from '@/lib/matchup';
import { darkColors, lineHeights } from '@/theme';

jest.mock('expo-router', () => ({
  ...jest.requireActual('expo-router'),
  useRouter: () => ({ push: jest.fn(), replace: jest.fn(), navigate: jest.fn() }),
}));

describe('nameMinHeight (two lines of team name on a matchup card)', () => {
  it('is two body lines at the default text size', () => {
    expect(nameMinHeight(1)).toBe(lineHeights.body * 2);
  });

  it('grows with the system text size, up to the body cap', () => {
    expect(nameMinHeight(1.2)).toBe(Math.ceil(lineHeights.body * 1.2) * 2);
    expect(nameMinHeight(3)).toBe(Math.ceil(lineHeights.body * MAX_FONT_SCALE.body) * 2);
  });

  it('never shrinks below the default, and ignores a bad scale', () => {
    expect(nameMinHeight(0.8)).toBe(lineHeights.body * 2);
    expect(nameMinHeight(Number.NaN)).toBe(lineHeights.body * 2);
  });
});

describe('compact MatchupList (the Match tab)', () => {
  const ref = (id: string, name: string) => ({ id, name, managerName: name });
  const records = new Map<string, TeamRecord>([
    ['tm_a', { record: '3-0-3', streak: { result: 'L', count: 2 }, rank: 6 }],
    ['tm_b', { record: '2-1-3', streak: { result: 'W', count: 1 }, rank: 7 }],
    ['tm_c', { record: '4-0-2', streak: null, rank: 1 }],
    ['tm_d', { record: '0-0-0', streak: { result: 'X', count: 1 }, rank: 9 }],
  ]);
  const live: Schemas['MatchupSummary'] = {
    id: 'mu_1',
    gameweek: 7,
    state: 'live',
    home: { kind: 'team', team: ref('tm_b', 'Park The Bus FC'), points: 23 },
    away: { kind: 'team', team: ref('tm_a', 'Sunday League Heroes'), points: 12 },
  };
  const final: Schemas['MatchupSummary'] = {
    id: 'mu_2',
    gameweek: 7,
    state: 'final',
    home: { kind: 'team', team: ref('tm_c', 'Clean Sheet Society'), points: 50 },
    away: { kind: 'average', points: 41, basis: 'floor_mean_all_teams' },
  };
  const odd = {
    id: 'mu_3',
    gameweek: 7,
    state: 'half_time',
    home: { kind: 'team', team: ref('tm_d', 'Odd FC'), points: 3 },
    away: { kind: 'team', team: ref('tm_c', 'Clean Sheet Society'), points: 4 },
  } as unknown as Schemas['MatchupSummary'];
  const upcoming: Schemas['ScheduledMatchup'] = {
    id: 'mu_4',
    gameweek: 8,
    home: { kind: 'team', team: ref('tm_a', 'Sunday League Heroes') },
    away: { kind: 'team', team: ref('tm_c', 'Clean Sheet Society') },
  };
  const card = (id: string) => screen.getByTestId(`matchup-row-${id}`);

  it('a line per team: rank, name, record with the run, score; mine on top', async () => {
    await render(
      <MatchupList
        leagueId="lg_1"
        matchups={[live]}
        myTeamId="tm_a"
        records={records}
        onSelect={() => {}}
        compact
      />,
    );
    const c = card('mu_1');
    // Mine (the away side) on the first line.
    expect(within(c).getAllByTestId('matchup-rank-left')[0]).toHaveTextContent('#6');
    expect(within(c).getByTestId('matchup-name-left')).toHaveTextContent('Sunday League Heroes');
    expect(within(c).getByTestId('matchup-record-left')).toHaveTextContent('3-0-3 ▼2L');
    expect(within(c).getByTestId('matchup-points-mu_1-left')).toHaveTextContent('12');
    expect(within(c).getByTestId('matchup-rank-right')).toHaveTextContent('#7');
    expect(within(c).getByTestId('matchup-record-right')).toHaveTextContent('2-1-3 ▲1W');
    expect(within(c).getByTestId('matchup-points-mu_1-right')).toHaveTextContent('23');
    expect(within(c).getByTestId('matchup-state-mu_1')).toHaveTextContent('Live');
    // No hero bars, emblem or avatars.
    expect(within(c).queryByText('VS')).toBeNull();
    expect(within(c).queryByTestId('avatar-left')).toBeNull();
    expect(c.props.accessibilityLabel).toBe(
      'Sunday League Heroes, position 6, record 3-0-3, lost 2 in a row, 12 points; versus Park The Bus FC, position 7, record 2-1-3, won 1 in a row, 23 points. Live. Your matchup',
    );
  });

  it('mine has an accent edge, the open one an accent border', async () => {
    await render(
      <MatchupList
        leagueId="lg_1"
        matchups={[live, final]}
        myTeamId="tm_a"
        selectedId="mu_2"
        records={records}
        onSelect={() => {}}
        compact
      />,
    );
    const accent = darkColors.accent;
    expect(card('mu_1')).toHaveStyle({ borderLeftWidth: 4, borderLeftColor: accent });
    expect(card('mu_1')).toHaveStyle({ borderColor: darkColors.border });
    expect(card('mu_2')).toHaveStyle({ borderColor: accent, borderLeftWidth: 1 });
    expect(card('mu_2').props.accessibilityState).toMatchObject({ selected: true });
    expect(card('mu_1').props.accessibilityState).toMatchObject({ selected: false });
    expect(card('mu_2').props['aria-current']).toBe('true');
    expect(card('mu_1').props['aria-current']).toBeUndefined();
  });

  it('final against the league average; an unknown state and run render neutrally', async () => {
    await render(<MatchupList leagueId="lg_1" matchups={[final, odd]} records={records} compact />);
    const f = card('mu_2');
    expect(within(f).getByTestId('matchup-state-mu_2')).toHaveTextContent('Final');
    expect(within(f).getByTestId('matchup-record-left')).toHaveTextContent('4-0-2');
    expect(within(f).getByTestId('matchup-name-right')).toHaveTextContent('League average');
    expect(within(f).getByTestId('matchup-points-mu_2-right')).toHaveTextContent('41');
    const o = card('mu_3');
    expect(within(o).getByTestId('matchup-state-mu_3')).toHaveTextContent('Scores');
    expect(within(o).getByTestId('matchup-record-left')).toHaveTextContent('0-0-0 1X');
  });

  it('a scheduled pairing shows vs and no scores', async () => {
    await render(<MatchupList leagueId="lg_1" matchups={[upcoming]} records={records} compact />);
    const c = card('mu_4');
    expect(within(c).getByTestId('matchup-state-mu_4')).toHaveTextContent('vs');
    expect(within(c).getByTestId('matchup-points-mu_4-left')).toHaveTextContent('');
    expect(within(c).getByTestId('matchup-record-right')).toHaveTextContent('4-0-2');
  });
});
