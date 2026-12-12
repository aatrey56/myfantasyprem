import { FOCUS_HIGHLIGHT_MS, FOCUS_MAX_PAGES, focusStep } from './player-focus';

describe('focusStep', () => {
  const ids = ['plr_a', 'plr_b', 'plr_c'];

  it("finds the player's row by its index", () => {
    expect(focusStep(ids, 'plr_c', { hasNextPage: true, pages: 1 })).toEqual({
      kind: 'found',
      index: 2,
    });
  });

  it('loads another page while he is not in yet', () => {
    expect(focusStep(ids, 'plr_z', { hasNextPage: true, pages: 1 })).toEqual({ kind: 'more' });
  });

  it('stops when the list ends without him', () => {
    expect(focusStep(ids, 'plr_z', { hasNextPage: false, pages: 1 })).toEqual({
      kind: 'missing',
    });
  });

  it('stops at the page cap', () => {
    expect(focusStep(ids, 'plr_z', { hasNextPage: true, pages: FOCUS_MAX_PAGES })).toEqual({
      kind: 'missing',
    });
    expect(focusStep(ids, 'plr_z', { hasNextPage: true, pages: 2 }, 2)).toEqual({
      kind: 'missing',
    });
  });

  it('stops when a page fails to load (no endless retries)', () => {
    expect(focusStep(ids, 'plr_z', { hasNextPage: true, pages: 1, failed: true })).toEqual({
      kind: 'missing',
    });
    // Already found: the failure does not matter.
    expect(focusStep(ids, 'plr_a', { hasNextPage: true, pages: 1, failed: true })).toEqual({
      kind: 'found',
      index: 0,
    });
  });

  it('highlights for about two seconds', () => {
    expect(FOCUS_HIGHLIGHT_MS).toBe(2000);
  });
});
