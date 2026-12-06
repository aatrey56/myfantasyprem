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
