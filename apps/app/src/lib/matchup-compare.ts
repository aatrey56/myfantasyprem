import type { Schemas } from '@myfantasyprem/api-client';

import { streakLabel, yetToPlay } from './matchup';
import { accuracyLabel, averageLabel } from './matchup-carousel';
import { streakOf } from './standings';

/**
 * The Match tab's head to head: the two teams' season side by side, the
 * better side of each row marked, and their meetings this season. Built
 * from the league home's standings, the start/sit endpoint (each completed
 * gameweek's score) and the schedule; nothing new from the server.
 */

/** Which side a row favours; null for a tie, a missing side or no data yet. */
export type Better = 'left' | 'right' | null;

/** One team's season, as the comparison reads it. */
export interface TeamSeason {
  rank: number;
  played: number;
  wins: number;
  draws: number;
  losses: number;
  pointsFor: number;
  pointsAgainst: number;
  /** Last five results, oldest first. */
  form: readonly string[];
  /** Start/sit season accuracy, 0–1; null before any completed gameweek. */
  accuracy: number | null;
  /** Each completed gameweek's score, auto-subs included. */
  scores: ReadonlyMap<number, number>;
}

export interface CompareRow {
  key: 'rank' | 'record' | 'streak' | 'form' | 'avg' | 'against' | 'high' | 'startSit' | 'played';
  label: string;
  left: string;
  right: string;
  better: Better;
  /** Last-five chips instead of text (the form row). */
  form?: { left: readonly string[]; right: readonly string[] };
  /** Mirrored bars: each side's value over the larger of the two (0–1). */
  bars?: { left: number; right: number };
}

export interface Meeting {
  gameweek: number;
  /** The left side's score. */
  mine: number;
  theirs: number;
  result: 'W' | 'D' | 'L';
}

/** Seasons by team id, from the standings and the start/sit endpoint. */
export function teamSeasons(
  standings: readonly Schemas['StandingRow'][] | undefined,
  startSit:
    readonly Pick<Schemas['TeamStartSit'], 'team' | 'seasonAccuracy' | 'gameweeks'>[] | undefined,
): ReadonlyMap<string, TeamSeason> {
  const sit = new Map((startSit ?? []).map((t) => [t.team.id, t]));
  return new Map(
    (standings ?? []).map((r) => {
      const s = sit.get(r.team.id);
      return [
        r.team.id,
        {
          rank: r.rank,
          played: r.played,
          wins: r.wins,
          draws: r.draws,
          losses: r.losses,
          pointsFor: r.pointsFor,
          pointsAgainst: r.pointsAgainst,
          form: r.form,
          accuracy: s?.seasonAccuracy ?? null,
          scores: new Map((s?.gameweeks ?? []).map((g) => [g.gameweek, g.points])),
        },
      ];
    }),
  );
}

/**
 * The side whose value is better: higher wins unless `lowerWins`. Ties,
 * and a value missing on either side, favour neither.
 */
export function betterOf(
  left: number | null | undefined,
  right: number | null | undefined,
  lowerWins = false,
): Better {
  if (left === null || left === undefined || right === null || right === undefined) return null;
  if (left === right) return null;
  return left > right !== lowerWins ? 'left' : 'right';
}

/** Each side's value over the larger, for the mirrored bars; null when neither has one above 0. */
export function barsOf(
  left: number | null | undefined,
  right: number | null | undefined,
): { left: number; right: number } | null {
  const l = Math.max(0, left ?? 0);
  const r = Math.max(0, right ?? 0);
  const top = Math.max(l, r);
  return top > 0 ? { left: l / top, right: r / top } : null;
}

const percent = (accuracy: number | null | undefined) =>
  accuracy === null || accuracy === undefined ? null : Math.round(accuracy * 100);

const perGame = (total: number, played: number) =>
  played > 0 ? Math.round((total / played) * 10) / 10 : null;

/** Points from the last five: win 3, draw 1 (the league's own scoring); null before any result. */
export function formPoints(form: readonly string[]): number | null {
  if (form.length === 0) return null;
  return form.reduce((n, r) => n + (r === 'W' ? 3 : r === 'D' ? 1 : 0), 0);
}

/** The current run as a number: a winning run counts up, a losing one down, draws 0. */
export function streakScore(form: readonly string[]): number | null {
  const s = streakOf(form);
  if (!s) return null;
  return s.result === 'W' ? s.count : s.result === 'L' ? -s.count : 0;
}

/** The best gameweek score so far; null before any. */
export function highestScore(season: TeamSeason | undefined): number | null {
  if (!season || season.scores.size === 0) return null;
  return Math.max(...season.scores.values());
}

/**
 * The season rows, left against right. A missing side (the league average,
 * or a team the standings do not list) shows a dash and favours neither.
 */
export function compareSeasons(l: TeamSeason | undefined, r: TeamSeason | undefined): CompareRow[] {
  const dash = '–';
  const leaguePoints = (s: TeamSeason | undefined) =>
    s && s.played > 0 ? s.wins * 3 + s.draws : null;
  const avg = (s: TeamSeason | undefined) => (s ? perGame(s.pointsFor, s.played) : null);
  const against = (s: TeamSeason | undefined) => (s ? perGame(s.pointsAgainst, s.played) : null);
  const streak = (s: TeamSeason | undefined) => (s ? streakLabel(streakOf(s.form)) || dash : dash);
  const lh = highestScore(l);
  const rh = highestScore(r);
  return [
    {
      key: 'rank',
      label: 'League position',
      left: l ? `#${l.rank}` : dash,
      right: r ? `#${r.rank}` : dash,
      better: betterOf(l?.rank, r?.rank, true),
    },
    {
      key: 'record',
      label: 'Record',
      left: l ? `${l.wins}-${l.draws}-${l.losses}` : dash,
      right: r ? `${r.wins}-${r.draws}-${r.losses}` : dash,
      better: betterOf(leaguePoints(l), leaguePoints(r)),
    },
    {
      key: 'streak',
      label: 'Streak',
      left: streak(l),
      right: streak(r),
      better: betterOf(l && streakScore(l.form), r && streakScore(r.form)),
    },
    {
      key: 'form',
      label: 'Last 5',
      left: l?.form.join(' ') || dash,
      right: r?.form.join(' ') || dash,
      better: betterOf(l && formPoints(l.form), r && formPoints(r.form)),
      form: { left: l?.form ?? [], right: r?.form ?? [] },
    },
    {
      key: 'avg',
      label: 'Avg pts',
      left: averageLabel(avg(l)),
      right: averageLabel(avg(r)),
      better: betterOf(avg(l), avg(r)),
      bars: barsOf(avg(l), avg(r)) ?? undefined,
    },
    {
      key: 'against',
      label: 'Avg pts against',
      left: averageLabel(against(l)),
      right: averageLabel(against(r)),
      better: betterOf(against(l), against(r), true),
      bars: barsOf(against(l), against(r)) ?? undefined,
    },
    {
      key: 'high',
      label: 'Highest GW',
      left: lh === null ? dash : String(lh),
      right: rh === null ? dash : String(rh),
      better: betterOf(lh, rh),
      bars: barsOf(lh, rh) ?? undefined,
    },
    {
      key: 'startSit',
      label: 'Start/sit',
      left: accuracyLabel(l?.accuracy),
      right: accuracyLabel(r?.accuracy),
      // At the whole percentages shown: 95% against 95% is a tie.
      better: betterOf(percent(l?.accuracy), percent(r?.accuracy)),
      bars: barsOf(l?.accuracy, r?.accuracy) ?? undefined,
    },
  ];
}

type Starters = readonly Pick<Schemas['LineupSlot'], 'fixtures' | 'player'>[];

/**
 * Starters played this gameweek (`7/11`) once lineups are in; the side with
 * more done is marked. Null when neither side has a lineup.
 */
export function playedRow(left: Starters | null, right: Starters | null): CompareRow | null {
  if (!left && !right) return null;
  const done = (s: Starters | null) => (s ? s.length - yetToPlay(s).count : null);
  const label = (s: Starters | null) => (s ? `${done(s)}/${s.length}` : '–');
  return {
    key: 'played',
    label: 'Starters played',
    left: label(left),
    right: label(right),
    better: betterOf(done(left), done(right)),
    bars: barsOf(done(left), done(right)) ?? undefined,
  };
}

/**
 * Completed meetings between the two teams this season, newest first, from
 * the left team's view: the schedule's pairings with each side's score from
 * start/sit (completed gameweeks only, so a live one is not a meeting yet).
 */
export function meetingsOf(
  schedule: readonly Schemas['ScheduleWeek'][] | undefined,
  leftId: string,
  rightId: string,
  seasons: ReadonlyMap<string, TeamSeason>,
): Meeting[] {
  const l = seasons.get(leftId);
  const r = seasons.get(rightId);
  if (!l || !r) return [];
  const teamId = (o: Schemas['Opponent']) => (o.kind === 'team' ? o.team.id : null);
  const out: Meeting[] = [];
  for (const week of schedule ?? []) {
    const met = week.matchups.some((m) => {
      const ids = [teamId(m.home), teamId(m.away)];
      return ids.includes(leftId) && ids.includes(rightId);
    });
    const mine = l.scores.get(week.gameweek);
    const theirs = r.scores.get(week.gameweek);
    if (!met || mine === undefined || theirs === undefined) continue;
    out.push({
      gameweek: week.gameweek,
      mine,
      theirs,
      result: mine > theirs ? 'W' : mine < theirs ? 'L' : 'D',
    });
  }
  return out.sort((a, b) => b.gameweek - a.gameweek);
}

/** `2-0-1`: the left side's wins, draws and losses in the meetings. */
export function meetingsRecord(meetings: readonly Meeting[]): string {
  const n = (r: Meeting['result']) => meetings.filter((m) => m.result === r).length;
  return `${n('W')}-${n('D')}-${n('L')}`;
}
