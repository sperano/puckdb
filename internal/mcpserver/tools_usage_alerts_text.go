package mcpserver

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/usagealert"
	"github.com/sperano/puckdb/internal/usagechange"
)

// usageAlertsText is the header line, a note when the result is not fresh,
// lacks inputs or left alerts out, then, unless no snapshot exists, the
// alerts, players and (for the player tool) evidence CSV sections.
func usageAlertsText(r usagealert.ReadResult, nameRows []sqlcdb.ListPlayerNamesByIDsRow, withEvidence bool) (string, error) {
	var b strings.Builder
	b.WriteString(usageAlertsHeader(r).String() + "\n")
	if note := usageAlertsNote(r); note != "" {
		b.WriteString(commentPrefix + note + "\n")
	}
	if r.Freshness == playerfeature.FreshnessUnavailable {
		return b.String(), nil
	}
	names := make(map[int64]sqlcdb.ListPlayerNamesByIDsRow, len(nameRows))
	for _, n := range nameRows {
		names[n.ID] = n
	}
	sections := []struct {
		title string
		rows  any
	}{
		{"alerts", usageAlertRows(r, names)},
		{"players", usageAlertPlayerRows(r.Snapshot.Players, names)},
	}
	if withEvidence {
		sections = append(sections, struct {
			title string
			rows  any
		}{"evidence", usageAlertEvidenceRows(r.Snapshot.Alerts)})
	}
	for _, s := range sections {
		text, err := csvSection(s.title, s.rows)
		if err != nil {
			return "", err
		}
		b.WriteString(text)
	}
	return b.String(), nil
}

func usageAlertsHeader(r usagealert.ReadResult) metadataHeader {
	var h metadataHeader
	h.add("season", r.Season)
	h.add("freshness", r.Freshness)
	h.add("today", r.Today.Format(time.DateOnly))
	if !r.InputsChangedAt.IsZero() {
		h.add("inputs_changed_at", r.InputsChangedAt.UTC().Format(time.RFC3339))
	}
	if r.Freshness == playerfeature.FreshnessUnavailable {
		return h
	}
	s := r.Snapshot
	c := s.Coverage
	h.add("cutoff", s.Cutoff.Format(time.DateOnly))
	h.add("latest_game", optionalDateText(c.LatestGameDate))
	h.add("built_at", s.CreatedAt.UTC().Format(time.RFC3339))
	h.add("calculation_version", s.CalculationVersion)
	h.add("feature_version", s.FeatureVersion)
	h.add("detection_version", s.DetectionVersion)
	h.add("final_games", c.FinalGames)
	h.add("shift_chart_games", c.ShiftChartGames)
	h.add("play_by_play_games", c.PlayByPlayGames)
	h.add("game_log_games", c.LogsImportedGames)
	h.add("game_log_missing_games", c.LogsMissingGames)
	h.add("game_log_unverifiable_games", c.LogsUnverifiableGames)
	h.add("alerts", len(s.Alerts))
	h.add("expired_alerts", r.ExpiredAlerts)
	if r.TruncatedAlerts > 0 {
		h.add("truncated_alerts", r.TruncatedAlerts)
	}
	if len(r.MissingPlayers) > 0 {
		h.add("players_without_games", joinIDs(r.MissingPlayers))
	}
	return h
}

// usageAlertsNote says what a reader must tell its user.
func usageAlertsNote(r usagealert.ReadResult) string {
	var notes []string
	switch r.Freshness {
	case playerfeature.FreshnessUnavailable:
		return "No precomputed usage alerts for this season; compare windows with get_recent_form or the game logs instead."
	case playerfeature.FreshnessStale:
		notes = append(notes, "Stale: data was imported after these alerts were computed; they may be outdated until the next refresh.")
	}
	c := r.Snapshot.Coverage
	if c.ShiftChartGames < c.FinalGames {
		notes = append(notes, fmt.Sprintf("%d of %d final games lack a shift chart: even-strength, power-play and short-handed metrics may read missing.",
			c.FinalGames-c.ShiftChartGames, c.FinalGames))
	}
	if c.PlayByPlayGames < c.FinalGames {
		notes = append(notes, fmt.Sprintf("%d of %d final games lack play by play: shot attempts may read missing.",
			c.FinalGames-c.PlayByPlayGames, c.FinalGames))
	}
	if c.LogsMissingGames > 0 {
		notes = append(notes, fmt.Sprintf("%d of %d final games lack player game logs: power-play points may read missing.",
			c.LogsMissingGames, c.FinalGames))
	}
	if r.ExpiredAlerts > 0 {
		notes = append(notes, fmt.Sprintf("%d expired alerts left out (include_expired lists them).", r.ExpiredAlerts))
	}
	if r.TruncatedAlerts > 0 {
		notes = append(notes, fmt.Sprintf("Only the first %d alerts by rank are listed; %d more left out.",
			usagealert.MaxReadAlerts, r.TruncatedAlerts))
	}
	return strings.Join(notes, " ")
}

// usageAlertRow is one alert of the alert tools.
type usageAlertRow struct {
	Rank            int    `json:"rank"`
	PlayerID        int64  `json:"player_id"`
	FirstName       string `json:"first_name"`
	LastName        string `json:"last_name"`
	Role            string `json:"role"`
	TeamID          int64  `json:"team_id"`
	Metric          string `json:"metric"`
	Category        string `json:"category"`
	Direction       string `json:"direction"`
	Baseline        string `json:"baseline"`
	Recent          string `json:"recent"`
	Delta           string `json:"delta"`
	CILow           string `json:"ci95_low"`
	CIHigh          string `json:"ci95_high"`
	Z               string `json:"z"`
	SupportingGames int    `json:"supporting_games"`
	GamesWithValue  int    `json:"games_with_value"`
	RecentGames     int    `json:"recent_games"`
	BaselineGames   int    `json:"baseline_games"`
	RecentFrom      string `json:"recent_from"`
	RecentTo        string `json:"recent_to"`
	Break           string `json:"break"`
	ExpiresOn       string `json:"expires_on"`
	Expired         bool   `json:"expired"`
	Reason          string `json:"reason"`
}

func usageAlertRows(r usagealert.ReadResult, names map[int64]sqlcdb.ListPlayerNamesByIDsRow) []usageAlertRow {
	rows := make([]usageAlertRow, len(r.Snapshot.Alerts))
	for i, a := range r.Snapshot.Alerts {
		n := names[a.PlayerID]
		rows[i] = usageAlertRow{
			Rank: a.Rank, PlayerID: a.PlayerID, FirstName: n.FirstName, LastName: n.LastName,
			Role: string(a.Role), TeamID: a.TeamID, Metric: string(a.Metric), Category: string(a.Category),
			Direction: string(a.Direction), Baseline: rate(a.Baseline.Value, true), Recent: rate(a.Recent.Value, true),
			Delta: rate(a.Delta, true), CILow: rate(a.CILow, true), CIHigh: rate(a.CIHigh, true), Z: rate(a.Z, true),
			SupportingGames: a.SupportingGames, GamesWithValue: a.GamesWithValue,
			RecentGames: a.Recent.Games, BaselineGames: a.Baseline.Games,
			RecentFrom: a.Recent.FirstGameDate.Format(time.DateOnly), RecentTo: a.Recent.LastGameDate.Format(time.DateOnly),
			Break: breakKind(a.Break), ExpiresOn: a.ExpiresOn.Format(time.DateOnly), Expired: a.Expired(r.Today),
			Reason: a.Reason(),
		}
	}
	return rows
}

func breakKind(b *usagechange.Break) string {
	if b == nil {
		return ""
	}
	return string(b.Kind)
}

// usageAlertPlayerRow lists one compared player's metrics by status.
type usageAlertPlayerRow struct {
	PlayerID           int64  `json:"player_id"`
	FirstName          string `json:"first_name"`
	LastName           string `json:"last_name"`
	Role               string `json:"role"`
	TeamID             int64  `json:"team_id"`
	Change             string `json:"change"`
	Stable             string `json:"stable"`
	InsufficientSample string `json:"insufficient_sample"`
	Missing            string `json:"missing"`
	NotApplicable      string `json:"not_applicable"`
}

func usageAlertPlayerRows(players []usagealert.PlayerStatus, names map[int64]sqlcdb.ListPlayerNamesByIDsRow) []usageAlertPlayerRow {
	rows := make([]usageAlertPlayerRow, len(players))
	for i, p := range players {
		n := names[p.PlayerID]
		rows[i] = usageAlertPlayerRow{
			PlayerID: p.PlayerID, FirstName: n.FirstName, LastName: n.LastName, Role: string(p.Role), TeamID: p.TeamID,
			Change:             metricsWith(p, usagechange.StatusChange),
			Stable:             metricsWith(p, usagechange.StatusStable),
			InsufficientSample: metricsWith(p, usagechange.StatusInsufficientSample),
			Missing:            metricsWith(p, usagechange.StatusMissing),
			NotApplicable:      metricsWith(p, usagechange.StatusNotApplicable),
		}
	}
	return rows
}

// metricsWith joins p's metrics in status s, sorted, with ';'.
func metricsWith(p usagealert.PlayerStatus, s usagechange.Status) string {
	var metrics []string
	for m, status := range p.Metrics {
		if status == s {
			metrics = append(metrics, string(m))
		}
	}
	slices.Sort(metrics)
	return strings.Join(metrics, ";")
}

// usageAlertEvidenceRow is one recent game behind an alert.
type usageAlertEvidenceRow struct {
	Rank     int    `json:"rank"`
	PlayerID int64  `json:"player_id"`
	Metric   string `json:"metric"`
	GameID   int64  `json:"game_id"`
	Date     string `json:"date"`
	TeamID   int64  `json:"team_id"`
	Value    string `json:"value"`
	Supports bool   `json:"supports"`
}

func usageAlertEvidenceRows(alerts []usagealert.Alert) []usageAlertEvidenceRow {
	var rows []usageAlertEvidenceRow
	for _, a := range alerts {
		for _, g := range a.Evidence {
			rows = append(rows, usageAlertEvidenceRow{
				Rank: a.Rank, PlayerID: a.PlayerID, Metric: string(a.Metric), GameID: g.GameID,
				Date: g.Date.Format(time.DateOnly), TeamID: g.TeamID,
				Value: rate(g.Value, g.Denominator != 0), Supports: g.Supports,
			})
		}
	}
	return rows
}
