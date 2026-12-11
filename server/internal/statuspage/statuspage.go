// Package statuspage computes the league Status page (GET
// /v1/leagues/{leagueId}/status): what needs the caller's attention, the
// change in their league position, the best available players by form,
// and the latest injuries and suspensions. It mirrors the MSW mock
// (apps/app/src/mocks/status.ts) and is pure: no I/O, no clocks. httpapi
// gathers the inputs and maps the results to the contract.
package statuspage

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// UpcomingWeeks is how many gameweeks of fixtures a top available player
// shows.
const UpcomingWeeks = 3

// TopPerPosition is how many available players each position lists.
const TopPerPosition = 10

// FormWindow is how far back form looks: 30 days, as FPL's own form
// ("a player's average score per match, calculated from all matches
// played by his club in the last 30 days", FPL's help on player form).
const FormWindow = 30 * 24 * time.Hour

// FormGameweek is the gameweek form is for: the season's current gameweek
// (FPL's, the one whose deadline passed last) while it is being played,
// the next one once it has finished. Before the season it is gameweek 1;
// after gameweek 38 has finished, 39. The computed form counts the
// finished matches of the gameweeks before it, so a live gameweek's results
// do not move it (FPL's published form, which httpapi displays, does count
// them).
func FormGameweek(current int, currentFinished bool) int {
	if currentFinished {
		return current + 1
	}
	return max(current, 1)
}

// FormFixture is a fixture as FormAsOf reads it. Kickoff is nil while it
// has no date.
type FormFixture struct {
	Gameweek int
	Kickoff  *time.Time
	Over     bool
}

// FormAsOf is the moment form's window ends for gameweek formGW: the
// kickoff of the season's latest finished match in a gameweek before it.
// Anchoring on the last match, not the clock, keeps form still through an
// international break, as FPL's (it is recomputed when matches are
// played). ok is false when no match has finished: there is no form yet.
func FormAsOf(fixtures []FormFixture, formGW int) (asOf time.Time, ok bool) {
	for _, f := range fixtures {
		if f.Over && f.Kickoff != nil && f.Gameweek >= 1 && f.Gameweek < formGW && (!ok || f.Kickoff.After(asOf)) {
			asOf, ok = *f.Kickoff, true
		}
	}
	return asOf, ok
}

// FormMatch is one finished match form counts for a player: one of his
// club's (the caller adds any he played for a former club) with his
// points in it, 0 when he did not play.
type FormMatch struct {
	Kickoff time.Time
	Points  int
}

// Form is FPL's form, computed: the player's points per match over the
// matches that kicked off in the FormWindow ending at asOf (later than
// asOf minus 30 days, not later than asOf), rounded to one decimal (halves
// up, as JavaScript's Math.round). The divisor is his club's matches in
// the window, so a match without minutes counts as 0 points, a double
// gameweek counts as two matches and a blank gameweek as none. ok is false
// when the window holds no match. httpapi displays FPL's published value
// when the source gives one (stats.Player.FPLForm) and a match has
// finished, mid-gameweek too; this is the rule without it (demo data,
// mocks) and the only one derived numbers use (Expected points,
// formChange), so their windows meet and a live gameweek moves neither.
func Form(matches []FormMatch, asOf time.Time) (form float64, ok bool) {
	sum, n := 0, 0
	for _, m := range matches {
		if !m.Kickoff.After(asOf) && asOf.Sub(m.Kickoff) < FormWindow {
			sum += m.Points
			n++
		}
	}
	if n == 0 {
		return 0, false
	}
	return math.Floor(float64(sum)/float64(n)*10+0.5) / 10, true
}

// RankChange is how many places a team moved: positive is up. before and
// after are its ranks (1 = top) before and after the last completed
// gameweek.
func RankChange(before, after int) int { return before - after }

// Attention item kinds and severities (StatusAttentionItem).
const (
	KindStartersWithoutFixture = "starters_without_fixture"
	KindInjuredStarters        = "injured_starters"
	KindTradeOffers            = "trade_offers"
	KindPendingWaivers         = "pending_waivers"

	SeverityCritical = "critical"
	SeverityWarning  = "warning"
	SeverityInfo     = "info"
)

// Starter is one of the caller's starters for the next gameweek.
type Starter struct {
	// Flagged: injured, suspended, doubtful or otherwise not available.
	Flagged bool
	// Fixtures is how many matches his club plays in the gameweek.
	Fixtures int
}

// AttentionInput is what the attention strip looks at.
type AttentionInput struct {
	// Gameweek is the next gameweek, the one lineups are set for.
	Gameweek int
	Starters []Starter
	// TradeOffers counts offers the caller can accept.
	TradeOffers int
	// PendingClaims counts the caller's waiver claims waiting for a run.
	PendingClaims int
}

// AttentionItem is one entry of the strip. Gameweek is 0 when the item is
// not about one.
type AttentionItem struct {
	Kind     string
	Severity string
	Message  string
	Count    int
	Gameweek int
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// Attention lists what needs the caller, most urgent first: starters with
// no game, injured or doubtful starters, trade offers, pending claims.
// Kinds with nothing to report are left out.
func Attention(in AttentionInput) []AttentionItem {
	blank, flagged := 0, 0
	for _, s := range in.Starters {
		if s.Fixtures == 0 {
			blank++
		}
		if s.Flagged {
			flagged++
		}
	}
	gw := strconv.Itoa(in.Gameweek)
	out := []AttentionItem{}
	if blank > 0 {
		out = append(out, AttentionItem{
			Kind: KindStartersWithoutFixture, Severity: SeverityCritical, Count: blank, Gameweek: in.Gameweek,
			Message: strconv.Itoa(blank) + plural(blank, " starter has", " starters have") + " no game in GW " + gw,
		})
	}
	if flagged > 0 {
		out = append(out, AttentionItem{
			Kind: KindInjuredStarters, Severity: SeverityWarning, Count: flagged, Gameweek: in.Gameweek,
			Message: strconv.Itoa(flagged) + plural(flagged, " starter is", " starters are") + " injured or doubtful",
		})
	}
	if n := in.TradeOffers; n > 0 {
		out = append(out, AttentionItem{
			Kind: KindTradeOffers, Severity: SeverityWarning, Count: n,
			Message: strconv.Itoa(n) + plural(n, " trade offer", " trade offers") + " waiting for you",
		})
	}
	if n := in.PendingClaims; n > 0 {
		out = append(out, AttentionItem{
			Kind: KindPendingWaivers, Severity: SeverityInfo, Count: n, Gameweek: in.Gameweek,
			Message: strconv.Itoa(n) + plural(n, " waiver claim", " waiver claims") + " pending",
		})
	}
	return out
}

// Available is a player who is not on a team in the league.
type Available struct {
	ID          string
	Position    string
	Form        float64
	TotalPoints int
}

// TopAvailable ranks available players by form, then season points, then
// id, and keeps the first TopPerPosition of each position, in that overall
// order: the first ten are the overall top ten.
func TopAvailable(players []Available) []Available {
	ranked := slices.Clone(players)
	slices.SortFunc(ranked, func(a, b Available) int {
		return cmp.Or(cmp.Compare(b.Form, a.Form), cmp.Compare(b.TotalPoints, a.TotalPoints), cmp.Compare(a.ID, b.ID))
	})
	seen := map[string]int{}
	out := []Available{}
	for _, p := range ranked {
		if seen[p.Position] < TopPerPosition {
			out = append(out, p)
		}
		seen[p.Position]++
	}
	return out
}

// Upcoming is the gameweeks a top available player's fixtures are listed
// for: the next UpcomingWeeks from next, never past gameweek 38.
func Upcoming(next int) []int {
	var out []int
	for gw := max(next, 1); gw <= 38 && len(out) < UpcomingWeeks; gw++ {
		out = append(out, gw)
	}
	return out
}

// Availability values (PlayerAvailability).
const (
	AvailabilityAvailable = "available"
	AvailabilityDoubtful  = "doubtful"
)

// Flagged is a player whose availability is not "available".
type Flagged struct {
	ID           string
	Name         string
	Availability string
	// NewsAt is when his injury or availability news was added; nil when
	// unknown (treated as old).
	NewsAt *time.Time
	// Owned: a team in the league owns him.
	Owned bool
	// Minutes played this season.
	Minutes int
}

// MatchLength is how long after kickoff a match counts as over when a
// gameweek's end is derived from its last kickoff.
const MatchLength = 2 * time.Hour

// GameweekEnd is when a gameweek ended: MatchLength after its latest
// kickoff. ok is false without any kickoff.
func GameweekEnd(kickoffs []time.Time) (end time.Time, ok bool) {
	for _, k := range kickoffs {
		if !ok || k.After(end) {
			end, ok = k, true
		}
	}
	if ok {
		end = end.Add(MatchLength)
	}
	return end, ok
}

// LatestInjuries is the Status page's injury list, as FPL Draft's "Latest
// Injuries & Suspensions": the flagged players whose news was added after
// since (the end of the last finished gameweek; the zero time before any
// has finished, which keeps every player with a news time). Players with
// older news, or none, are left out. Players owned in the league come
// first, then the rest; each group by season minutes, most first, then
// out before doubtful, then name (case-insensitive), then id. The input
// is not modified.
func LatestInjuries(players []Flagged, since time.Time) []Flagged {
	var out []Flagged
	for _, p := range players {
		if p.NewsAt != nil && p.NewsAt.After(since) {
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(a, b Flagged) int {
		if a.Owned != b.Owned {
			if a.Owned {
				return -1
			}
			return 1
		}
		da, db := a.Availability == AvailabilityDoubtful, b.Availability == AvailabilityDoubtful
		if c := cmp.Compare(b.Minutes, a.Minutes); c != 0 {
			return c
		}
		if da != db {
			if da {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	return out
}

var percent = regexp.MustCompile(`(\d{1,3})%`)

// ChanceOfPlaying is the percent chance of playing next: for a doubtful
// player the figure in his news ("Knock - 75% chance of playing", as FPL
// writes it), nil when it has none; 0 for anyone out; nil for an available
// player.
func ChanceOfPlaying(availability, news string) *int {
	switch availability {
	case AvailabilityAvailable:
		return nil
	case AvailabilityDoubtful:
		m := percent.FindStringSubmatch(news)
		if m == nil {
			return nil
		}
		n, _ := strconv.Atoi(m[1])
		if n > 100 {
			return nil
		}
		return &n
	}
	zero := 0
	return &zero
}
