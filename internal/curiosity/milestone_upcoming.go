package curiosity

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// UpcomingQuery asks which active players are within Margin of their next
// milestone of a stat.
type UpcomingQuery struct {
	GameType GameType
	Stat     MilestoneStat
	// Margin is 1..the stat's step.
	Margin int
	Limit  int
}

func (q UpcomingQuery) normalize() (UpcomingQuery, error) {
	if err := validMilestoneStat(q.GameType, q.Stat); err != nil {
		return q, err
	}
	if step := MilestoneStep(q.Stat); q.Margin < 1 || q.Margin > step {
		return q, fmt.Errorf("%w: margin %d is outside 1-%d", ErrInvalidQuery, q.Margin, step)
	}
	var err error
	q.Limit, err = normalizeLimit(q.Limit)
	return q, err
}

// UpcomingMilestone is an active player close to his next milestone.
type UpcomingMilestone struct {
	Rank      int
	PlayerID  int64
	Name      string
	Total     int
	Next      int
	Remaining int
	// GamesPlayed is his career games in the game type; LastGameDate his
	// latest.
	GamesPlayed  int
	LastGameDate time.Time
}

// UpcomingAnswer ranks the verified active players by what remains.
type UpcomingAnswer struct {
	Version           string
	Cutoff            time.Time
	Players           []UpcomingMilestone
	Page              Page
	Unverifiable      []Unverifiable
	UnverifiableTotal int
}

// UpcomingMilestones answers an upcoming milestone query.
func (s *PGStore) UpcomingMilestones(ctx context.Context, q UpcomingQuery) (UpcomingAnswer, error) {
	q, err := q.normalize()
	if err != nil {
		return UpcomingAnswer{}, err
	}
	step := MilestoneStep(q.Stat)
	a := UpcomingAnswer{Version: MilestonesVersion}
	var players []UpcomingMilestone
	err = s.read(ctx, "upcoming milestones", func(tx pgx.Tx) error {
		if a.Cutoff, err = readCutoff(ctx, tx, q.GameType); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, upcomingSQL(milestoneDefs[q.Stat]), string(q.GameType), q.Margin)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p UpcomingMilestone
			var v Unverifiable
			var ok, hasNull bool
			if err := rows.Scan(&p.PlayerID, &p.Name, &ok, &hasNull, &v.Seasons, &p.Total, &p.GamesPlayed,
				&p.LastGameDate); err != nil {
				return fmt.Errorf("scan upcoming: %w", err)
			}
			if !ok {
				v.PlayerID, v.Name, v.Reason = p.PlayerID, p.Name, UnverifiableTotalsMismatch
				if hasNull {
					v.Reason = UnverifiableTotalsMissing
				}
				a.UnverifiableTotal++
				if len(a.Unverifiable) < q.Limit {
					a.Unverifiable = append(a.Unverifiable, v)
				}
				continue
			}
			p.Next = (p.Total/step + 1) * step
			p.Remaining = p.Next - p.Total
			players = append(players, p)
		}
		return rows.Err()
	})
	if err != nil {
		return UpcomingAnswer{}, err
	}
	ranks := competitionRanks(len(players), func(i, j int) bool { return players[i].Remaining == players[j].Remaining })
	for i := range players {
		players[i].Rank = ranks[i]
	}
	n, page := cut(ranks, q.Limit)
	a.Players, a.Page = players[:n], page
	return a, nil
}
