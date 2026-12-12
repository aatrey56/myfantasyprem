/**
 * A league that follows FPL Draft (ADR 0018): an imported league still
 * played on FPL Draft, mirrored here. Lineups, waiver claims, free agents,
 * trades and the trade review are made there, and the server refuses them
 * here (409 `league-follows-fpl`); automatic re-syncs keep the league up to
 * date. Viewing, the trade block, tags and the watchlist work as anywhere.
 */
import type { Schemas } from '@myfantasyprem/api-client';

import { asSentence } from '@/lib/errors';
import { formatAgo, formatDateTime, formatRelative } from '@/lib/time';

/** The explanation shown where a move would be made. */
export const FOLLOW_FPL_NOTE =
  'Moves are made in FPL Draft. This league updates from it automatically.';
/** Where the trade review settings and the veto vote would be. */
export const FOLLOW_FPL_REVIEW = "FPL Draft reviews this league's trades.";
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
          'Moves will be made in FPL Draft again. The next sync replaces every move made here since the last one.',
        confirm: 'Follow FPL Draft',
      }
    : {
        title: 'Stop following FPL Draft?',
        message:
          'Moves will be made here from now on and automatic syncs stop. You can still re-sync by hand.',
        confirm: 'Stop following',
      };
}

/** The commissioner's switch for the in-app trades trial (ADR 0019). */
export const TRADES_IN_APP_LABEL = 'Allow trades in the app (trial)';
/** The one-line explanation beside the switch and on the trade screens while it is on. */
export const TRADES_IN_APP_NOTE =
  "Trades made here change rosters in this app only. FPL Draft is still the source of truth: the next sync replaces rosters with FPL Draft's, so make the same trade in FPL Draft to keep it.";

type FollowHome =
  | {
      league: Pick<Schemas['LeagueSummary'], 'source'>;
      settings: Pick<Schemas['LeagueSettings'], 'followFpl'> &
        Partial<Pick<Schemas['LeagueSettings'], 'tradesInApp'>>;
    }
  | null
  | undefined;

/**
 * True when a league that follows FPL Draft makes and executes its trades
 * here (the trial of ADR 0019, `settings.tradesInApp`). Every other move
 * stays with FPL Draft.
 */
export function tradesInApp(home: FollowHome): boolean {
  return followsFpl(home) && home?.settings.tradesInApp === true;
}

/** True when trades are made in FPL Draft: the league follows it without the trial. */
export function tradesFollowFpl(home: FollowHome): boolean {
  return followsFpl(home) && !tradesInApp(home);
}

/**
 * What became of a trade executed here while the league follows FPL Draft
 * (`Trade.followState`); null for any other trade or an unknown state.
 */
export function tradeFollowStatus(
  state: Schemas['TradeFollowState'] | null | undefined,
): { label: string; text: string; tone: 'accent' | 'win' | 'loss' } | null {
  switch (state) {
    case 'executed_in_app':
      return {
        label: 'Executed in app',
        text: 'Made in this app only. Make the same trade in FPL Draft to keep it: the next sync replaces rosters with FPL Draft’s.',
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

/** The feed line of a trade an FPL Draft sync undid. */
export function tradeUndoneText(offeringTeam: string, receivingTeam: string): string {
  return `Trade between ${offeringTeam} and ${receivingTeam} was undone by the FPL Draft sync — it wasn't made in FPL Draft`;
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
