/**
 * Form: FPL's definition, a player's points per match over his club's
 * matches in the last 30 days ("a player's average score per match,
 * calculated from all matches played by his club in the last 30 days",
 * FPL's help on player form). The server shows FPL's own value as the
 * displayed `form` when the source publishes one (once a match has
 * finished; mid-gameweek it already counts the live gameweek's finished
 * matches), else this rule. `formChange` and the projections' `form` and
 * Expected always use this rule, so a live gameweek moves neither. Pure
 * functions: the MSW mocks compute every `form` with them, mirroring the
 * Go server (server/internal/statuspage: Form, FormAsOf, FormGameweek),
 * which has no published value there. Both test
 * suites run server/internal/statuspage/testdata/form_cases.json: change
 * a rule there and on both sides.
 *
 * - The form gameweek is the season's current gameweek while it is played,
 *   the next once it has finished. The window ends at the kickoff of the
 *   season's latest finished match in a gameweek before it (not the clock,
 *   so form holds still through a break) and holds the matches that kicked
 *   off in the 30 days up to it, so a live gameweek does not move it.
 * - The divisor is the club's matches in the window: a match without
 *   minutes counts 0 points, a double gameweek is two matches, a blank
 *   gameweek none. No match in the window (or none finished yet): no form.
 * - One decimal, halves up.
 */

/** How far back form looks, in milliseconds: 30 days. */
export const FORM_WINDOW_MS = 30 * 24 * 60 * 60 * 1000;

/** A fixture as {@link formAsOf} reads it; kickoff null while undated. */
export interface FormFixture {
  gameweek: number;
  kickoff: string | null;
  over: boolean;
}

/** One finished match of the player's club, with his points (0 if he did not play). */
export interface FormMatch {
  kickoff: string;
  points: number;
}

/** The gameweek form is for, from the season's current gameweek. */
export function formGameweek(current: number, currentFinished: boolean): number {
  return currentFinished ? current + 1 : Math.max(current, 1);
}

/**
 * Where form's window ends for gameweek `formGw`: the latest kickoff of a
 * finished match in a gameweek before it (epoch ms); null when none.
 */
export function formAsOf(fixtures: readonly FormFixture[], formGw: number): number | null {
  let out: number | null = null;
  for (const f of fixtures) {
    if (!f.over || f.kickoff === null || f.gameweek < 1 || f.gameweek >= formGw) continue;
    const k = Date.parse(f.kickoff);
    if (out === null || k > out) out = k;
  }
  return out;
}

/** The form over the 30 days up to `asOf` (epoch ms); null when no match falls in them. */
export function form(matches: readonly FormMatch[], asOf: number): number | null {
  let sum = 0;
  let n = 0;
  for (const m of matches) {
    const k = Date.parse(m.kickoff);
    if (k <= asOf && asOf - k < FORM_WINDOW_MS) {
      sum += m.points;
      n++;
    }
  }
  if (n === 0) return null;
  return Math.round((sum / n) * 10) / 10;
}

/** Form on screen: one decimal, a dash when there is none yet. */
export function formText(f: number | null): string {
  return f === null ? '–' : f.toFixed(1);
}

/** Best form first; no form sorts as 0. */
export function compareForm(a: number | null, b: number | null): number {
  return (b ?? 0) - (a ?? 0);
}
