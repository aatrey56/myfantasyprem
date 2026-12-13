# 0019: Every move in the app in a league that follows FPL Draft

Status: accepted, 2026-12-12. Amends 0018 ("What follow mode switches
off"). Started as a trial of trades only, behind a commissioner setting
(`settings.tradesInApp`, "Allow trades in the app (trial)"); the same day
the owner decided trades in a following league are always made here (the
setting was removed before it reached production), and then that every
move is: the app is the official league during the trial, FPL Draft is
still synced and wins.

## Context

A league that follows FPL Draft (ADR 0018) refused every move FPL Draft
owns. The owner wants the league played here (lineups, waivers, free
agents, trades, team names), while FPL Draft stays the ultimate truth: each
sync makes the league match FPL Draft again and says which moves made here
it kept and which it undid.

## Decision

### Moves

- While a league follows FPL Draft (`League.FollowsFPL()`), every move
  works as in a league played here: lineups, waiver claims (create, change,
  cancel, reorder) and the waiver run (`waivers.RunDue`, the tick), free-
  agent signings and drops, trades (propose, accept, decline, withdraw,
  the veto vote, the commissioner's review; the tick closes offers and
  review windows) and team names. Deadline reminders and the Status
  screen's attention strip are back.
- Still refused with 409 `league-follows-fpl` ("Set in FPL Draft"): the
  league name and the settings FPL Draft owns (`trades.review`,
  `trades.reviewHours`, `trades.vetoThreshold`, `trades.deadlineGameweek`,
  `waivers.order`), which every sync puts back. League settings shows them
  read-only. A team name is allowed although the next applied sync puts
  FPL Draft's back.
- A trade pending on FPL (imported, accepted there) is still FPL's: no
  actions, 409 `pending-on-fpl`.
- A move made here while the league follows FPL Draft is marked
  `executed_in_app`: a trade (`Trade.FollowState`, column
  `trades.follow_state`, migration 31 with `confirmed_by` and
  `follow_notified`) and its feed entry, and the feed entry of a waiver
  claim won or a free-agent move (`Txn.FollowState`, in the entry's
  payload; `followState` on `WaiverTransaction` and `FreeAgentTransaction`).

### Trades and the gameweek lock

Trade buttons always show while the season is in progress. In a league
that follows FPL Draft a trade accepted while the gameweek is locked (its
deadline passed, FPL has not marked it finished or data checked) waits as
`accepted` (no actions, its players count as in a trade); once the
gameweek is over the tick puts it through the league's review (no review:
processed at once; commissioner: approved when the window closes; league
vote: passes unless ceil(threshold x managers not in it) veto it). A
review window that closes while a gameweek is locked waits for it too,
and so does the commissioner's approval of a trade in review (recorded,
the trade stays in review with no actions, and is processed once the
gameweek is over).
Leagues played only here are unchanged (a trade processed after the
trade deadline counts from the next gameweek).

The season's trade deadline (`trades.deadlineGameweek`) still refuses
proposing and accepting after it (409 `trade-deadline`, "Trade deadline
passed: this trade can't be processed."); the app shows the trade buttons
anyway, with that message. A trade that waited for a locked gameweek and
finds the deadline passed once it is over fails
(`trade_deadline_passed`). (Owner asked for "process after"; we chose
refusal plus a clear message, since FPL Draft's own deadline would undo
such a trade anyway.)

### Syncs

FPL Draft wins: each applied sync makes rosters, lineups, the waiver
order and matchups match FPL Draft (Reset, Apply). In a following league
Reset keeps open trades and pending claims made here (checked against the
rosters when they run) and lineups saved for a gameweek after the newest
one FPL Draft's lineups cover (FPL publishes a lineup only when its
gameweek locks). Then it settles every move made here, reading the
league's trades and feed in the sync's transaction, under the league's
lock, so a move made while the sync fetched FPL Draft is settled by that
sync:

- Trades (`mirror.SettleAppTrades`):
  - `confirmed_in_fpl` when FPL Draft lists a processed trade between the
    two teams with the same players (either team offering), processed (at
    the waiver deadline after its acceptance) at or after the trade was
    made here, and not already paired: each FPL trade confirms one trade
    made here, the oldest first, and is recorded on it
    (`trades.confirmed_by`). Without one, when each team holds every
    player the trade gave it. Final. The paired FPL trade is the same
    trade: it is not announced, and the trade list and the feed hide it
    and its entry, showing the trade made here as confirmed.
  - left as is while FPL Draft lists that trade as accepted and not yet
    processed;
  - a trade still open here (offered, accepted and waiting, or in review)
    that FPL Draft processed since its acceptance here (same teams,
    players and directions, not already paired) is processed here as
    `confirmed_in_fpl`, paired with FPL's trade, with a feed entry, and
    announced as itself. The same holds when the app executes a trade
    (no review, the review closing, an approval) that FPL Draft already
    processed: it is confirmed, not failed because the players moved.
  - otherwise `undone_by_sync`, once: a feed entry and a `trade_failed`
    notification to both managers (key `trade:<id>:undone_by_sync`), sent
    right after the verdicts commit; the trade records which verdict's
    notice went out (`trades.follow_notified`), so a later sync (an
    unchanged one too) sends any that did not go.
- Waiver claims won and free-agent moves (`mirror.SettleAppMoves`),
  oldest first: a move is confirmed when FPL Draft's feed lists the same
  move (same team, same players in and out, at or after the move here;
  each FPL entry confirms one). Otherwise the team's moves made here are
  judged as a chain against FPL Draft's rosters: a move is confirmed when
  its team holds the player it brought in (or a later move here let him
  go) and no longer holds the one it let go (or a later move here brought
  him back). Its entry goes with the moves made here and FPL Draft's own
  entry stays. Otherwise it is undone: a feed entry of the same move
  marked `undone_by_sync` at the sync's time, kept by later syncs. Each
  move is settled once (the sync that settles it drops its entry). A
  waiver claim won here waits, kept and unsettled, until FPL Draft has run
  that gameweek's waivers (its feed lists a waiver or free-agent move of
  that gameweek or later, or the gameweek's deadline passed).
- The league's own waiver run here announces its claims; an FPL Draft
  waiver entry the sync imports for the same team, player in and gameweek
  as a waiver entry of that run is marked quiet (`Txn.Quiet`) and not
  announced again. A different result (won here, lost on FPL) is told by
  the undo notice alone.
- Notices are batched: after the commit each manager gets one
  `follow_sync_undone` notification per sync listing their waiver and
  free-agent moves it undid ("The FPL Draft sync undid 3 of your moves:
  …"), keyed by the batch's first entry. Each undone entry records that its
  notice went out (`notified` in the entry's payload); every sync sends
  the ones not sent yet, whatever their age (the key sends each once),
  so one that failed goes later. Undone
  trades keep their own `trade_failed` notice.
- Lineups: no notice per difference. When FPL Draft's lineup for the
  newest gameweek it published replaces a lineup the manager saved here
  (since the league started following, not FPL's own) with a different XI
  or bench order, the manager gets one `follow_sync_undone` notice for that
  gameweek ("Your GW n lineup was replaced by your FPL Draft lineup", key
  per league, team and gameweek). It is sent once after the commit, not
  replayed.
- Settlement never fails or blocks the sync: a panic is logged and leaves
  the verdicts and feed as they were.

## Consequences

- An automatic re-sync only applies when FPL's fingerprint changes (0018),
  so a move made here only stays until FPL Draft next changes the league
  (at the latest its next waiver run); the waiver run here happens at the
  league's own waiver deadline and the `after_waivers` sync settles it.
- Moves made only here are undone by the next applied sync: managers must
  make the same moves in FPL Draft to keep them. The app says so ("This
  league is played here and also follows FPL Draft: each sync makes rosters
  match FPL Draft, undoing moves made only here.").
- Rolling back to an API older than this ADR ignores the columns and the
  entries' marks: its re-syncs drop these moves like any other local move,
  and it refuses the moves again.
- Ending this would need a code change (bring back the 0018 refusals); the
  verdicts and feed entries stay as history.
