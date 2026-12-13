/**
 * A league that follows FPL Draft (ADR 0018, 0019): an imported league
 * played here that also follows FPL Draft. Every move (lineups, waiver
 * claims, free agents, trades, team names) is made here; automatic syncs
 * make rosters, lineups, waiver order and matchups match FPL Draft, which
 * wins: each sync confirms a move made here that FPL Draft has too and
 * undoes one it does not (`followState`). FPL Draft owns only the league
 * name and its own settings (trade review and deadline, waiver order).
 */
import type { Schemas } from '@myfantasyprem/api-client';

import { asSentence } from '@/lib/errors';
import { formatAgo, formatDateTime, formatRelative } from '@/lib/time';

/** Where moves are made in a league that follows FPL Draft: what a sync does to them. */
export const FOLLOW_FPL_NOTE =
  'This league is played here and also follows FPL Draft: each sync makes rosters match FPL Draft, undoing moves made only here.';
/** Beside a setting FPL Draft decides (the league name, the waiver order). */
export const SET_IN_FPL = 'Set in FPL Draft';

/** The commissioner's confirmation before turning following off or on. */
export function followConfirm(turnOn: boolean): {
  title: string;
  message: string;
  confirm: string;
} {
  return turnOn
    ? {
        title: 'Follow FPL Draft?',
        message:
          'This league will also follow FPL Draft: each sync makes rosters match FPL Draft, undoing moves made only here.',
        confirm: 'Follow FPL Draft',
      }
    : {
        title: 'Stop following FPL Draft?',
        message: 'Automatic syncs stop and moves made here stay. You can still re-sync by hand.',
        confirm: 'Stop following',
      };
}

/** On the trade screens of a league that follows FPL Draft (ADR 0019). */
export const TRADES_IN_APP_NOTE =
  'Trades are made here. Each FPL Draft sync keeps a trade only if FPL Draft has it too, and undoes it otherwise.';

type FollowStatus = { label: string; text: string; tone: 'accent' | 'win' | 'loss' };

/**
 * What became of a trade executed here while the league follows FPL Draft
 * (`Trade.followState`); null for any other trade or an unknown state.
 */
export function tradeFollowStatus(
  state: Schemas['TradeFollowState'] | null | undefined,
): FollowStatus | null {
  switch (state) {
    case 'executed_in_app':
      return {
        label: 'Executed in app',
        text: 'Made here. The next FPL Draft sync keeps it only if FPL Draft has the same trade.',
        tone: 'accent',
      };
    case 'confirmed_in_fpl':
      return {
        label: 'Confirmed in FPL Draft',
        text: 'FPL Draft has the same trade.',
        tone: 'win',
      };
    case 'undone_by_sync':
      return {
        label: 'Undone by FPL Draft sync',
        text: 'The FPL Draft sync undid this trade: it wasn’t made in FPL Draft.',
        tone: 'loss',
      };
    default:
      return null;
  }
}

/**
 * What became of a waiver claim or free-agent signing made here while the
 * league follows FPL Draft (`followState` on its feed entry); null for any
 * other entry or an unknown state.
 */
export function moveFollowStatus(
  state: Schemas['TradeFollowState'] | null | undefined,
): FollowStatus | null {
  switch (state) {
    case 'executed_in_app':
      return {
        label: 'Made here',
        text: 'The next FPL Draft sync keeps it only if FPL Draft has it too.',
        tone: 'accent',
      };
    case 'confirmed_in_fpl':
      return { label: 'Confirmed in FPL Draft', text: 'FPL Draft has it too.', tone: 'win' };
    case 'undone_by_sync':
      return {
        label: 'Undone by FPL Draft sync',
        text: 'The FPL Draft sync undid this move: it wasn’t made in FPL Draft.',
        tone: 'loss',
      };
    default:
      return null;
  }
}

/** The feed line of a trade an FPL Draft sync undid. */
export function tradeUndoneText(offeringTeam: string, receivingTeam: string): string {
  return `Trade between ${offeringTeam} and ${receivingTeam} was undone by the FPL Draft sync — it wasn't made in FPL Draft`;
}

/**
 * The feed line of a waiver claim or free-agent signing an FPL Draft sync
 * undid; the move reads as the server's notice does ("claimed X, dropping Y").
 */
export function moveUndoneText(
  team: string,
  kind: 'waiver' | 'free_agent',
  playerIn: string,
  playerOut: string,
): string {
  const verb = kind === 'waiver' ? 'claimed' : 'signed';
  return `${team} — ${verb} ${playerIn}, dropping ${playerOut} — was undone by the FPL Draft sync: it wasn't made in FPL Draft`;
}

/** True when the league follows FPL Draft: imported, with `settings.followFpl` on. */
export function followsFpl(
  home:
    | {
        league: Pick<Schemas['LeagueSummary'], 'source'>;
        settings: Pick<Schemas['LeagueSettings'], 'followFpl'>;
      }
    | null
    | undefined,
): boolean {
  return home?.league.source === 'fpl_import' && home.settings.followFpl === true;
}

/**
 * The Status screen's sync lines for a league that follows FPL Draft:
 * when it last matched FPL, when the next automatic sync is due, and (for
 * the commissioner only) automatic syncs failing in a row.
 */
export function followSyncLines(
  sync: Pick<
    Schemas['LeagueSync'],
    'lastSyncedAt' | 'nextSyncAt' | 'autoSyncFailures' | 'lastError'
  >,
  isCommissioner: boolean,
  now = Date.now(),
  timeZone?: string,
): {
  last: string;
  next: { text: string; label: string } | null;
  failure: string | null;
} {
  const last = sync.lastSyncedAt
    ? `Last synced from FPL Draft: ${formatAgo(Date.parse(sync.lastSyncedAt), now, timeZone)}`
    : 'Not synced from FPL Draft yet';
  const nextAt = sync.nextSyncAt ? Date.parse(sync.nextSyncAt) : null;
  const next =
    nextAt === null
      ? null
      : {
          text: `Next sync ${formatRelative(nextAt, now, timeZone)}`,
          label: `Next sync ${formatDateTime(nextAt, now, timeZone)}`,
        };
  const n = sync.autoSyncFailures;
  const failure =
    isCommissioner && n > 0
      ? [
          `Automatic sync failed (${n} in a row)${sync.lastError ? `: ${sync.lastError.trim()}` : ''}`,
          'Retrying automatically.',
        ]
          .map(asSentence)
          .join(' ')
      : null;
  return { last, next, failure };
}
