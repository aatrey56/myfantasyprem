/** How long a focused row stays highlighted on the Players tab (ms). */
export const FOCUS_HIGHLIGHT_MS = 2000;

/**
 * Pages of the Available list the Players tab loads looking for a focused
 * player before it gives up (40 a page: every unowned player in a season).
 */
export const FOCUS_MAX_PAGES = 20;

/**
 * The next step finding `target` in the rows loaded so far: scroll to his
 * row, load another page, or stop (the list ran out, the page cap, or a
 * page failed to load: the list's own retry stays, the search does not).
 */
export type FocusStep = { kind: 'found'; index: number } | { kind: 'more' } | { kind: 'missing' };

export function focusStep(
  ids: readonly string[],
  target: string,
  { hasNextPage, pages, failed = false }: { hasNextPage: boolean; pages: number; failed?: boolean },
  maxPages = FOCUS_MAX_PAGES,
): FocusStep {
  const index = ids.indexOf(target);
  if (index >= 0) return { kind: 'found', index };
  return hasNextPage && pages < maxPages && !failed ? { kind: 'more' } : { kind: 'missing' };
}
