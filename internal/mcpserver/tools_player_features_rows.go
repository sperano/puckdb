package mcpserver

import (
	"time"

	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// featurePlayer is the leading columns of a get_player_features row.
type featurePlayer struct {
	PlayerID      int64  `json:"player_id"`
	FirstName     string `json:"first_name"`
	LastName      string `json:"last_name"`
	Window        string `json:"window"`
	TeamID        int64  `json:"team_id"`
	GamesPlayed   int    `json:"games_played"`
	FirstGameDate string `json:"first_game_date"`
	LastGameDate  string `json:"last_game_date"`
}

func newFeaturePlayer(id int64, s playerfeature.Span, names map[int64]sqlcdb.ListPlayerNamesByIDsRow) featurePlayer {
	n := names[id]
	return featurePlayer{
		PlayerID: id, FirstName: n.FirstName, LastName: n.LastName, Window: string(s.Window),
		TeamID: s.TeamID, GamesPlayed: s.GamesPlayed,
		FirstGameDate: s.FirstGameDate.Format(time.DateOnly), LastGameDate: s.LastGameDate.Format(time.DateOnly),
	}
}

// skaterFeatureRow is one skater window of get_player_features.
type skaterFeatureRow struct {
	featurePlayer
	TOISeconds      int    `json:"toi_seconds"`
	Goals           int    `json:"goals"`
	Assists         int    `json:"assists"`
	Points          int    `json:"points"`
	PlusMinus       int    `json:"plus_minus"`
	ShotsOnGoal     int    `json:"shots_on_goal"`
	PowerPlayGoals  int    `json:"power_play_goals"`
	PowerPlayPoints int    `json:"power_play_points"`
	Hits            int    `json:"hits"`
	BlockedShots    int    `json:"blocked_shots"`
	PenaltyMinutes  int    `json:"penalty_minutes"`
	PointsPerGame   string `json:"points_per_game"`
	GoalsPer60      string `json:"goals_per_60"`
	PointsPer60     string `json:"points_per_60"`
	ShotsPer60      string `json:"shots_per_60"`
	TOIPerGame      string `json:"toi_seconds_per_game"`
}

func skaterFeatureRows(lines []playerfeature.SkaterLine, names map[int64]sqlcdb.ListPlayerNamesByIDsRow) []skaterFeatureRow {
	rows := make([]skaterFeatureRow, len(lines))
	for i, l := range lines {
		rows[i] = skaterFeatureRow{
			featurePlayer: newFeaturePlayer(l.PlayerID, l.Span, names),
			TOISeconds:    l.TOISeconds, Goals: l.Goals, Assists: l.Assists, Points: l.Points,
			PlusMinus: l.PlusMinus, ShotsOnGoal: l.ShotsOnGoal, PowerPlayGoals: l.PowerPlayGoals,
			PowerPlayPoints: l.PowerPlayPoints, Hits: l.Hits, BlockedShots: l.BlockedShots,
			PenaltyMinutes: l.PenaltyMinutes,
			PointsPerGame:  rate(l.PerGame(l.Points)),
			GoalsPer60:     rate(l.Per60(l.Goals)),
			PointsPer60:    rate(l.Per60(l.Points)),
			ShotsPer60:     rate(l.Per60(l.ShotsOnGoal)),
			TOIPerGame:     rate(l.PerGame(l.TOISeconds)),
		}
	}
	return rows
}

// goalieFeatureRow is one goalie window of get_player_features.
type goalieFeatureRow struct {
	featurePlayer
	GamesStarted   int    `json:"games_started"`
	TOISeconds     int    `json:"toi_seconds"`
	ShotsAgainst   int    `json:"shots_against"`
	Saves          int    `json:"saves"`
	GoalsAgainst   int    `json:"goals_against"`
	Wins           int    `json:"wins"`
	Losses         int    `json:"losses"`
	OvertimeLosses int    `json:"ot_losses"`
	Shutouts       int    `json:"shutouts"`
	SavePct        string `json:"save_pct"`
	GAA            string `json:"goals_against_average"`
}

func goalieFeatureRows(lines []playerfeature.GoalieLine, names map[int64]sqlcdb.ListPlayerNamesByIDsRow) []goalieFeatureRow {
	rows := make([]goalieFeatureRow, len(lines))
	for i, l := range lines {
		rows[i] = goalieFeatureRow{
			featurePlayer: newFeaturePlayer(l.PlayerID, l.Span, names),
			GamesStarted:  l.GamesStarted, TOISeconds: l.TOISeconds, ShotsAgainst: l.ShotsAgainst,
			Saves: l.Saves, GoalsAgainst: l.GoalsAgainst, Wins: l.Wins, Losses: l.Losses,
			OvertimeLosses: l.OvertimeLosses, Shutouts: l.Shutouts,
			SavePct: rate(l.SavePercentage()),
			GAA:     rate(l.GoalsAgainstAverage()),
		}
	}
	return rows
}
