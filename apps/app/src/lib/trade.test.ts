import type { Schemas } from '@myfantasyprem/api-client';

import {
  checkTrade,
  emptyTradesCopy,
  pendingOnFPL,
  positionSummary,
  sidesFor,
  presetVetoThreshold,
  splitTrades,
  togglePlayer,
  tradeBucket,
  tradeStatusLabel,
  vetoControl,
  vetoesNeeded,
  vetoTally,
  vetoThresholdPercent,
  vetoThresholdText,
  voteLabel,
} from './trade';

const p = (id: string, position: string) => ({ id, position: position as Schemas['Position'] });

describe('checkTrade', () => {
  it('accepts equal sides with matching positions', () => {
    expect(checkTrade([p('a', 'MID'), p('b', 'DEF')], [p('c', 'DEF'), p('d', 'MID')])).toEqual({
      ok: true,
      problems: [],
    });
  });

  it('needs a player on each side', () => {
    const r = checkTrade([], []);
    expect(r.ok).toBe(false);
    expect(r.problems).toEqual([
      'Pick at least one of your players to give.',
      'Pick at least one of their players to get.',
    ]);
  });

  it('needs the same number each way', () => {
    expect(checkTrade([p('a', 'MID')], [p('c', 'MID'), p('d', 'MID')]).problems).toEqual([
      'Both sides must move the same number of players: you give 1, you get 2.',
    ]);
  });

  it('needs matching positions, and names them', () => {
    expect(
      checkTrade([p('a', 'GKP'), p('b', 'MID')], [p('c', 'MID'), p('d', 'FWD')]).problems,
    ).toEqual([
      'Positions must match so both squads stay legal: you give 1 GK, 1 MID, you get 1 MID, 1 FWD.',
    ]);
  });

  it('caps each side at five and the message at 280 characters', () => {
    const six = ['a', 'b', 'c', 'd', 'e', 'f'].map((id) => p(id, 'MID'));
    const sixMore = ['g', 'h', 'i', 'j', 'k', 'l'].map((id) => p(id, 'MID'));
    expect(checkTrade(six, sixMore).problems).toContain(
      'A trade moves at most 5 players each way.',
    );
    expect(checkTrade([p('a', 'MID')], [p('b', 'MID')], 'x'.repeat(281)).problems).toEqual([
      'Keep the message to 280 characters.',
    ]);
  });

  it('toggles players in and out, keeping pick order', () => {
    const a = p('a', 'MID');
    const b = p('b', 'DEF');
    expect(togglePlayer(togglePlayer([], a), b)).toEqual([a, b]);
    expect(togglePlayer([a, b], a)).toEqual([b]);
  });

  it('summarises positions GK→FWD', () => {
    expect(positionSummary([p('a', 'FWD'), p('b', 'GKP'), p('c', 'FWD')])).toBe('1 GK, 2 FWD');
    expect(positionSummary([])).toBe('nobody');
  });
});

describe('trade inbox', () => {
  const team = (id: string) => ({ id, name: id, managerName: id });
  const trade = (status: string, from: string, to: string) =>
    ({
      status,
      offeringTeam: team(from),
      receivingTeam: team(to),
      offered: [{ id: 'o' }],
      requested: [{ id: 'r' }],
    }) as unknown as Schemas['Trade'];

  it('buckets offers to me, from me, reviews and history', () => {
    expect(tradeBucket(trade('offered', 'x', 'me'), 'me')).toBe('incoming');
    expect(tradeBucket(trade('offered', 'me', 'x'), 'me')).toBe('outgoing');
    expect(tradeBucket(trade('in_review', 'x', 'y'), 'me')).toBe('review');
    expect(tradeBucket(trade('in_review', 'me', 'y'), 'me')).toBe('review');
    for (const s of ['processed', 'declined', 'withdrawn', 'expired', 'vetoed', 'failed', 'new']) {
      expect(tradeBucket(trade(s, 'me', 'y'), 'me')).toBe('history');
    }
  });

  it('shows what I give and get from either side', () => {
    expect(sidesFor(trade('offered', 'x', 'me'), 'me')).toMatchObject({
      me: { id: 'me' },
      give: [{ id: 'r' }],
      get: [{ id: 'o' }],
    });
    expect(sidesFor(trade('offered', 'me', 'x'), 'me')).toMatchObject({
      give: [{ id: 'o' }],
      get: [{ id: 'r' }],
    });
  });

  it('labels statuses and tolerates unknown ones', () => {
    expect(tradeStatusLabel('vetoed')).toEqual({ label: 'Vetoed', tone: 'loss' });
    expect(tradeStatusLabel('mystery').label).toBe('Unknown');
    // A trade pending on FPL waits for FPL.
    expect(tradeStatusLabel('in_review')).toEqual({ label: 'In review', tone: 'warning' });
    expect(tradeStatusLabel('in_review', true)).toEqual({
      label: 'Pending on FPL',
      tone: 'warning',
    });
    expect(tradeStatusLabel('processed', true).label).toBe('Processed');
  });

  it('reads a trade in review with no review window as pending on FPL', () => {
    const review = {
      mode: 'commissioner',
      endsAt: null,
      vetoVotes: 0,
      allowVotes: 0,
      votesNeeded: null,
      myVote: null,
      decidedBy: null,
    } satisfies Schemas['TradeReviewState'];
    expect(pendingOnFPL({ status: 'in_review', review })).toBe(true);
    expect(
      pendingOnFPL({ status: 'in_review', review: { ...review, endsAt: '2026-10-15T12:00:00Z' } }),
    ).toBe(false);
    expect(pendingOnFPL({ status: 'processed', review })).toBe(false);
    expect(pendingOnFPL({ status: 'in_review', review: null })).toBe(false);
  });
});

describe('voteLabel', () => {
  it('reads the wire value allow as Uphold', () => {
    expect(voteLabel('veto')).toBe('Veto');
    expect(voteLabel('allow')).toBe('Uphold');
    expect(voteLabel('withdraw')).toBe('Withdraw veto');
    expect(voteLabel('abstain')).toBe('abstain');
  });
});

describe('vetoControl', () => {
  const now = Date.parse('2026-10-13T12:00:00Z');
  const base = (myVote: Schemas['TradeVote'] | null, endsAt = '2026-10-14T12:00:00Z') => ({
    status: 'in_review' as const,
    viewerActions: ['vote'] as Schemas['TradeAction'][],
    review: {
      mode: 'league_vote',
      endsAt,
      vetoVotes: 0,
      allowVotes: 0,
      votesNeeded: 4,
      myVote,
      decidedBy: null,
    } satisfies Schemas['TradeReviewState'],
  });

  it('offers a veto, then its withdrawal once I have vetoed', () => {
    expect(vetoControl(base(null), now)).toBe('veto');
    expect(vetoControl(base('veto'), now)).toBe('withdraw');
    // An older client's "uphold" ballot can still be turned into a veto.
    expect(vetoControl(base('allow'), now)).toBe('veto');
  });

  it('offers nothing to someone who may not vote, after the window, or on a decided trade', () => {
    expect(vetoControl({ ...base(null), viewerActions: [] }, now)).toBeNull();
    expect(vetoControl(base(null, '2026-10-13T12:00:00Z'), now)).toBeNull();
    expect(vetoControl(base('veto', '2026-10-13T11:59:00Z'), now)).toBeNull();
    expect(vetoControl({ ...base(null), status: 'vetoed' }, now)).toBeNull();
    expect(vetoControl({ ...base(null), review: null }, now)).toBeNull();
  });
});

describe('veto votes', () => {
  it('counts votes against what blocks the trade', () => {
    expect(vetoTally({ vetoVotes: 1, votesNeeded: 4 })).toBe('1 of 4 veto votes');
    expect(vetoTally({ vetoVotes: 0, votesNeeded: 1 })).toBe('0 of 1 veto vote');
    expect(vetoTally({ vetoVotes: 2, votesNeeded: null })).toBe('2 of ? veto votes');
  });

  it('rounds the managers outside a trade up, as the server does', () => {
    // A third of 10 managers outside the trade is 4 (3.33 rounded up); of 9 it is 3, even after a float32.
    expect(vetoesNeeded(1 / 3, 12)).toBe(4);
    expect(vetoesNeeded(1 / 3, 11)).toBe(3);
    expect(vetoesNeeded(Math.fround(1 / 3), 11)).toBe(3);
    expect(vetoesNeeded(0.5, 12)).toBe(5);
    expect(vetoesNeeded(0.25, 10)).toBe(2);
    // At least one veto, even with nobody outside the trade to cast it.
    expect(vetoesNeeded(1 / 3, 2)).toBe(1);
  });

  it('recognises a preset through a float32, and keeps a custom threshold as it is', () => {
    expect(presetVetoThreshold(0.3333333432674408)).toBe(1 / 3);
    expect(presetVetoThreshold(Math.fround(2 / 3))).toBe(2 / 3);
    expect(presetVetoThreshold(0.5)).toBe(0.5);
    expect(presetVetoThreshold(0.6)).toBeNull();
    expect(presetVetoThreshold(0.4000000059604645)).toBeNull();
    expect(vetoThresholdPercent(0.4000000059604645)).toBe('40%');
    expect(vetoThresholdPercent(0.375)).toBe('37.5%');
  });

  it('counts the managers the server counts: the league now, or a full league before it exists', () => {
    expect(vetoThresholdText(1 / 3, 12)).toBe(
      'In a full league of 12, 4 of the 10 managers outside a trade must veto it to block it.',
    );
    // 12 seats, 9 with a manager: the server counts the 7 outside a trade.
    expect(vetoThresholdText(1 / 3, 12, 9)).toBe(
      'With 9 managers, 3 of the 7 outside a trade must veto it to block it.',
    );
    // A custom 60% of 10 is 6; snapped to the nearest preset (two thirds) it would read 7.
    expect(vetoThresholdText(0.6, 12, 12)).toBe(
      'With 12 managers, 6 of the 10 outside a trade must veto it to block it.',
    );
  });
});

describe('splitTrades', () => {
  const team = (id: string) => ({ id, name: id, managerName: id });
  const trade = (id: string, status: string, createdAt: string, from: string, to: string) =>
    ({
      id,
      status,
      createdAt,
      offeringTeam: team(from),
      receivingTeam: team(to),
    }) as unknown as Schemas['Trade'];

  it('puts every open trade in one Active list, newest first, and decided ones in Past', () => {
    const trades = [
      trade('t1', 'offered', '2026-10-10T09:00:00Z', 'me', 'b'),
      trade('t2', 'processed', '2026-10-12T09:00:00Z', 'a', 'me'),
      trade('t3', 'offered', '2026-10-14T09:00:00Z', 'a', 'me'),
      trade('t4', 'in_review', '2026-10-12T09:00:00Z', 'a', 'b'),
      trade('t5', 'declined', '2026-10-09T09:00:00Z', 'me', 'a'),
    ];
    const { active, past } = splitTrades(trades, 'me');
    expect(active.map((t) => t.id)).toEqual(['t3', 't4', 't1']);
    expect(past.map((t) => t.id)).toEqual(['t2', 't5']);
  });
});

describe('emptyTradesCopy', () => {
  it('asks for a proposal only where trades are made here', () => {
    expect(emptyTradesCopy('active', false).body).toMatch(/Propose one with Trade/);
    const follow = emptyTradesCopy('active', true).body;
    expect(follow).not.toMatch(/Propose/);
    expect(follow).toMatch(/made in FPL Draft/);
    expect(emptyTradesCopy('history', true).title).toBe('No past trades');
  });
});
