# 0018: Imported leagues follow FPL Draft, with automatic re-syncs

Status: accepted, 2026-12-05. Amends 0012 ("Amendment: playable at
once"), builds on 0010 (jobs), 0015 (notifications), 0016 (the FPL
calendar of the shadow checks) and 0017 (commissioner moves).

## Context

The owner's real league is an imported FPL Draft league (ADR 0012).
Everyone keeps playing on the FPL Draft app; this site is to be a live
mirror of it. Since the 2026-10-14 amendment an imported league is "fully
playable" here and is re-synced only when its commissioner asks, so a
re-sync wipes every move made here, and between re-syncs the league drifts
from FPL. What the owner wants instead: nobody can make a move here that
FPL Draft owns, and the league updates from FPL Draft by itself, quietly,
at the moments FPL Draft changes it.

## Decision

### Follow mode is a league setting

- `settings.followFpl` (`league.Settings.FollowFPL`, stored in the
  versioned settings document) says whether an imported league follows FPL
  Draft. `League.FollowsFPL()` is true only for an imported league with the
  setting on; a league made here never follows (409 `not-imported` when a
  commissioner tries, on create or update).
- A new import follows (`mirror.Build` sets it), and **migration 26**
  writes a new settings version with it on for every imported league that
  does not have it; native leagues are untouched. A re-sync keeps the
  league's value, like the waiver order rule and the trade review
  (`mirror.Apply`).
- The key is stored even when off. A server older than follow mode (a
  rollback, or the old API still up during a deploy) saves settings
  without it, which would turn follow mode off with nobody asking: the
  hourly planner (and its run at start) puts the key back for an imported
  league whose newest settings lack it, with the value of the newest
  settings version that has it (on when none has; a commissioner's switch
  off stays off), under the league's lock. Turned back on, the league
  starts following again (below) and an error is logged
  (`league.Postgres.RestoreFollowFPL`; RUNBOOK).
- The commissioner can turn it off (and on again) in League settings; the
  change is a commissioner move (`settings_changed` with `followFpl` before
  and after, "Changed the league to stop following FPL Draft (moves are
  made here)."). Off, the league is the playable league of ADR 0012's
  amendment: moves are made here and re-syncs are manual. Turned back on,
  the next automatic re-sync replaces every move made here since the last
  one (the server forgets the sync fingerprint, below, in the switch's
  transaction: both commit or neither), as a manual
  re-sync would; the app says so before the switch.
- The sync record keeps since when the league follows
  (`mirror_sync.follow_since`, `mirror.Service.StartFollowing`): set by the
  import, by turning follow mode on (with the fingerprint, in the same
  transaction), by the self-check's repair, and by migration 26 (the deploy
  time) for every imported league. FPL's moves from before it are never
  announced (Quiet re-syncs, below).

### What follow mode switches off

> Superseded by ADR 0019 (2026-12-12): every move is made here in a
> following league; only the league name and the settings FPL Draft owns
> are still refused, and the tick runs its waivers and trades. Each applied
> sync settles the moves made here. The rest of this section is history.

FPL Draft owns these, so a following league answers them with 409
`league-follows-fpl` ("This league follows FPL Draft: make this move in FPL
Draft. It shows here after the next sync."), checked by `league.CheckMoves`
under the league lock in each rule service:

- lineups (`PUT .../lineup`): FPL's locked picks arrive with the deadline
  re-sync, and the lineup being edited on FPL is private until then;
- waiver claims: create, change, cancel and reorder;
- free-agent signings and drops;
- trades: propose, accept, decline, withdraw and the league vote; every
  trade's `viewerActions` is empty;
- the commissioner's trade review (approve or veto) — FPL Draft reviews
  its own trades;
- team names and the league name (a re-sync puts FPL's back);
- the settings FPL Draft owns: `trades.review`, `trades.reviewHours`,
  `trades.vetoThreshold`, `trades.deadlineGameweek` and `waivers.order`.
  Sending the current values is no change and is accepted; turning follow
  mode off in the same request is allowed.

Still allowed: everything read-only (team, matchup, players, stats,
trades and their history, the feed, standings, Status), the trade block,
tags and the watchlist (ours, not FPL's), invites, seat and sign-in links,
removing a member, handing over the commissioner role, re-sync, check and
explanations, notification preferences, and the follow switch itself.

The jobs leave a following league to FPL Draft: the tick runs no waiver
run (`waivers.RunDue`) and closes no trade window or expired offer
(`trades.CloseDue`); claims and trades made here before the league
followed wait for the next re-sync, which cancels them with its notice.
Lineup-lock announcements still go out. No deadline reminders (waivers
due, free agency closing, invalid lineup) are sent, and the Status
screen's attention strip (starters without a game or injured, trade
offers, pending claims) is empty: they ask for moves here, and our copy
of a lineup is FPL's last locked one.

The app hides or disables those controls with one sentence, "Moves are
made in FPL Draft. This league updates from it automatically.", shows
"FPL Draft reviews this league's trades" instead of the trade review
setting and the veto vote, and shows when the league last synced.

### Automatic re-syncs

An hourly River job, `fpl_follow_plan` (River's leader, like
`fpl_shadow_plan`), schedules `fpl_follow_sync {leagueId, at, reason,
gameweek, attempt, origin}` jobs (`origin`: a retry's slot reason) for the next 36 hours for every league in season
that follows FPL Draft, from the stored FPL calendar (`mirror.FollowTimes`,
built like the shadow checks' `ShadowTimes`):

| Slot                   | When                                      | Why                                                                                                                                                                                                                                                                           |
| ---------------------- | ----------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `after_trade_deadline` | trade deadline + 10 min (deadline − 48h)  | Offers close; trades accepted on FPL now show as waiting ("Pending on FPL") and vetoes show                                                                                                                                                                                   |
| `after_waivers`        | waiver deadline + 10 min (deadline − 24h) | FPL processes accepted trades, then waivers (RESEARCH §7: "trades process before waivers"; the real league's accepted trade waited for this run, ADR 0012). Retried every 30 min, up to 4 times, until FPL's run is seen                                                      |
| `after_deadline`       | deadline + 10 min                         | Lineups lock; FPL publishes the locked picks soon after                                                                                                                                                                                                                       |
| `safety`               | every 3 hours on the UTC clock            | Catches anything else: a trade processed at another time (other trade modes, a commissioner acting on FPL), a finished gameweek's reordered picks, FPL fixing a past move. Not while matches are on (kickoff − 15 min to kickoff + 2 h 10), nor within 30 min of another slot |

The FPL steps run even while matches are on (they are needed and normally
fall outside matches); safety slots never do, checked again when one runs
(a kickoff may have moved since it was planned), its retries included. Live scores never depend on
a re-sync: the stats poller rescores every 30 s, and a re-sync's rescore is
the same idempotent recompute under the gameweek's scoring lock.

Each job (`mirror.Service.Follow`):

1. Loads the league and stops unless it is in season, follows FPL Draft
   and the operator has not turned re-syncs off for it
   (`FPL_RESYNC_DISABLED_LEAGUES` covers automatic re-syncs too).
2. Takes the league's one pending re-sync (`mirror_sync.pending`, the same
   mark and the same 30-minute staleness rule as the commissioner's
   re-sync and check). If a re-sync is already queued or running, a safety
   slot skips (that one does the work); any other slot, or any slot behind
   a check (which applies nothing) or a crashed job's mark, tries again 10
   minutes later, four times at most; a waiver slot keeps waiting.
3. Reads FPL's five league endpoints (not yet the picks) and compares
   their **fingerprint** with the one stored by the last re-sync (stored
   only while `follow_since` is the one read before the re-sync applied, so
   follow mode turned off and back on meanwhile, which forgot it, keeps it
   forgotten): a hash of
   the league details without match scores and standings (only the
   verification reads those, and they move with every live point),
   element status, draft choices, transactions and trades, the last
   gameweek whose picks are read and which of those gameweeks are not
   finished yet (FPL reorders a gameweek's picks when it finishes, an
   older one finishing late included), all as the picks were read (not
   the world reloaded for the verification). Unchanged: it only records that the league
   still matches FPL (`lastSyncedAt` = now) and writes nothing else — about
   5 requests; it records that under the league's lock, only while the
   league still follows FPL Draft (turned off meanwhile: it skips). Changed: it fetches the picks and re-syncs exactly as the
   commissioner's re-sync does (`refresh`: reset, apply, rescore, verify),
   storing the new fingerprint. A fingerprint is only stored when every
   seat's picks of every gameweek read were public, so missing picks are
   fetched again next time. When a seat's picks of the newest locked
   gameweek are missing (FPL publishes them some minutes after the
   deadline), the deadline's re-sync (and its retries) tries again 10, 20
   and 40 minutes later, matches or not; any other slot only logs the gap
   once (each of its retries would be a full re-sync). Picks FPL never
   published for an older gameweek are logged once.
   Before resetting, it checks under the league's lock that the league
   still follows FPL Draft (turned off meanwhile: it skips and the moves
   made here stay).
4. For a waiver slot, decides whether FPL has run gameweek N's waivers: a
   waiver transaction for N is listed, or FPL's game status says
   `waivers_processed` with `next_event` N (a league where nobody claimed
   has no transactions). If not, it schedules the slot's next try 30
   minutes later (up to four tries per slot, a failed try included).
5. A failure (FPL down, a bad response) is recorded on the sync record
   (`lastError`, `autoSyncFailures`, `retry_at`; the league keeps its
   state) and retried with backoff: 5 min, doubling to 2 h, at most 6 in a
   row; then the next planned slot covers it. A job timeout is such a
   failure. A shutdown, or an error recording a failure, is returned to
   River, which runs the job again (3 attempts at most); the pending mark
   this run took is given back first. Every retry (waivers, busy, picks,
   failure) is recorded as `retry_at`, shown as the next sync.

Jobs are unique by their arguments (River `UniqueOpts{ByArgs}`, completed
jobs included), and the slot's time is in the arguments, so a planner
running hourly, on two instances or after a restart schedules each slot
once (`TestRiverFollowSlotsAreUnique`); retries have deterministic times
too: from the slot's planned time, or from when the job runs if it runs
more than a minute late (so a late job's retries are not in the past and
do not all fire at once). Every step is idempotent: a second re-sync of an unchanged league
finds the same fingerprint, a second apply of the same plan changes
nothing (ADR 0012).

Upstream load: a gameweek has 3 FPL steps (plus up to 4 waiver retries)
and up to 8 safety slots a day, most of them unchanged (5 requests each);
a changed one costs 5 + one request per seat for each unfinished
gameweek's picks. At the FPL client's pace (MinInterval, User-Agent with a
contact, backoff on 429/5xx) that is a few hundred requests a week per
league.

### Quiet re-syncs

- An unchanged re-sync writes nothing to the league, sends no event and
  no notification.
- A re-sync that applies FPL's state sends `league.updated` (the app
  refetches) and tells members about FPL's recent moves, with the
  notification types the same moves made here use: each imported trade
  (waiting, processed or vetoed) as a `trade.updated` change, which the
  notification producer turns into `trade_accepted`, `trade_reviewed`,
  `trade_processed`, `league_trade_processed` or `league_trade_vetoed`
  (keyed per trade and status, so never twice); each FPL waiver
  transaction as a `waiver_result` to its team's manager ("Waiver claim
  won/lost", keyed by the feed entry) and `waivers.processed` for the app.
  A move is news for 72 hours, and only after the league started
  following (`follow_since`: the import, follow mode turned on, the
  deploy of follow mode), so the first re-syncs after the deploy, or after
  the switch, do not announce the last days' moves members saw on FPL. A
  trade accepted before that and processed at a time other than a waiver
  deadline, with no waiver deadline since, can still be announced once; a
  processed trade counts from the waiver deadline that processed it (FPL's
  own times are the offer's and the acceptance's). The moves are read from
  the stored league, not from what this re-sync changed, so the retry of a
  re-sync that failed after applying them still announces them; the keys
  send each once.
- An automatic re-sync writes a notice only when it cancelled something
  (the first one after the league started following), not every few hours.
- Automatic re-syncs are not commissioner moves: only the commissioner's
  own re-sync request is logged (`league_resynced`), so the Status banner
  is not flooded.

### Visibility

`GET /v1/leagues/{id}/sync` adds `nextSyncAt` (the next slot, or a sooner
retry; null when the league does not follow) and `autoSyncFailures`.
`lastSyncedAt` is when the league last matched FPL. The app shows "Last
synced from FPL Draft …" and the next sync to every member, and the
failures with `lastError` to the commissioner.

## Consequences

- The owner's league becomes read-only for moves here after migration 26,
  and its first automatic re-sync (within about three hours of the deploy)
  cancels any open trades and pending claims made here, with a notice.
  Shadow checks (ADR 0016) keep running; with nobody moving here they
  mostly agree.
- A league that moves onto this site later is one switch away; turning
  follow mode off stops the automatic re-syncs, and the commissioner may
  still re-sync by hand.
- The "playable at once" amendment of ADR 0012 still describes a league
  with follow mode off.
- If FPL Draft processes trades at a time none of the slots catch, the
  safety re-sync shows them within three hours (outside matches).
- The fingerprint makes "nothing changed" cheap but not free (5 requests);
  a cheaper signal (an FPL "last updated" stamp) does not exist in the
  public endpoints.
