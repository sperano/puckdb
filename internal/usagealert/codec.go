package usagealert

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/sperano/puckdb/internal/usagechange"
)

// The stored JSON shapes of an alert's windows, break and evidence
// (usage_alerts columns), also hashed into the content hash: changing one
// changes every stored hash, so bump CalculationVersion with it.

type windowJSON struct {
	Games         int     `json:"games"`
	CoveredGames  int     `json:"covered_games"`
	FirstGameDate string  `json:"first_game_date,omitempty"`
	LastGameDate  string  `json:"last_game_date,omitempty"`
	Numerator     float64 `json:"numerator"`
	Denominator   float64 `json:"denominator"`
	Value         float64 `json:"value"`
}

type breakJSON struct {
	Kind          usagechange.BreakKind `json:"kind"`
	FirstGameID   int64                 `json:"first_game_id"`
	FirstGameDate string                `json:"first_game_date"`
	MissedGames   int                   `json:"missed_games"`
	FromTeamID    int64                 `json:"from_team_id"`
	ToTeamID      int64                 `json:"to_team_id"`
}

type evidenceJSON struct {
	GameID      int64   `json:"game_id"`
	Date        string  `json:"date"`
	TeamID      int64   `json:"team_id"`
	Numerator   float64 `json:"numerator"`
	Denominator float64 `json:"denominator"`
	Value       float64 `json:"value"`
	Supports    bool    `json:"supports"`
}

// alertJSON is an alert's hashed identity.
type alertJSON struct {
	PlayerID        int64                  `json:"player_id"`
	Role            usagechange.Role       `json:"role"`
	TeamID          int64                  `json:"team_id"`
	Metric          usagechange.MetricName `json:"metric"`
	Category        usagechange.Category   `json:"category"`
	Direction       usagechange.Direction  `json:"direction"`
	Rank            int                    `json:"rank"`
	Baseline        windowJSON             `json:"baseline"`
	Recent          windowJSON             `json:"recent"`
	Delta           float64                `json:"delta"`
	StdErr          float64                `json:"std_err"`
	Z               float64                `json:"z"`
	CILow           float64                `json:"ci_low"`
	CIHigh          float64                `json:"ci_high"`
	SupportingGames int                    `json:"supporting_games"`
	GamesWithValue  int                    `json:"games_with_value"`
	Break           *breakJSON             `json:"break,omitempty"`
	Evidence        []evidenceJSON         `json:"evidence"`
	ExpiresOn       string                 `json:"expires_on"`
}

func toAlertJSON(a Alert) alertJSON {
	return alertJSON{
		PlayerID: a.PlayerID, Role: a.Role, TeamID: a.TeamID, Metric: a.Metric, Category: a.Category,
		Direction: a.Direction, Rank: a.Rank, Baseline: toWindowJSON(a.Baseline), Recent: toWindowJSON(a.Recent),
		Delta: a.Delta, StdErr: a.StdErr, Z: a.Z, CILow: a.CILow, CIHigh: a.CIHigh,
		SupportingGames: a.SupportingGames, GamesWithValue: a.GamesWithValue,
		Break: toBreakJSON(a.Break), Evidence: toEvidenceJSON(a.Evidence), ExpiresOn: dateText(a.ExpiresOn),
	}
}

func toWindowJSON(w usagechange.Window) windowJSON {
	return windowJSON{
		Games: w.Games, CoveredGames: w.CoveredGames,
		FirstGameDate: dateText(w.FirstGameDate), LastGameDate: dateText(w.LastGameDate),
		Numerator: w.Numerator, Denominator: w.Denominator, Value: w.Value,
	}
}

func toBreakJSON(b *usagechange.Break) *breakJSON {
	if b == nil {
		return nil
	}
	return &breakJSON{
		Kind: b.Kind, FirstGameID: b.FirstGameID, FirstGameDate: dateText(b.FirstGameDate),
		MissedGames: b.MissedGames, FromTeamID: b.FromTeamID, ToTeamID: b.ToTeamID,
	}
}

func toEvidenceJSON(games []usagechange.EvidenceGame) []evidenceJSON {
	out := make([]evidenceJSON, len(games))
	for i, g := range games {
		out[i] = evidenceJSON{
			GameID: g.GameID, Date: dateText(g.Date), TeamID: g.TeamID,
			Numerator: g.Numerator, Denominator: g.Denominator, Value: g.Value, Supports: g.Supports,
		}
	}
	return out
}

func (w windowJSON) window() (usagechange.Window, error) {
	first, err := parseDate(w.FirstGameDate)
	if err != nil {
		return usagechange.Window{}, err
	}
	last, err := parseDate(w.LastGameDate)
	if err != nil {
		return usagechange.Window{}, err
	}
	return usagechange.Window{
		Games: w.Games, CoveredGames: w.CoveredGames, FirstGameDate: first, LastGameDate: last,
		Numerator: w.Numerator, Denominator: w.Denominator, Value: w.Value,
	}, nil
}

func (b *breakJSON) regimeBreak() (*usagechange.Break, error) {
	if b == nil {
		return nil, nil
	}
	first, err := parseDate(b.FirstGameDate)
	if err != nil {
		return nil, err
	}
	return &usagechange.Break{
		Kind: b.Kind, FirstGameID: b.FirstGameID, FirstGameDate: first,
		MissedGames: b.MissedGames, FromTeamID: b.FromTeamID, ToTeamID: b.ToTeamID,
	}, nil
}

func evidenceGames(in []evidenceJSON) ([]usagechange.EvidenceGame, error) {
	out := make([]usagechange.EvidenceGame, len(in))
	for i, g := range in {
		date, err := parseDate(g.Date)
		if err != nil {
			return nil, err
		}
		out[i] = usagechange.EvidenceGame{
			GameID: g.GameID, Date: date, TeamID: g.TeamID,
			Numerator: g.Numerator, Denominator: g.Denominator, Value: g.Value, Supports: g.Supports,
		}
	}
	return out, nil
}

// decodeJSON unmarshals one stored column, naming it in the error.
func decodeJSON(column string, data []byte, v any) error {
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("decode %s: %w", column, err)
	}
	return nil
}

// dateText is t as YYYY-MM-DD, or "" for the zero time.
func dateText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.DateOnly)
}

// parseDate reverses dateText.
func parseDate(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse date %q: %w", s, err)
	}
	return t, nil
}
