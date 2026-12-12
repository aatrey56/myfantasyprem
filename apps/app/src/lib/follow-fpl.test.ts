import {
  followConfirm,
  followSyncLines,
  followsFpl,
  TRADES_IN_APP_LABEL,
  TRADES_IN_APP_NOTE,
  tradeFollowStatus,
  tradesFollowFpl,
  tradesInApp,
  tradeUndoneText,
} from './follow-fpl';
import { describeTransaction } from './activity';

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

describe('trades in the app (ADR 0019)', () => {
  const home = (source: string, followFpl: boolean, trial?: boolean) => ({
    league: { source: source as 'fpl_import' },
    settings: { followFpl, ...(trial === undefined ? {} : { tradesInApp: trial }) },
  });

  it('makes trades here only in a following league with the trial on', () => {
    expect(tradesInApp(home('fpl_import', true, true))).toBe(true);
    expect(tradesFollowFpl(home('fpl_import', true, true))).toBe(false);
    // Off, missing (an older server) or not following: trades are FPL Draft's
    // while following, and the league's own otherwise.
    expect(tradesInApp(home('fpl_import', true, false))).toBe(false);
    expect(tradesFollowFpl(home('fpl_import', true, false))).toBe(true);
    expect(tradesFollowFpl(home('fpl_import', true))).toBe(true);
    expect(tradesInApp(home('fpl_import', false, true))).toBe(false);
    expect(tradesFollowFpl(home('fpl_import', false, true))).toBe(false);
    expect(tradesInApp(home('native', true, true))).toBe(false);
    expect(tradesFollowFpl(undefined)).toBe(false);
  });

  it('explains the trial in one line', () => {
    expect(TRADES_IN_APP_LABEL).toBe('Allow trades in the app (trial)');
    expect(TRADES_IN_APP_NOTE).toBe(
      "Trades made here change rosters in this app only. FPL Draft is still the source of truth: the next sync replaces rosters with FPL Draft's, so make the same trade in FPL Draft to keep it.",
    );
  });

  it('labels what became of a trade made here', () => {
    expect(tradeFollowStatus('executed_in_app')?.label).toBe('Executed in app');
    expect(tradeFollowStatus('confirmed_in_fpl')?.label).toBe('Confirmed in FPL Draft');
    expect(tradeFollowStatus('undone_by_sync')).toMatchObject({
      label: 'Undone by FPL Draft sync',
      tone: 'loss',
    });
    expect(tradeFollowStatus(null)).toBeNull();
    // Open enum: a state this build does not know shows nothing.
    expect(tradeFollowStatus('something_new' as never)).toBeNull();
  });

  it('says in the feed that a sync undid a trade', () => {
    expect(tradeUndoneText('Alpha FC', 'Beta FC')).toBe(
      "Trade between Alpha FC and Beta FC was undone by the FPL Draft sync — it wasn't made in FPL Draft",
    );
    const team = (name: string) => ({ id: 'tm_1', name, managerName: 'M' });
    const player = { displayName: 'P' } as never;
    expect(
      describeTransaction({
        id: 'txn_1',
        kind: 'trade',
        occurredAt: '2026-12-12T10:00:00Z',
        gameweek: 15,
        status: 'processed',
        sourceState: null,
        followState: 'undone_by_sync',
        offeringTeam: team('Alpha FC'),
        receivingTeam: team('Beta FC'),
        offered: [player],
        requested: [player],
      }),
    ).toBe(tradeUndoneText('Alpha FC', 'Beta FC'));
  });
});
