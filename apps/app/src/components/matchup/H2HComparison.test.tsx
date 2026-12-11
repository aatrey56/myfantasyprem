import type { Schemas } from '@myfantasyprem/api-client';
import { render, screen } from '@testing-library/react-native';

import { H2HComparison } from './H2HComparison';
import type { AnySide } from '@/lib/matchup';
import { teamSeasons } from '@/lib/matchup-compare';
import { darkColors, tint } from '@/theme';

const ref = (id: string, name: string) => ({ id, name, managerName: name });
const side = (id: string, name: string): AnySide => ({
  kind: 'team',
  team: ref(id, name),
  points: 0,
});
const average = { kind: 'average', points: 41, basis: 'floor_mean_all_teams' } as AnySide;

const row = (
  id: string,
  name: string,
  rank: number,
  [w, d, l]: [number, number, number],
  pf: number,
  pa: number,
  form: Schemas['FormResult'][],
): Schemas['StandingRow'] => ({
  rank,
  team: ref(id, name),
  played: w + d + l,
  wins: w,
  draws: d,
  losses: l,
  pointsFor: pf,
  pointsAgainst: pa,
  leaguePoints: w * 3 + d,
  form,
});

const sit = (id: string, accuracy: number | null, points: number[]) => ({
  team: ref(id, id),
  seasonAccuracy: accuracy,
  gameweeks: points.map((p, i) => ({ gameweek: i + 1, points: p, optimalPoints: p, accuracy: 1 })),
});

// Mine: #4, 2-0-1 (L W W), 165 for (55.0) and 120 against (40.0), best 70, 90%.
// Theirs: #1, 2-0-1 (W W L), 150 for (50.0) and 150 against (50.0), best 70, 75%.
const seasons = teamSeasons(
  [
    row('tm_me', 'Mine FC', 4, [2, 0, 1], 165, 120, ['L', 'W', 'W']),
    row('tm_them', 'Theirs FC', 1, [2, 0, 1], 150, 150, ['W', 'W', 'L']),
    row('tm_new', 'New FC', 6, [0, 0, 0], 0, 0, []),
  ],
  [sit('tm_me', 0.9, [70, 50, 45]), sit('tm_them', 0.75, [40, 70, 40])],
);

const schedule: Schemas['ScheduleWeek'][] = [1, 2, 3].map((gw) => ({
  gameweek: gw,
  matchups: [
    {
      id: `mu_${gw}`,
      gameweek: gw,
      home: { kind: 'team', team: ref('tm_me', 'Mine FC') },
      away: { kind: 'team', team: ref(gw === 2 ? 'tm_me2' : 'tm_them', 'x') },
    },
  ],
}));

const highlight = tint(darkColors.win, darkColors.surface);
const marked = (id: string) =>
  expect(screen.getByTestId(id, { includeHiddenElements: true })).toHaveStyle({
    backgroundColor: highlight,
  });
const plain = (id: string) =>
  expect(screen.getByTestId(id, { includeHiddenElements: true })).toHaveStyle({
    backgroundColor: 'transparent',
  });
const label = (key: string) => screen.getByTestId(`compare-row-${key}`).props.accessibilityLabel;

describe('H2HComparison', () => {
  it('marks the better side of each row, neither on a tie', async () => {
    await render(
      <H2HComparison
        left={side('tm_me', 'Mine FC')}
        right={side('tm_them', 'Theirs FC')}
        seasons={seasons}
        schedule={schedule}
      />,
    );
    // #4 vs #1: theirs.
    marked('compare-rank-right');
    plain('compare-rank-left');
    expect(label('rank')).toBe('League position: Mine FC #4, Theirs FC #1. Better: Theirs FC');
    // 2-0-1 each: a tie.
    plain('compare-record-left');
    plain('compare-record-right');
    expect(label('record')).toBe('Record: Mine FC 2-0-1, Theirs FC 2-0-1');
    // ▲2W against ▼1L.
    marked('compare-streak-left');
    expect(label('streak')).toBe('Streak: Mine FC ▲2W, Theirs FC ▼1L. Better: Mine FC');
    // Same form points (6 each): a tie.
    plain('compare-form-left');
    plain('compare-form-right');
    // 55.0 vs 50.0 for; 40.0 vs 50.0 against (fewer is better).
    marked('compare-avg-left');
    marked('compare-against-left');
    plain('compare-against-right');
    expect(label('against')).toBe('Avg pts against: Mine FC 40.0, Theirs FC 50.0. Better: Mine FC');
    // 70 each: a tie; 90% vs 75%.
    plain('compare-high-left');
    plain('compare-high-right');
    marked('compare-startSit-left');
    // The longer bar goes green; a tie leaves both grey.
    expect(
      screen.getByTestId('compare-avg-bars-left', { includeHiddenElements: true }),
    ).toHaveStyle({ width: '100%', backgroundColor: darkColors.win });
    expect(
      screen.getByTestId('compare-avg-bars-right', { includeHiddenElements: true }),
    ).toHaveStyle({ width: '91%', backgroundColor: darkColors.textSubtle });
    expect(
      screen.getByTestId('compare-high-bars-left', { includeHiddenElements: true }),
    ).toHaveStyle({ backgroundColor: darkColors.textSubtle });
  });

  it("lists this season's meetings from my side", async () => {
    await render(
      <H2HComparison
        left={side('tm_me', 'Mine FC')}
        right={side('tm_them', 'Theirs FC')}
        seasons={seasons}
        schedule={schedule}
      />,
    );
    // GW 1: 70-40 won; GW 3: 45-40 won (GW 2 was against someone else).
    expect(screen.getByTestId('h2h-meetings-record')).toHaveTextContent('2-0-0');
    expect(screen.getByTestId('h2h-meeting-3')).toHaveTextContent('45 – 40', { exact: false });
    expect(screen.getByTestId('h2h-meeting-1')).toHaveTextContent('70 – 40', { exact: false });
    expect(screen.queryByTestId('h2h-meeting-2')).toBeNull();
    expect(screen.getByTestId('h2h-meeting-1-result').props.accessibilityLabel).toBe('Won');
  });

  it('before any game: dashes and nothing marked', async () => {
    await render(
      <H2HComparison
        left={side('tm_new', 'New FC')}
        right={side('tm_new', 'New FC')}
        seasons={seasons}
        schedule={[]}
      />,
    );
    for (const key of ['rank', 'record', 'streak', 'form', 'avg', 'against', 'high', 'startSit']) {
      plain(`compare-${key}-left`);
      plain(`compare-${key}-right`);
      expect(label(key)).not.toContain('Better');
    }
    expect(
      screen.getByTestId('compare-avg-left', { includeHiddenElements: true }),
    ).toHaveTextContent('–');
    expect(
      screen.queryByTestId('compare-avg-bars-left', { includeHiddenElements: true }),
    ).toBeNull();
    expect(screen.getByTestId('h2h-meetings-none')).toHaveTextContent(
      'No meetings yet this season',
    );
  });

  it('against the league average: no meetings, nothing marked', async () => {
    await render(
      <H2HComparison left={side('tm_me', 'Mine FC')} right={average} seasons={seasons} />,
    );
    expect(label('rank')).toBe('League position: Mine FC #4, League average –');
    plain('compare-rank-left');
    expect(screen.queryByTestId('h2h-meetings')).toBeNull();
  });

  it('with lineups: starters played and who is yet to play', async () => {
    const lineup = (id: string, statuses: Schemas['FixtureStatus'][]) =>
      ({
        kind: 'team',
        team: ref(id, id),
        starters: statuses.map((status, i) => ({
          slot: i + 1,
          player: { id: `pl_${id}_${i}`, position: 'MID' },
          fixtures: [{ status }],
        })),
      }) as unknown as Schemas['MatchupDetailSide'];
    await render(
      <H2HComparison
        left={lineup('tm_me', ['finished', 'scheduled', 'scheduled'])}
        right={lineup('tm_them', ['finished', 'live', 'scheduled'])}
        seasons={seasons}
      />,
    );
    expect(
      screen.getByTestId('compare-played-left', { includeHiddenElements: true }),
    ).toHaveTextContent('1/3');
    // More starters played is not better: neither side is marked.
    plain('compare-played-left');
    plain('compare-played-right');
    expect(label('played')).not.toContain('Better');
    expect(screen.getByTestId('compare-row-played').props.accessible).toBe(true);
    expect(screen.getByTestId('yet-to-play-left')).toHaveTextContent('yet to play (2)');
    expect(screen.getByTestId('yet-to-play-right')).toHaveTextContent('yet to play (1)');
    // No schedule yet: the meetings heading waits without a verdict.
    expect(screen.queryByTestId('h2h-meetings-none')).toBeNull();
  });

  it('a preview (no lineups) has no starters-played row', async () => {
    await render(
      <H2HComparison
        left={side('tm_me', 'Mine FC')}
        right={side('tm_them', 'Theirs FC')}
        seasons={seasons}
      />,
    );
    expect(screen.queryByTestId('compare-row-played')).toBeNull();
    expect(screen.queryByTestId('yet-to-play-left')).toBeNull();
  });

  it('rows and meetings are accessible elements, so the values are read', async () => {
    await render(
      <H2HComparison
        left={side('tm_me', 'Mine FC')}
        right={side('tm_them', 'Theirs FC')}
        seasons={seasons}
        schedule={schedule}
      />,
    );
    expect(screen.getByTestId('compare-row-rank').props.accessible).toBe(true);
    expect(screen.getByTestId('h2h-meeting-1').props.accessible).toBe(true);
    expect(screen.getByTestId('h2h-meetings').children.length).toBeGreaterThan(0);
  });

  it('meetings wait while the schedule or score history is pending: no verdict', async () => {
    await render(
      <H2HComparison
        left={side('tm_me', 'Mine FC')}
        right={side('tm_them', 'Theirs FC')}
        seasons={seasons}
        schedule={schedule}
        meetingsStatus="pending"
      />,
    );
    expect(screen.getByTestId('h2h-meetings')).toBeTruthy();
    expect(screen.queryByTestId('h2h-meetings-none')).toBeNull();
    expect(screen.queryByTestId('h2h-meetings-error')).toBeNull();
    expect(screen.queryByTestId('h2h-meeting-1')).toBeNull();
  });

  it('meetings that failed to load say unavailable, never "no meetings yet"', async () => {
    await render(
      <H2HComparison
        left={side('tm_me', 'Mine FC')}
        right={side('tm_them', 'Theirs FC')}
        seasons={seasons}
        meetingsStatus="error"
      />,
    );
    expect(screen.getByTestId('h2h-meetings-error')).toHaveTextContent('Meetings unavailable');
    expect(screen.queryByTestId('h2h-meetings-none')).toBeNull();
    expect(screen.queryByTestId('h2h-meetings-record')).toBeNull();
  });
});
