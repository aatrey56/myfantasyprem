import {
  FOLLOW_FPL_NOTE,
  followConfirm,
  followSyncLines,
  followsFpl,
  moveFollowStatus,
  moveUndoneText,
  TRADES_IN_APP_NOTE,
  tradeFollowStatus,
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
      message: 'Automatic syncs stop and moves made here stay. You can still re-sync by hand.',
      confirm: 'Stop following',
    });
    expect(followConfirm(true).message).toBe(
      'This league will also follow FPL Draft: each sync makes rosters match FPL Draft, undoing moves made only here.',
    );
  });

  it('never says moves are made in FPL Draft (ADR 0019)', () => {
    for (const text of [FOLLOW_FPL_NOTE, followConfirm(true).message, followConfirm(false).message])
      expect(text).not.toMatch(/made in FPL Draft/);
    expect(FOLLOW_FPL_NOTE).toBe(
      'This league is played here and also follows FPL Draft: each sync makes rosters match FPL Draft, undoing moves made only here.',
    );
  });
});

describe('waiver and free-agent moves made here (ADR 0019)', () => {
  it('labels what became of a move made here', () => {
    expect(moveFollowStatus('executed_in_app')).toEqual({
      label: 'Made here',
      text: 'The next FPL Draft sync keeps it only if FPL Draft has it too.',
      tone: 'accent',
    });
    expect(moveFollowStatus('undone_by_sync')).toMatchObject({ tone: 'loss' });
    expect(moveFollowStatus('confirmed_in_fpl')).toMatchObject({ tone: 'win' });
    expect(moveFollowStatus(null)).toBeNull();
    expect(moveFollowStatus('something_new' as never)).toBeNull();
  });

  it('says in the feed that a sync undid a claim or a signing', () => {
    expect(moveUndoneText('Alpha FC', 'waiver', 'Mbeumo', 'Fernandes')).toBe(
      "Alpha FC — claimed Mbeumo, dropping Fernandes — was undone by the FPL Draft sync: it wasn't made in FPL Draft",
    );
    expect(moveUndoneText('Alpha FC', 'free_agent', 'Mbeumo', 'Fernandes')).toMatch(
      /^Alpha FC — signed Mbeumo, dropping Fernandes — /,
    );
    const ref = (displayName: string) => ({ displayName }) as never;
    expect(
      describeTransaction({
        id: 'txn_2',
        kind: 'waiver',
        occurredAt: '2026-12-12T10:00:00Z',
        gameweek: 15,
        team: { id: 'tm_1', name: 'Alpha FC', managerName: 'M' },
        playerIn: ref('Mbeumo'),
        playerOut: ref('Fernandes'),
        result: { outcome: 'approved' },
        priority: 1,
        sourceState: null,
        followState: 'undone_by_sync',
      }),
    ).toBe(moveUndoneText('Alpha FC', 'waiver', 'Mbeumo', 'Fernandes'));
  });
});

describe('trades in the app (ADR 0019)', () => {
  it('explains trades made here in one line', () => {
    expect(TRADES_IN_APP_NOTE).toBe(
      'Trades are made here. Each FPL Draft sync keeps a trade only if FPL Draft has it too, and undoes it otherwise.',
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
