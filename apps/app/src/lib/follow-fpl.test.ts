import { followConfirm, followSyncLines, followsFpl } from './follow-fpl';

const NOW = Date.parse('2026-10-14T12:00:00Z');
const ago = (min: number) => new Date(NOW - min * 60_000).toISOString();
const ahead = (min: number) => new Date(NOW + min * 60_000).toISOString();

const sync = (over: Partial<Parameters<typeof followSyncLines>[0]> = {}) => ({
  lastSyncedAt: ago(12),
  nextSyncAt: ahead(40),
  autoSyncFailures: 0,
  lastError: null,
  ...over,
});

describe('followsFpl', () => {
  const home = (source: string, followFpl: boolean) => ({
    league: { source: source as 'fpl_import' },
    settings: { followFpl },
  });

  it('is true only for an imported league with followFpl on', () => {
    expect(followsFpl(home('fpl_import', true))).toBe(true);
    expect(followsFpl(home('fpl_import', false))).toBe(false);
    // A native league never follows, whatever the flag says.
    expect(followsFpl(home('native', true))).toBe(false);
    // Unknown sources (open enum) and no data yet: not following.
    expect(followsFpl(home('something_new', true))).toBe(false);
    expect(followsFpl(undefined)).toBe(false);
    expect(followsFpl(null)).toBe(false);
  });
});

describe('followSyncLines', () => {
  it('says when the league last matched FPL Draft and when the next sync is', () => {
    const lines = followSyncLines(sync(), false, NOW, 'UTC');
    expect(lines.last).toBe('Last synced from FPL Draft: 12m ago');
    expect(lines.next).toEqual({
      text: 'Next sync in 40m',
      label: 'Next sync Wed 14 Oct, 12:40',
    });
    expect(lines.failure).toBeNull();
  });

  it('has no next line once automatic syncs stop, and says so before the first sync', () => {
    const lines = followSyncLines(sync({ nextSyncAt: null, lastSyncedAt: null }), true, NOW);
    expect(lines.last).toBe('Not synced from FPL Draft yet');
    expect(lines.next).toBeNull();
  });

  it('tells the commissioner, and only the commissioner, about failing automatic syncs', () => {
    const failing = sync({ autoSyncFailures: 3, lastError: 'FPL Draft did not answer' });
    expect(followSyncLines(failing, true, NOW).failure).toBe(
      'Automatic sync failed (3 in a row): FPL Draft did not answer. Retrying automatically.',
    );
    expect(followSyncLines(failing, false, NOW).failure).toBeNull();
    // Without a reason the line still reads as one sentence.
    expect(followSyncLines(sync({ autoSyncFailures: 1 }), true, NOW).failure).toBe(
      'Automatic sync failed (1 in a row). Retrying automatically.',
    );
  });
});

describe('followConfirm', () => {
  it('words turning following off and on', () => {
    expect(followConfirm(false)).toEqual({
      title: 'Stop following FPL Draft?',
      message:
        'Moves will be made here from now on and automatic syncs stop. You can still re-sync by hand.',
      confirm: 'Stop following',
    });
    expect(followConfirm(true).message).toBe(
      'Moves will be made in FPL Draft again. The next sync replaces every move made here since the last one.',
    );
  });
});
