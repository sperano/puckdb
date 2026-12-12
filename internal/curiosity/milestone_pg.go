package curiosity

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// cutoffSQL is the latest final game date of game type $1.
const cutoffSQL = `SELECT max(game_date) FROM games WHERE game_type = $1::game_type AND game_state IN ('OFF', 'FINAL')`

// readCutoff reads the game type's latest final game date (zero: none).
func readCutoff(ctx context.Context, tx pgx.Tx, gameType GameType) (time.Time, error) {
	var cutoff *time.Time
	if err := tx.QueryRow(ctx, cutoffSQL, string(gameType)).Scan(&cutoff); err != nil {
		return time.Time{}, fmt.Errorf("read cutoff: %w", err)
	}
	if cutoff == nil {
		return time.Time{}, nil
	}
	return *cutoff, nil
}

// milestoneRow is one row of milestoneSelect.
type milestoneRow struct {
	verdict   Unverifiable
	ok        bool
	birth     time.Time
	crossing  bool
	milestone Milestone
}

// scanMilestoneRow scans a milestoneSelect row.
func scanMilestoneRow(stat MilestoneStat) pgx.RowToFunc[milestoneRow] {
	return func(r pgx.CollectableRow) (milestoneRow, error) {
		var row milestoneRow
		var birth, date *time.Time
		var hasNull bool
		var gameID, teamID, oppID, inGame, total, gp, value *int64
		var season *int
		var team, opp *string
		err := r.Scan(&row.verdict.PlayerID, &row.verdict.Name, &birth, &row.ok, &hasNull, &row.verdict.Seasons,
			&gameID, &date, &season, &teamID, &team, &oppID, &opp, &inGame, &total, &gp, &value)
		if err != nil {
			return row, fmt.Errorf("scan milestone: %w", err)
		}
		row.verdict.Reason = UnverifiableTotalsMismatch
		if hasNull {
			row.verdict.Reason = UnverifiableTotalsMissing
		}
		if birth != nil {
			row.birth = *birth
		}
		if gameID == nil {
			return row, nil
		}
		row.crossing = true
		row.milestone = Milestone{
			PlayerID: row.verdict.PlayerID, Name: row.verdict.Name, Stat: stat, Value: int(*value), GameID: *gameID,
			Date: *date, Season: *season, TeamID: *teamID, Team: deref(team), OpponentID: *oppID, Opponent: deref(opp),
			InGame: int(*inGame), Total: int(*total), GamesPlayed: int(*gp),
		}
		row.milestone.setAge(row.birth)
		return row, nil
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Milestones answers who reached a milestone, ranked by the query's order.
func (s *PGStore) Milestones(ctx context.Context, q MilestoneQuery) (MilestoneAnswer, error) {
	q, err := q.normalize()
	if err != nil {
		return MilestoneAnswer{}, err
	}
	a := MilestoneAnswer{Version: MilestonesVersion}
	var rows []milestoneRow
	err = s.read(ctx, "milestones", func(tx pgx.Tx) error {
		if a.Cutoff, err = readCutoff(ctx, tx, q.GameType); err != nil {
			return err
		}
		res, err := tx.Query(ctx, reachedSQL(milestoneDefs[q.Stat]), string(q.GameType), q.Value)
		if err != nil {
			return err
		}
		rows, err = pgx.CollectRows(res, scanMilestoneRow(q.Stat))
		return err
	})
	if err != nil {
		return MilestoneAnswer{}, err
	}
	var reached []Milestone
	for _, row := range rows {
		if !row.ok {
			a.UnverifiableTotal++
			if len(a.Unverifiable) < q.Limit {
				a.Unverifiable = append(a.Unverifiable, row.verdict)
			}
			continue
		}
		reached = append(reached, row.milestone)
	}
	a.Milestones, a.Page, a.NoBirthDate = rankMilestones(q, reached)
	return a, nil
}

// PlayerMilestoneQuery asks for every milestone of one player.
type PlayerMilestoneQuery struct {
	GameType GameType
	Stat     MilestoneStat
	PlayerID int64
}

// PlayerMilestoneAnswer lists one player's milestones in order.
type PlayerMilestoneAnswer struct {
	Version  string
	Cutoff   time.Time
	PlayerID int64
	Name     string
	// Verified is false when his box scores do not reconcile with his
	// season totals (Unverifiable says why): the milestones are listed but
	// may sit in the wrong game.
	Verified     bool
	Unverifiable *Unverifiable
	Milestones   []Milestone
}

// errNoMilestoneData refuses a player with neither season totals nor box
// scores of the stat's role and game type.
var errNoMilestoneData = fmt.Errorf("%w: no season totals or box scores for player", ErrInvalidQuery)

// PlayerMilestones answers one player's milestones of a stat.
func (s *PGStore) PlayerMilestones(ctx context.Context, q PlayerMilestoneQuery) (PlayerMilestoneAnswer, error) {
	if err := validMilestoneStat(q.GameType, q.Stat); err != nil {
		return PlayerMilestoneAnswer{}, err
	}
	a := PlayerMilestoneAnswer{Version: MilestonesVersion, PlayerID: q.PlayerID}
	var rows []milestoneRow
	err := s.read(ctx, "player milestones", func(tx pgx.Tx) error {
		var err error
		if a.Cutoff, err = readCutoff(ctx, tx, q.GameType); err != nil {
			return err
		}
		res, err := tx.Query(ctx, playerMilestonesSQL(milestoneDefs[q.Stat]), string(q.GameType), q.PlayerID)
		if err != nil {
			return err
		}
		rows, err = pgx.CollectRows(res, scanMilestoneRow(q.Stat))
		return err
	})
	if err != nil {
		return PlayerMilestoneAnswer{}, err
	}
	if len(rows) == 0 {
		return PlayerMilestoneAnswer{}, fmt.Errorf("%w %d", errNoMilestoneData, q.PlayerID)
	}
	for _, row := range rows {
		a.Name, a.Verified = row.verdict.Name, row.ok
		if !row.ok && a.Unverifiable == nil {
			v := row.verdict
			a.Unverifiable = &v
		}
		if row.crossing {
			a.Milestones = append(a.Milestones, row.milestone)
		}
	}
	return a, nil
}
