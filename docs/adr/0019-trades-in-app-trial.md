# 0019: Trades in the app in a league that follows FPL Draft

Status: accepted, 2026-12-12. Amends 0018 ("What follow mode switches
off"). Started as a trial behind a commissioner setting
(`settings.tradesInApp`, "Allow trades in the app (trial)"); the same day
the owner decided trades in a following league are always made here, and
the setting was removed before it reached production.

## Context

A league that follows FPL Draft (ADR 0018) refuses every move FPL Draft
owns, trades included. The owner wants trades made here, executed here,
while FPL Draft stays the ultimate truth.

## Decision

- No setting: while a league follows FPL Draft (`League.FollowsFPL()`),
  propose, accept, decline, withdraw, the veto vote and the commissioner's
  review work as in a league played here, under the league's trade
  settings (which FPL Draft still owns: they stay refused as changes, and
  League settings shows them read-only, "Set in FPL Draft"), and the tick
  closes offers and review windows (`trades.CloseDue`). Lineups, waivers,
  free agents and names stay refused (`league-follows-fpl`). A trade
  pending on FPL (imported, accepted there) is still FPL's: no actions,
  409 `pending-on-fpl`. The Trades screen says: "Trades made here change
  rosters in this app only. FPL Draft is still the source of truth: the
  next sync replaces rosters with FPL Draft's, so make the same trade in
  FPL Draft to keep it."
- The API has no `tradesInApp` in `LeagueSettings` or the settings update
  (removed from the contract; a stored `tradesInApp` in a league's settings
  JSON is ignored). No migration: the trial's flag lived in that JSON.
- A trade executed here while the league follows FPL Draft is marked
  `executed_in_app` (`Trade.FollowState`, column `trades.follow_state`,
  migration 31 with `confirmed_by` and `follow_notified`), and so is its
  feed entry.
- Syncs are unchanged: FPL Draft wins. A re-sync keeps these trades and
  their feed entries instead of dropping them as local moves, and keeps
  open trades made here open while the league follows FPL Draft (they are checked
  against the rosters when they execute). After it applies FPL's rosters,
  `mirror.SettleAppTrades` decides each `executed_in_app` (or earlier
  undone) trade, comparing player sets per team. It reads the league's
  trades in the sync's transaction, under the league's lock, so a trade
  executed while the sync fetched FPL Draft is settled by that sync.
  - `confirmed_in_fpl` when FPL Draft lists a processed trade between the
    two teams with the same players (either team offering), processed (at
    the waiver deadline after its acceptance) at or after the trade was
    made here, and not already paired: each FPL trade confirms one trade
    made here, the oldest first, and is recorded on it
    (`trades.confirmed_by`). Without one, when each team holds every
    player the trade gave it. Final. The paired FPL trade is the same
    trade: it is not announced ("Trade processed", "Trade in your
    league"), and the trade list and the feed hide it and its entry,
    showing the trade made here as confirmed.
  - left as is while FPL Draft lists that trade as accepted and not yet
    processed;
  - otherwise `undone_by_sync`, once: a feed entry (a trade entry with
    `followState: undone_by_sync`, "Trade between X and Y was undone by the
    FPL Draft sync — it wasn't made in FPL Draft") and a `trade_failed`
    notification to both managers (key `trade:<id>:undone_by_sync`).
    The notices go right after the verdicts commit; the trade records
    which verdict's notice went out (`trades.follow_notified`), so a sync
    (an unchanged one too) sends any an earlier sync failed to send or
    died before sending, and the key sends each once.
    It never fails the sync: a panic is logged and leaves the verdicts as
    they were.

## Consequences

- An automatic re-sync only applies when FPL's fingerprint changes (0018),
  so a trade made here only in the app stays until FPL Draft next changes
  the league (at the latest its next waiver run).
- Rolling back to an API older than this ADR ignores the columns: its
  re-syncs drop these trades like any other local move.
- Open trades made here before a league started following FPL Draft now
  carry on (the tick closes them) instead of waiting for the next re-sync.
- Ending trades in the app would need a code change (bring back the 0018
  refusal for trades); the verdicts and feed entries stay as history.
