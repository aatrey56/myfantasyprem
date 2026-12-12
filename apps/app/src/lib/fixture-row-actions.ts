import type { Schemas } from '@myfantasyprem/api-client';
import type { Href } from 'expo-router';

import { cardLeagueFor } from './fixture-detail';
import { tradesFollowFpl } from './follow-fpl';
import { findMyMatchup } from './matchup';
import { tradeDeadlinePassed } from './trade';

type Owner = Schemas['FixtureOwner'];

/**
 * Who has a box-score player in the league his row acts in: the league his
 * owner chip and card use (cardLeagueFor: mine first, else the first league
 * that has him, else my first league). Null with no league to act in.
 */
export type RowOwnership =
  | { kind: 'mine'; leagueId: string; teamId: string }
  | { kind: 'other'; leagueId: string; teamId: string; teamName: string }
  | { kind: 'free'; leagueId: string };

export function rowOwnership(
  owners: readonly Owner[],
  fallbackLeague: string | null,
): RowOwnership | null {
  const leagueId = cardLeagueFor(owners, fallbackLeague);
  if (!leagueId) return null;
  const here = owners.filter((o) => o.leagueId === leagueId);
  const mine = here.find((o) => o.mine);
  if (mine) return { kind: 'mine', leagueId, teamId: mine.team.id };
  const other = here[0];
  if (other) return { kind: 'other', leagueId, teamId: other.team.id, teamName: other.team.name };
  return { kind: 'free', leagueId };
}

export type RowActionKey = 'my-matchup' | 'matchup' | 'trade';

export interface RowAction {
  key: RowActionKey;
  label: string;
  /** Read after the label by screen readers. */
  hint: string;
}

/**
 * Whether trade offers can be made in the league now: in season, before
 * the trade deadline, and not trading in FPL Draft (a league that follows
 * it trades there, ADR 0018, unless the trial of ADR 0019 allows trades
 * here). The one place the app decides it.
 */
export function leagueAllowsTrades(
  home: Pick<Schemas['LeagueHome'], 'league' | 'settings' | 'currentGameweek'>,
): boolean {
  return (
    home.league.status === 'in_season' &&
    !tradesFollowFpl(home) &&
    !tradeDeadlinePassed(home.settings.trades.deadlineGameweek, home.currentGameweek.number)
  );
}

/**
 * The team that has the player in the league now, from his league card
 * (null: nobody, so he is not on the team the box score shows).
 */
export function currentOwnerId(detail: Pick<Schemas['PlayerDetail'], 'owner'>): string | null {
  return detail.owner?.id ?? null;
}

/**
 * The long-press menu of a box-score row. A free agent has none: the long
 * press goes straight to him on the league's Players tab. `canTrade`: the
 * league takes offers and he is still on that team (the box score's
 * owners are as of its gameweek).
 */
export function rowActions(
  o: RowOwnership,
  playerName: string,
  { canTrade }: { canTrade: boolean },
): RowAction[] {
  switch (o.kind) {
    case 'mine':
      return [{ key: 'my-matchup', label: 'Go to my matchup', hint: 'Opens your matchup' }];
    case 'other': {
      const matchup: RowAction = {
        key: 'matchup',
        label: 'Go to matchup',
        hint: `Opens ${o.teamName}'s matchup`,
      };
      if (!canTrade) return [matchup];
      return [
        matchup,
        {
          key: 'trade',
          label: `Trade for ${playerName}`,
          hint: `Starts a trade offer to ${o.teamName}`,
        },
      ];
    }
    case 'free':
      return [];
  }
}

/**
 * The team's matchup in gameweek `gw`, else the league's Match tab (no
 * matchup that week, or the list failed to load).
 */
export function matchupHref(
  leagueId: string,
  gw: number,
  matchups: readonly Schemas['MatchupSummary'][] | undefined,
  teamId: string,
): Href {
  const m = matchups ? findMyMatchup(matchups, teamId) : undefined;
  return (
    m ? `/leagues/${leagueId}/matchup/${gw}/${m.id}` : `/leagues/${leagueId}/matchup`
  ) as Href;
}

/** The trade composer with the player picked on the other team's side. */
export function tradeHref(leagueId: string, teamId: string, playerId: string): Href {
  return `/leagues/${leagueId}/players/trades/new?teamId=${teamId}&playerId=${playerId}` as Href;
}

/** The league's Players tab, scrolled to the player and highlighted. */
export function playersFocusHref(leagueId: string, playerId: string): Href {
  return `/leagues/${leagueId}/players?focus=${playerId}` as Href;
}
