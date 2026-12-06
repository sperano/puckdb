package documentaryview

import (
	"fmt"
	"time"

	"github.com/sperano/puckdb/internal/documentary"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

func timelineStandings(rows []sqlcdb.YahooTeamSummary) []documentary.Capture {
	result := make([]documentary.Capture, 0, len(rows))
	for _, row := range rows {
		if row.StandingsCapturedAt.Valid {
			result = append(result, documentary.Capture{Date: row.Date.Time, TeamID: row.TeamID,
				CreatedAt: row.CreatedAt.Time, UpdatedAt: row.UpdatedAt.Time})
		}
	}
	return result
}

func timelineRosters(rows []sqlcdb.YahooTeamRoster) []documentary.Capture {
	result := make([]documentary.Capture, len(rows))
	for i, row := range rows {
		result[i] = documentary.Capture{Date: row.Date.Time, TeamID: row.TeamID,
			CreatedAt: row.CreatedAt.Time, UpdatedAt: row.UpdatedAt.Time}
	}
	return result
}

func timelineTransactions(rows []sqlcdb.YahooTransaction) []documentary.Transaction {
	result := make([]documentary.Transaction, len(rows))
	for i, row := range rows {
		var at time.Time
		if row.Timestamp.Valid {
			at = time.Unix(row.Timestamp.Int64, 0)
		}
		result[i] = documentary.Transaction{Key: row.TransactionKey, Type: row.Type, At: at,
			CreatedAt: row.CreatedAt.Time}
	}
	return result
}

func timelineGames(rows []sqlcdb.GetGamesBySeasonRow) []documentary.Game {
	result := make([]documentary.Game, 0, len(rows))
	for _, row := range rows {
		if row.GameType != sqlcdb.GameTypeRegularSeason {
			continue
		}
		result = append(result, documentary.Game{ID: row.ID, Date: row.GameDate.Time,
			Start: row.StartTimeUTC.Time, Final: row.GameState == sqlcdb.GameStateOFF || row.GameState == sqlcdb.GameStateFINAL,
			HomeScore: row.HomeTeamScore, AwayScore: row.AwayTeamScore,
			CreatedAt: row.CreatedAt.Time, UpdatedAt: row.UpdatedAt.Time})
	}
	return result
}

func rosterSource(leagueID, teamID, playerID int32, date time.Time) string {
	return fmt.Sprintf("league:%d/team:%d/date:%s/player:%d", leagueID, teamID, date.Format(time.DateOnly), playerID)
}
