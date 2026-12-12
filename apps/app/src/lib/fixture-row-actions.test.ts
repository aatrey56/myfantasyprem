import type { Schemas } from '@myfantasyprem/api-client';

import {
  matchupHref,
  playersFocusHref,
  rowActions,
  rowOwnership,
  tradeHref,
} from './fixture-row-actions';

const owner = (league: string, team: string, mine = false): Schemas['FixtureOwner'] => ({
  leagueId: league,
  leagueName: `League ${league}`,
  team: { id: `tm_${team}`, name: team, managerName: 'X' },
  mine,
});

const side = (id: string) => ({
  kind: 'team' as const,
  team: { id, name: id, managerName: 'X' },
  points: 0,
});
const summary = (id: string, home: string, away: string) =>
  ({ id, gameweek: 7, state: 'live', home: side(home), away: side(away) }) as never;

describe('rowOwnership', () => {
  it('is mine in the league where I have him, ahead of other owners', () => {
    expect(rowOwnership([owner('lg_a', 'Rivals'), owner('lg_b', 'Mine', true)], 'lg_a')).toEqual({
      kind: 'mine',
      leagueId: 'lg_b',
      teamId: 'tm_Mine',
    });
  });

  it("is the other manager's in the first league that has him (the chip's league)", () => {
    expect(rowOwnership([owner('lg_b', 'Rivals'), owner('lg_a', 'Others')], 'lg_a')).toEqual({
      kind: 'other',
      leagueId: 'lg_b',
      teamId: 'tm_Rivals',
      teamName: 'Rivals',
    });
  });

  it('is a free agent in my first league when no team of my leagues has him', () => {
    expect(rowOwnership([], 'lg_a')).toEqual({ kind: 'free', leagueId: 'lg_a' });
  });

  it('is null with no league to act in', () => {
    expect(rowOwnership([], null)).toBeNull();
  });
});

describe('rowActions', () => {
  it('offers my own player only my matchup', () => {
    const a = rowActions({ kind: 'mine', leagueId: 'lg_a', teamId: 'tm_m' }, 'B. Saka');
    expect(a.map((x) => [x.key, x.label])).toEqual([['my-matchup', 'Go to my matchup']]);
  });

  it("offers another manager's player his matchup and a trade", () => {
    const a = rowActions(
      { kind: 'other', leagueId: 'lg_a', teamId: 'tm_r', teamName: 'Rivals' },
      'B. Saka',
    );
    expect(a.map((x) => [x.key, x.label])).toEqual([
      ['matchup', 'Go to matchup'],
      ['trade', 'Trade for B. Saka'],
    ]);
    expect(a.map((x) => x.hint)).toEqual([
      "Opens Rivals's matchup",
      'Starts a trade offer to Rivals',
    ]);
  });

  it('has no menu for a free agent (the long press opens Players)', () => {
    expect(rowActions({ kind: 'free', leagueId: 'lg_a' }, 'B. Saka')).toEqual([]);
  });
});

describe('hrefs', () => {
  const matchups = [summary('mu_1', 'tm_a', 'tm_b'), summary('mu_2', 'tm_c', 'tm_d')];

  it('goes to the matchup with the team on either side', () => {
    expect(matchupHref('lg_x', 7, matchups, 'tm_d')).toBe('/leagues/lg_x/matchup/7/mu_2');
    expect(matchupHref('lg_x', 7, matchups, 'tm_a')).toBe('/leagues/lg_x/matchup/7/mu_1');
  });

  it("falls back to the Match tab without the team's matchup or the list", () => {
    expect(matchupHref('lg_x', 7, matchups, 'tm_z')).toBe('/leagues/lg_x/matchup');
    expect(matchupHref('lg_x', 7, undefined, 'tm_a')).toBe('/leagues/lg_x/matchup');
  });

  it('opens the trade composer with the team and player picked', () => {
    expect(tradeHref('lg_x', 'tm_r', 'plr_1')).toBe(
      '/leagues/lg_x/players/trades/new?teamId=tm_r&playerId=plr_1',
    );
  });

  it('focuses the player on the Players tab', () => {
    expect(playersFocusHref('lg_x', 'plr_1')).toBe('/leagues/lg_x/players?focus=plr_1');
  });
});
