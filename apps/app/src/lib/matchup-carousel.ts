import { findMyMatchup, type AnySide } from './matchup';

/**
 * The Match tab's order: every matchup in the gameweek, mine first (it
 * opens on top), the rest in the order the server lists them.
 */
export function carouselOrder<M extends { id: string; home: AnySide; away: AnySide }>(
  matchups: readonly M[],
  myTeamId: string | undefined,
): M[] {
  const mine = findMyMatchup(matchups, myTeamId);
  return mine ? [mine, ...matchups.filter((m) => m.id !== mine.id)] : [...matchups];
}

/** `87%` / `–`. */
export function accuracyLabel(accuracy: number | null | undefined): string {
  return accuracy === null || accuracy === undefined ? '–' : `${Math.round(accuracy * 100)}%`;
}

/** `54.3` / `–`. */
export function averageLabel(average: number | null | undefined): string {
  return average === null || average === undefined ? '–' : average.toFixed(1);
}
