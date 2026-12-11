import type { Schemas } from '@myfantasyprem/api-client';

import {
  CAREER_COLUMNS,
  careerCell,
  careerColumns,
  careerRows,
  careerTotals,
  currentSeasonRow,
  seasonLabel,
  type PastSeason,
} from './career';

const col = (key: string) => CAREER_COLUMNS.find((c) => c.key === key)!;

const season = (label: string, s: Partial<PastSeason>): PastSeason => ({
  season: label,
  points: null,
  minutes: null,
  goalsScored: null,
  assists: null,
  cleanSheets: null,
  bonus: null,
  starts: null,
  expectedGoals: null,
  expectedAssists: null,
  expectedGoalInvolvements: null,
  ictIndex: null,
  defensiveContribution: null,
  goalsConceded: null,
  ownGoals: null,
  penaltiesSaved: null,
  yellowCards: null,
  redCards: null,
  saves: null,
  bps: null,
  expectedGoalsConceded: null,
  ...s,
});

// Henderson's real 2015/16, 2016/17 and 2022/23 (FPL history_past), with
// what FPL did not track yet as null.
const s1516 = season('2015/16', {
  points: 57,
  minutes: 1290,
  goalsScored: 2,
  assists: 3,
  cleanSheets: 5,
  bonus: 3,
});
const s1617 = season('2016/17', {
  points: 73,
  minutes: 2116,
  goalsScored: 1,
  assists: 4,
  cleanSheets: 7,
  bonus: 9,
  ictIndex: 115.5,
});
const s2223 = season('2022/23', {
  points: 69,
  minutes: 2060,
  goalsScored: 0,
  assists: 3,
  cleanSheets: 8,
  bonus: 0,
  starts: 23,
  expectedGoals: 1.35,
  expectedAssists: 3.59,
  expectedGoalInvolvements: 4.93,
  ictIndex: 103.0,
});

describe('careerRows', () => {
  it('puts the newest season first', () => {
    expect(careerRows([s1516, s2223, s1617]).map((s) => s.season)).toEqual([
      '2022/23',
      '2016/17',
      '2015/16',
    ]);
  });
});

describe('careerTotals', () => {
  const t = careerTotals([s1516, s1617, s2223]);
  it('sums counts over every season', () => {
    expect(t.points).toBe(57 + 73 + 69); // 199
    expect(t.minutes).toBe(1290 + 2116 + 2060); // 5466
    expect(t.assists).toBe(3 + 4 + 3); // 10
    expect(t.goalsScored).toBe(3); // 2 + 1 + 0: a tracked 0 counts
    expect(t.bonus).toBe(12); // 3 + 9 + 0
  });
  it('sums a stat only over the seasons that tracked it', () => {
    expect(t.ictIndex).toBe(218.5); // 115.5 + 103.0; 2015/16 untracked
    expect(t.starts).toBe(23); // 2022/23 only
    expect(t.expectedGoals).toBe(1.35);
  });
  it('is null when no season tracked the stat', () => {
    expect(t.dcGames).toBeNull();
    expect(careerTotals([]).points).toBeNull();
  });
  it('rounds float noise to the shown places', () => {
    const a = season('2023/24', { expectedGoals: 0.1 });
    const b = season('2024/25', { expectedGoals: 0.2 });
    expect(careerTotals([a, b]).expectedGoals).toBe(0.3); // not 0.30000000000000004
  });
});

describe('careerCell', () => {
  it('shows untracked as a dash, never 0', () => {
    expect(careerCell(null, col('starts'))).toBe('—');
    expect(careerCell(undefined, col('ictIndex'))).toBe('—');
  });
  it('shows a tracked 0 as 0', () => {
    expect(careerCell(0, col('goalsScored'))).toBe('0');
    expect(careerCell(0, col('expectedGoals'))).toBe('0.00');
  });
  it('formats decimals at the column places', () => {
    expect(careerCell(1.35, col('expectedGoals'))).toBe('1.35');
    expect(careerCell(103, col('ictIndex'))).toBe('103.0');
  });
  it('labels assists as FPL assists', () => {
    expect(col('assists').title).toBe('FPL assists');
  });
});

describe('careerColumns', () => {
  const labels = (pos: string) => careerColumns(pos).map((c) => c.label);
  it('gives outfield players DC and no keeping columns', () => {
    expect(labels('MID')).toEqual([
      'PTS',
      'MIN',
      'ST',
      'G',
      'A',
      'CS',
      'DC',
      'GC',
      'B',
      'BPS',
      'xG',
      'xA',
      'xGI',
      'xGC',
      'ICT',
      'YC',
      'RC',
      'OG',
    ]);
  });
  it('gives goalkeepers saves and pens saved, and no DC', () => {
    expect(labels('GKP')).toEqual([
      'PTS',
      'MIN',
      'ST',
      'G',
      'A',
      'CS',
      'SV',
      'PS',
      'GC',
      'B',
      'BPS',
      'xG',
      'xA',
      'xGI',
      'xGC',
      'ICT',
      'YC',
      'RC',
      'OG',
    ]);
  });
  it("heads DC as games with full points, not FPL's action count", () => {
    expect(careerColumns('DEF').find((c) => c.label === 'DC')!.key).toBe('dcGames');
  });
});

type Gameweek = Schemas['PlayerGameweek'];
const stats = (s: Partial<Schemas['PlayerGameStats']>) =>
  ({
    goalsScored: 0,
    assists: 0,
    cleanSheets: 0,
    goalsConceded: 0,
    ownGoals: 0,
    penaltiesSaved: 0,
    penaltiesMissed: 0,
    yellowCards: 0,
    redCards: 0,
    saves: 0,
    defensiveContributionPoints: 0,
    bonus: 0,
    bps: 0,
    influence: 0,
    creativity: 0,
    threat: 0,
    ictIndex: 0,
    expectedGoals: 0,
    expectedAssists: 0,
    expectedGoalInvolvements: 0,
    expectedGoalsConceded: 0,
    cbit: 0,
    recoveries: 0,
    tackles: 0,
    ...s,
  }) as Schemas['PlayerGameStats'];
const gw = (gameweek: number, s: Partial<Schemas['PlayerGameStats']>, fixtures = 1) =>
  ({
    gameweek,
    points: 0,
    minutes: 90,
    fixtures: Array.from({ length: fixtures }, (_, i) => ({ fixtureId: `fx_${gameweek}_${i}` })),
    stats: stats(s),
  }) as unknown as Gameweek;

describe('currentSeasonRow', () => {
  // A defender's first four gameweeks: DC in GW1 (+2) and GW3; GW4 a double
  // where both games earned it (+4); GW2 none.
  const d = {
    season: '2026-27',
    totalPoints: 31,
    minutes: 450,
    starts: 5,
    gameweeks: [
      gw(
        4,
        { defensiveContributionPoints: 4, goalsScored: 1, expectedGoals: 0.25, yellowCards: 1 },
        2,
      ),
      gw(3, { defensiveContributionPoints: 2, cleanSheets: 1, expectedGoals: 0.1, ictIndex: 4.3 }),
      gw(2, { goalsConceded: 2, expectedGoals: 0.2, ictIndex: 2.1, bps: 12 }),
      gw(1, { defensiveContributionPoints: 2, assists: 1, bonus: 2, bps: 30 }),
    ],
  };
  const row = currentSeasonRow(d)!;

  it('labels it like history and marks it in progress', () => {
    expect(seasonLabel('2026-27')).toBe('2026/27');
    expect(row.season).toBe('2026/27');
    expect(row.current).toBe(true);
  });
  it('takes points, minutes and starts from the season and sums the rest', () => {
    expect(row.points).toBe(31);
    expect(row.minutes).toBe(450);
    expect(row.starts).toBe(5);
    expect(row.goalsScored).toBe(1);
    expect(row.assists).toBe(1);
    expect(row.cleanSheets).toBe(1);
    expect(row.goalsConceded).toBe(2);
    expect(row.bonus).toBe(2);
    expect(row.bps).toBe(42); // 12 + 30
    expect(row.yellowCards).toBe(1);
    expect(row.expectedGoals).toBe(0.55); // 0.25 + 0.1 + 0.2, no float noise
    expect(row.ictIndex).toBe(6.4); // 4.3 + 2.1
  });
  it('counts matches with DC points: GW1, GW3 and both games of GW4', () => {
    expect(row.dcGames).toBe(4);
  });
  it('counts a double with DC in one game once', () => {
    expect(
      currentSeasonRow({ ...d, gameweeks: [gw(5, { defensiveContributionPoints: 2 }, 2)] })!
        .dcGames,
    ).toBe(1);
  });
  it('is null before the first game, and DC is unknown when no gameweek sent it', () => {
    expect(currentSeasonRow({ ...d, gameweeks: [] })).toBeNull();
    const none = currentSeasonRow({
      ...d,
      gameweeks: [gw(1, { defensiveContributionPoints: null })],
    })!;
    expect(none.dcGames).toBeNull();
  });

  it('heads the rows and counts once in the career total', () => {
    // History that already holds the current label (a stale fetch) is left out.
    const stale = season('2026/27', { points: 999 });
    const rows = careerRows([s1516, stale, s2223], row);
    expect(rows.map((r) => r.season)).toEqual(['2026/27', '2022/23', '2015/16']);
    const t = careerTotals(rows);
    expect(t.points).toBe(31 + 69 + 57); // 157
    expect(t.goalsScored).toBe(1 + 0 + 2); // 3
    expect(t.starts).toBe(5 + 23); // 28; 2015/16 untracked
    expect(t.dcGames).toBe(4); // past seasons have no per-match DC
    expect(rows[1]!.dcGames).toBeNull();
  });
});
