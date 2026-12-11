import type { Schemas } from '@myfantasyprem/api-client';

import {
  barsOf,
  betterOf,
  compareSeasons,
  formPoints,
  meetingsOf,
  meetingsRecord,
  playedRow,
  streakScore,
  teamSeasons,
  type CompareRow,
} from './matchup-compare';

const ref = (id: string) => ({ id, name: id, managerName: id });

const standing = (
  id: string,
  rank: number,
  w: number,
  d: number,
  l: number,
  pf: number,
  pa: number,
  form: Schemas['FormResult'][],
): Schemas['StandingRow'] => ({
  rank,
  team: ref(id),
  played: w + d + l,
  wins: w,
  draws: d,
  losses: l,
  pointsFor: pf,
  pointsAgainst: pa,
  leaguePoints: w * 3 + d,
  form,
});

const sit = (id: string, accuracy: number | null, points: [number, number][]) => ({
  team: ref(id),
  seasonAccuracy: accuracy,
  gameweeks: points.map(([gameweek, p]) => ({
    gameweek,
    points: p,
    optimalPoints: p,
    accuracy: 1,
  })),
});

// A: 3 played, W D L, 150 for (50.0), 135 against (45.0), best 61, 80%.
// B: 3 played, W W L, 141 for (47.0), 150 against (50.0), best 58, 80%.
const seasons = teamSeasons(
  [
    standing('a', 2, 1, 1, 1, 150, 135, ['W', 'D', 'L']),
    standing('b', 1, 2, 0, 1, 141, 150, ['W', 'L', 'W']),
    standing('c', 3, 0, 0, 0, 0, 0, []),
  ],
  [
    sit('a', 0.8, [
      [1, 61],
      [2, 40],
      [3, 49],
    ]),
    sit('b', 0.8, [
      [1, 50],
      [2, 58],
      [3, 33],
    ]),
  ],
);

const byKey = (rows: CompareRow[]) => Object.fromEntries(rows.map((r) => [r.key, r]));

describe('betterOf', () => {
  it('favours the higher value, or the lower one when lower wins', () => {
    expect(betterOf(5, 3)).toBe('left');
    expect(betterOf(3, 5)).toBe('right');
    expect(betterOf(2, 7, true)).toBe('left');
    expect(betterOf(7, 2, true)).toBe('right');
  });
  it('favours neither on a tie or a missing value', () => {
    expect(betterOf(4, 4)).toBeNull();
    expect(betterOf(null, 4)).toBeNull();
    expect(betterOf(4, undefined)).toBeNull();
    expect(betterOf(0, 0, true)).toBeNull();
  });
});

describe('barsOf', () => {
  it('scales both to the larger', () => {
    expect(barsOf(50, 25)).toEqual({ left: 1, right: 0.5 });
    expect(barsOf(null, 8)).toEqual({ left: 0, right: 1 });
  });
  it('is null with nothing above 0', () => {
    expect(barsOf(0, 0)).toBeNull();
    expect(barsOf(null, undefined)).toBeNull();
    expect(barsOf(-3, 0)).toBeNull();
  });
});

describe('form and streak scores', () => {
  it('counts win 3, draw 1 over the last five', () => {
    expect(formPoints(['W', 'D', 'L', 'W', 'W'])).toBe(10);
    expect(formPoints([])).toBeNull();
  });
  it('counts a winning run up and a losing run down', () => {
    expect(streakScore(['L', 'W', 'W'])).toBe(2);
    expect(streakScore(['W', 'L', 'L', 'L'])).toBe(-3);
    expect(streakScore(['W', 'D'])).toBe(0);
    expect(streakScore([])).toBeNull();
  });
});

describe('compareSeasons', () => {
  it('lays out both seasons and marks the better side of each row', () => {
    const rows = byKey(compareSeasons(seasons.get('a'), seasons.get('b')));
    // #2 vs #1: lower is better.
    expect(rows.rank).toMatchObject({ left: '#2', right: '#1', better: 'right' });
    // 4 league points vs 6.
    expect(rows.record).toMatchObject({ left: '1-1-1', right: '2-0-1', better: 'right' });
    // A lost the last (▼1L, -1); B won it (▲1W, +1).
    expect(rows.streak).toMatchObject({ left: '▼1L', right: '▲1W', better: 'right' });
    // Form points: W D L = 4, W L W = 6.
    expect(rows.form).toMatchObject({ left: 'W D L', right: 'W L W', better: 'right' });
    expect(rows.form.form).toEqual({ left: ['W', 'D', 'L'], right: ['W', 'L', 'W'] });
    // 150/3 = 50.0 vs 141/3 = 47.0.
    expect(rows.avg).toMatchObject({ left: '50.0', right: '47.0', better: 'left' });
    expect(rows.avg.bars).toEqual({ left: 1, right: 0.94 });
    // 135/3 = 45.0 vs 150/3 = 50.0 against: fewer is better.
    expect(rows.against).toMatchObject({ left: '45.0', right: '50.0', better: 'left' });
    // Best gameweeks 61 vs 58.
    expect(rows.high).toMatchObject({ left: '61', right: '58', better: 'left' });
    // 80% each: a tie favours neither.
    expect(rows.startSit).toMatchObject({ left: '80%', right: '80%', better: null });
    expect(rows.startSit.bars).toEqual({ left: 1, right: 1 });
  });

  it('compares start/sit at the whole percentages shown', () => {
    const s = teamSeasons(
      [standing('x', 1, 1, 0, 0, 50, 40, ['W']), standing('y', 2, 1, 0, 0, 50, 40, ['W'])],
      [sit('x', 0.947, [[1, 50]]), sit('y', 0.951, [[1, 50]])],
    );
    // 95% and 95%: a tie, though 0.951 > 0.947.
    expect(byKey(compareSeasons(s.get('x'), s.get('y'))).startSit).toMatchObject({
      left: '95%',
      right: '95%',
      better: null,
    });
  });

  it('mirrors when the sides swap', () => {
    const rows = byKey(compareSeasons(seasons.get('b'), seasons.get('a')));
    expect(rows.rank.better).toBe('left');
    expect(rows.avg.better).toBe('right');
    expect(rows.against.better).toBe('right');
  });

  it('before any game: zeros and dashes, and no side is better', () => {
    const rows = compareSeasons(seasons.get('c'), seasons.get('c'));
    const k = byKey(rows);
    expect(k.rank).toMatchObject({ left: '#3', right: '#3', better: null });
    expect(k.record).toMatchObject({ left: '0-0-0', better: null });
    for (const key of ['streak', 'form', 'avg', 'against', 'high', 'startSit'])
      expect(k[key]).toMatchObject({ left: '–', right: '–', better: null });
    expect(k.avg.bars).toBeUndefined();
    expect(rows.every((r) => r.better === null)).toBe(true);
  });

  it('against the league average: dashes on its side, nothing marked', () => {
    const rows = compareSeasons(seasons.get('a'), undefined);
    for (const r of rows) {
      expect(r.right).toBe('–');
      expect(r.better).toBeNull();
    }
    expect(byKey(rows).rank.left).toBe('#2');
  });

  it('a team that has drawn every game has an even run', () => {
    const s = teamSeasons([standing('d', 4, 0, 2, 0, 80, 80, ['D', 'D'])], []);
    const rows = byKey(compareSeasons(s.get('d'), seasons.get('a')));
    // =2D (0) beats ▼1L (-1).
    expect(rows.streak).toMatchObject({ left: '=2D', better: 'left' });
    // No start/sit yet: no best gameweek, no accuracy.
    expect(rows.high).toMatchObject({ left: '–', right: '61', better: null });
    expect(rows.startSit).toMatchObject({ left: '–', better: null });
  });
});

describe('playedRow', () => {
  const starter = (status: Schemas['FixtureStatus']) =>
    ({ player: { position: 'MID' }, fixtures: [{ status }] }) as never;
  it('counts starters with no game left to play', () => {
    const left = [starter('finished'), starter('scheduled'), starter('live')];
    const right = [starter('scheduled'), starter('scheduled'), starter('finished')];
    expect(playedRow(left, right)).toMatchObject({
      label: 'Starters played',
      left: '2/3',
      right: '1/3',
      better: 'left',
      bars: { left: 1, right: 0.5 },
    });
  });
  it('a side with no lineup (the league average) shows a dash', () => {
    expect(playedRow([starter('finished')], null)).toMatchObject({
      left: '1/1',
      right: '–',
      better: null,
    });
    expect(playedRow(null, null)).toBeNull();
  });
});

describe('meetingsOf', () => {
  const opp = (id: string): Schemas['Opponent'] => ({ kind: 'team', team: ref(id) });
  const week = (gw: number, pairs: [string, string][]): Schemas['ScheduleWeek'] => ({
    gameweek: gw,
    matchups: pairs.map(([h, a], i) => ({
      id: `mu_${gw}${i}`,
      gameweek: gw,
      home: opp(h),
      away: opp(a),
    })),
  });
  const schedule = [
    week(1, [['a', 'b']]),
    week(2, [['a', 'c']]),
    week(3, [['b', 'a']]),
    // Live or ahead: no start/sit scores yet, so not a meeting.
    week(4, [['a', 'b']]),
  ];

  it("lists completed meetings newest first, from the left team's view", () => {
    const m = meetingsOf(schedule, 'a', 'b', seasons);
    expect(m).toEqual([
      { gameweek: 3, mine: 49, theirs: 33, result: 'W' },
      { gameweek: 1, mine: 61, theirs: 50, result: 'W' },
    ]);
    expect(meetingsRecord(m)).toBe('2-0-0');
    const back = meetingsOf(schedule, 'b', 'a', seasons);
    expect(back.map((x) => x.result)).toEqual(['L', 'L']);
    expect(meetingsRecord(back)).toBe('0-0-2');
  });

  it('a draw counts as one', () => {
    const s = teamSeasons(
      [standing('a', 1, 0, 1, 0, 40, 40, ['D']), standing('b', 2, 0, 1, 0, 40, 40, ['D'])],
      [sit('a', null, [[1, 40]]), sit('b', null, [[1, 40]])],
    );
    const m = meetingsOf(schedule, 'a', 'b', s);
    expect(m).toEqual([{ gameweek: 1, mine: 40, theirs: 40, result: 'D' }]);
    expect(meetingsRecord(m)).toBe('0-1-0');
  });

  it('none without a schedule, a meeting or a team the standings list', () => {
    expect(meetingsOf(undefined, 'a', 'b', seasons)).toEqual([]);
    expect(meetingsOf(schedule, 'b', 'c', seasons)).toEqual([]);
    expect(meetingsOf(schedule, 'a', 'zz', seasons)).toEqual([]);
    expect(meetingsRecord([])).toBe('0-0-0');
  });
});
