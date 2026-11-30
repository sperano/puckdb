package simulation

import (
	"context"
	"fmt"

	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// Results of a played game, from one team's point of view.
const (
	gameResultWin  = "W"
	gameResultLoss = "L"
)

// scheduleRow is one game of team_schedule: a played game carries its
// score and result, a scheduled one only its date and opponent.
type scheduleRow struct {
	Date     string `json:"date"`
	Opponent string `json:"opponent"`
	Home     bool   `json:"home"`
	Result   string `json:"result,omitempty"`
	Score    string `json:"score,omitempty"`
	Ended    string `json:"ended,omitempty"`
	played   bool
}

func (r researcher) teamSchedule(ctx context.Context, a TeamScheduleArgs) (string, error) {
	past, err := boundedInt("past_games", a.PastGames, defaultScheduleGames, 0, maxScheduleGames)
	if err != nil {
		return "", err
	}
	next, err := boundedInt("next_games", a.NextGames, defaultScheduleGames, 0, maxScheduleGames)
	if err != nil {
		return "", err
	}
	abbrevs, err := r.teamAbbrevs(ctx)
	if err != nil {
		return "", err
	}
	team, ok := abbrevs[a.TeamID]
	if !ok {
		return "", argErrorf("team_id %d is no team of this season", a.TeamID)
	}
	rows, err := r.playedGames(ctx, a.TeamID, past, abbrevs)
	if err != nil {
		return "", err
	}
	upcoming, err := r.q.ListSimResearchTeamUpcomingGames(ctx, sqlcdb.ListSimResearchTeamUpcomingGamesParams{
		Season: r.season, BeforeDate: r.asOf, TeamID: a.TeamID, MaxRows: next,
	})
	if err != nil {
		return "", fmt.Errorf("simulation: research upcoming games: %w", err)
	}
	for _, g := range upcoming {
		home := g.HomeTeamID == a.TeamID
		rows = append(rows, scheduleRow{
			Date: pgconv.FormatDate(g.GameDate), Opponent: teamLabel(abbrevs, opponentOf(a.TeamID, g.HomeTeamID, g.AwayTeamID)), Home: home,
		})
	}
	return capRows(rows, func(kept []scheduleRow, omitted int) any {
		played, scheduled := []scheduleRow{}, []scheduleRow{}
		for _, row := range kept {
			if row.played {
				played = append(played, row)
			} else {
				scheduled = append(scheduled, row)
			}
		}
		return struct {
			AsOf      string        `json:"as_of"`
			TeamID    int64         `json:"team_id"`
			Team      string        `json:"team"`
			Played    []scheduleRow `json:"played"`
			Scheduled []scheduleRow `json:"scheduled"`
			Omitted   int           `json:"omitted_rows,omitempty"`
		}{r.asOfLabel(), a.TeamID, team, played, scheduled, omitted}
	})
}

// playedGames is a team's n latest completed games before the sim date,
// newest first, scored from the team's point of view.
func (r researcher) playedGames(ctx context.Context, teamID int64, n int32, abbrevs map[int64]string) ([]scheduleRow, error) {
	games, err := r.q.ListSimResearchTeamPastGames(ctx, sqlcdb.ListSimResearchTeamPastGamesParams{
		Season: r.season, BeforeDate: r.asOf, TeamID: teamID, MaxRows: n,
	})
	if err != nil {
		return nil, fmt.Errorf("simulation: research past games: %w", err)
	}
	out := make([]scheduleRow, 0, len(games))
	for _, g := range games {
		home := g.HomeTeamID == teamID
		own, their := g.AwayTeamScore, g.HomeTeamScore
		if home {
			own, their = their, own
		}
		result := gameResultLoss
		if own > their {
			result = gameResultWin
		}
		out = append(out, scheduleRow{
			Date: pgconv.FormatDate(g.GameDate), Opponent: teamLabel(abbrevs, opponentOf(teamID, g.HomeTeamID, g.AwayTeamID)),
			Home: home, Result: result, Score: fmt.Sprintf("%d-%d", own, their), Ended: string(g.PeriodType), played: true,
		})
	}
	return out, nil
}

// opponentOf is the other team of a game teamID plays in.
func opponentOf(teamID, homeID, awayID int64) int64 {
	if homeID == teamID {
		return awayID
	}
	return homeID
}

type standingRow struct {
	TeamID     int64  `json:"team_id"`
	Team       string `json:"team"`
	GP         int32  `json:"gp"`
	W          int32  `json:"w"`
	L          int32  `json:"l"`
	OTL        int32  `json:"otl"`
	Points     int32  `json:"pts"`
	Division   string `json:"division"`
	Conference string `json:"conference,omitempty"`
}

func (r researcher) standingsAsOf(ctx context.Context) (string, error) {
	rows, err := r.q.ListSimResearchStandings(ctx, sqlcdb.ListSimResearchStandingsParams{
		Season: r.season, BeforeDate: r.asOf,
	})
	if err != nil {
		return "", fmt.Errorf("simulation: research standings: %w", err)
	}
	after := ""
	out := make([]standingRow, 0, len(rows))
	for _, s := range rows {
		after = pgconv.FormatDate(s.Date)
		out = append(out, standingRow{
			TeamID: s.TeamID, Team: s.TeamAbbrev, GP: s.Wins + s.Losses + s.OtLosses,
			W: s.Wins, L: s.Losses, OTL: s.OtLosses, Points: s.Points,
			Division: s.DivisionAbbrev, Conference: s.ConferenceAbbrev.String,
		})
	}
	return capRows(out, func(kept []standingRow, omitted int) any {
		return struct {
			AsOf    string        `json:"as_of"`
			After   string        `json:"standings_after,omitempty"`
			Teams   []standingRow `json:"teams"`
			Omitted int           `json:"omitted_rows,omitempty"`
		}{r.asOfLabel(), after, kept, omitted}
	})
}
