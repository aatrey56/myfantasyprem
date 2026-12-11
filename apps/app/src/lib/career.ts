import type { Schemas } from '@myfantasyprem/api-client';

/**
 * The player card's "Previous seasons" table: the season in progress on
 * top, then one row per finished season, newest first, and a career row. A
 * null stat was not tracked by FPL that season (or not sent), so it reads
 * "—", never 0. The career total adds only the seasons where the stat was
 * tracked (the current one once); with none it is "—" too.
 */
export type PastSeason = Schemas['PlayerSeasonTotals'];

/**
 * A table row: a season's totals plus `dcGames`, the matches with full
 * defensive-contribution points. That needs per-gameweek points, so only
 * the current season has it; finished seasons have totals only (null).
 */
export type CareerSeason = PastSeason & { dcGames: number | null; current?: boolean };
export type CareerKey = Exclude<keyof CareerSeason, 'season' | 'current'>;

export type CareerColumn = {
  key: CareerKey;
  label: string;
  title: string;
  /** Decimal places; 0 for counts. */
  decimals: number;
  /** Shown only for these positions; every position when absent. */
  positions?: readonly string[];
};

const OUTFIELD = ['DEF', 'MID', 'FWD'] as const;

export const CAREER_COLUMNS: readonly CareerColumn[] = [
  { key: 'points', label: 'PTS', title: 'Points', decimals: 0 },
  { key: 'minutes', label: 'MIN', title: 'Minutes', decimals: 0 },
  { key: 'starts', label: 'ST', title: 'Starts', decimals: 0 },
  { key: 'goalsScored', label: 'G', title: 'Goals', decimals: 0 },
  { key: 'assists', label: 'A', title: 'FPL assists', decimals: 0 },
  { key: 'cleanSheets', label: 'CS', title: 'Clean sheets', decimals: 0 },
  { key: 'saves', label: 'SV', title: 'Saves', decimals: 0, positions: ['GKP'] },
  { key: 'penaltiesSaved', label: 'PS', title: 'Penalties saved', decimals: 0, positions: ['GKP'] },
  {
    key: 'dcGames',
    label: 'DC',
    title: 'Matches with full defensive-contribution points',
    decimals: 0,
    positions: OUTFIELD,
  },
  { key: 'goalsConceded', label: 'GC', title: 'Goals conceded', decimals: 0 },
  { key: 'bonus', label: 'B', title: 'Bonus', decimals: 0 },
  { key: 'bps', label: 'BPS', title: 'Bonus points system', decimals: 0 },
  { key: 'expectedGoals', label: 'xG', title: 'Expected goals', decimals: 2 },
  { key: 'expectedAssists', label: 'xA', title: 'Expected assists', decimals: 2 },
  {
    key: 'expectedGoalInvolvements',
    label: 'xGI',
    title: 'Expected goal involvements',
    decimals: 2,
  },
  { key: 'expectedGoalsConceded', label: 'xGC', title: 'Expected goals conceded', decimals: 2 },
  { key: 'ictIndex', label: 'ICT', title: 'ICT index', decimals: 1 },
  { key: 'yellowCards', label: 'YC', title: 'Yellow cards', decimals: 0 },
  { key: 'redCards', label: 'RC', title: 'Red cards', decimals: 0 },
  { key: 'ownGoals', label: 'OG', title: 'Own goals', decimals: 0 },
];

/** The columns for a position: saves and pens saved for goalkeepers, DC for outfield players. */
export function careerColumns(position: string): CareerColumn[] {
  return CAREER_COLUMNS.filter((c) => !c.positions || c.positions.includes(position));
}

export const DASH = '—';

/** `2026-27` (the API's Season) as FPL's history label `2026/27`. */
export function seasonLabel(season: string): string {
  return season.replace('-', '/');
}

type Stats = Schemas['PlayerGameStats'];
type Current = Pick<Schemas['PlayerDetail'], 'season' | 'totalPoints' | 'minutes' | 'gameweeks'> &
  Partial<Pick<Schemas['PlayerDetail'], 'starts'>>;

/**
 * The season in progress as a row, from the card's per-gameweek stats:
 * each stat summed over the gameweeks that sent it (null when none did),
 * points and minutes from the season totals, and `dcGames` the gameweeks
 * with defensive-contribution points (two in a double where both earned
 * them). Null before the player's first game.
 */
export function currentSeasonRow(d: Current): CareerSeason | null {
  if (d.gameweeks.length === 0) return null;
  const sum = (key: keyof Stats, decimals = 0) => {
    let out: number | null = null;
    for (const g of d.gameweeks) {
      const v = g.stats[key];
      if (v !== null && v !== undefined) out = (out ?? 0) + v;
    }
    return out === null ? null : Number(out.toFixed(decimals));
  };
  const dc = d.gameweeks.filter((g) => g.stats.defensiveContributionPoints !== null);
  return {
    season: seasonLabel(d.season),
    current: true,
    points: d.totalPoints,
    minutes: d.minutes,
    starts: d.starts ?? null,
    goalsScored: sum('goalsScored'),
    assists: sum('assists'),
    cleanSheets: sum('cleanSheets'),
    goalsConceded: sum('goalsConceded'),
    ownGoals: sum('ownGoals'),
    penaltiesSaved: sum('penaltiesSaved'),
    yellowCards: sum('yellowCards'),
    redCards: sum('redCards'),
    saves: sum('saves'),
    bonus: sum('bonus'),
    bps: sum('bps'),
    expectedGoals: sum('expectedGoals', 2),
    expectedAssists: sum('expectedAssists', 2),
    expectedGoalInvolvements: sum('expectedGoalInvolvements', 2),
    expectedGoalsConceded: sum('expectedGoalsConceded', 2),
    ictIndex: sum('ictIndex', 1),
    // FPL's action count; the table shows dcGames instead.
    defensiveContribution: null,
    dcGames: dc.length ? dc.reduce((n, g) => n + dcMatches(g), 0) : null,
  };
}

/** FPL's defensive-contribution award: 2 points, at most once per fixture. */
const DC_POINTS = 2;

/**
 * A gameweek's matches with DC points: one per award, so two in a double
 * where both earned it; capped at its fixtures (at least one).
 */
function dcMatches(g: Schemas['PlayerGameweek']): number {
  const pts = g.stats.defensiveContributionPoints ?? 0;
  if (pts <= 0) return 0;
  return Math.min(Math.max(1, Math.round(pts / DC_POINTS)), Math.max(1, g.fixtures.length));
}

/**
 * The table's season rows: the current season first (when given), then the
 * finished ones newest first, whatever order the server sent. A finished
 * row with the current season's label is left out, so it counts once.
 */
export function careerRows(
  seasons: readonly PastSeason[],
  current: CareerSeason | null = null,
): CareerSeason[] {
  const past = seasons
    .filter((s) => s.season !== current?.season)
    .map((s) => ({ ...s, dcGames: null }))
    .sort((a, b) => b.season.localeCompare(a.season));
  return current ? [current, ...past] : past;
}

/** The career row: per stat, the sum over the given rows that tracked it; null if none. */
export function careerTotals(
  rows: readonly (PastSeason & { dcGames?: number | null })[],
): Record<CareerKey, number | null> {
  const out = {} as Record<CareerKey, number | null>;
  for (const c of CAREER_COLUMNS) {
    let sum: number | null = null;
    for (const s of rows) {
      const v = s[c.key];
      if (v !== null && v !== undefined) sum = (sum ?? 0) + v;
    }
    // Decimal stats add up float noise (0.1 + 0.2): round to the shown places.
    out[c.key] = sum === null ? null : Number(sum.toFixed(c.decimals));
  }
  return out;
}

/** A cell: "—" for untracked, else the number at the column's places. */
export function careerCell(v: number | null | undefined, c: CareerColumn): string {
  if (v === null || v === undefined) return DASH;
  return c.decimals > 0 ? v.toFixed(c.decimals) : String(v);
}
