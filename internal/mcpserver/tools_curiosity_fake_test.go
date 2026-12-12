package mcpserver

import (
	"context"

	"github.com/sperano/puckdb/internal/curiosity"
)

// fakeCuriosityReader returns its canned answers (zero values by default)
// or err, records every query it receives in queries and, when db is set,
// the query's integers in db, so the nhl sweeps see them reach "SQL".
type fakeCuriosityReader struct {
	db      *capturingDB
	err     error
	queries []any

	comebacks     curiosity.ComebackAnswer
	teamStreaks   curiosity.TeamStreakAnswer
	playerStreaks curiosity.PlayerStreakAnswer
	firstShots    curiosity.FirstShotAnswer
	playerShots   curiosity.PlayerFirstShotAnswer
	statLines     curiosity.StatLineAnswer
	milestones    curiosity.MilestoneAnswer
	playerMiles   curiosity.PlayerMilestoneAnswer
	upcoming      curiosity.UpcomingAnswer
}

// record keeps q and its integer arguments.
func (f *fakeCuriosityReader) record(name string, q any, ints ...int64) {
	f.queries = append(f.queries, q)
	if f.db == nil {
		return
	}
	args := make([]any, len(ints))
	for i, n := range ints {
		args[i] = n
	}
	f.db.record("curiosity "+name, args)
}

func scopeInts(s curiosity.Scope) []int64 { return []int64{int64(s.FromSeason), int64(s.ToSeason)} }

func (f *fakeCuriosityReader) Comebacks(_ context.Context, q curiosity.ComebackQuery) (curiosity.ComebackAnswer, error) {
	f.record("comebacks", q, append(scopeInts(q.Scope), int64(q.MinDeficit), int64(q.EnteringPeriod), q.TeamID, int64(q.Limit))...)
	return f.comebacks, f.err
}

func (f *fakeCuriosityReader) TeamStreaks(_ context.Context, q curiosity.TeamStreakQuery) (curiosity.TeamStreakAnswer, error) {
	f.record("team streaks", q, append(scopeInts(q.Scope), q.TeamID, int64(q.Limit))...)
	return f.teamStreaks, f.err
}

func (f *fakeCuriosityReader) PlayerStreaks(_ context.Context, q curiosity.PlayerStreakQuery) (curiosity.PlayerStreakAnswer, error) {
	f.record("player streaks", q, append(scopeInts(q.Scope), q.PlayerID, q.TeamID, int64(q.Limit))...)
	return f.playerStreaks, f.err
}

func (f *fakeCuriosityReader) FirstShots(_ context.Context, q curiosity.FirstShotQuery) (curiosity.FirstShotAnswer, error) {
	f.record("first shots", q, append(scopeInts(q.Scope), q.TeamID, int64(q.Limit))...)
	return f.firstShots, f.err
}

func (f *fakeCuriosityReader) PlayerFirstShots(_ context.Context, q curiosity.PlayerFirstShotQuery) (curiosity.PlayerFirstShotAnswer, error) {
	f.record("player first shots", q, append(scopeInts(q.Scope), int64(q.Limit))...)
	return f.playerShots, f.err
}

func (f *fakeCuriosityReader) StatLines(_ context.Context, q curiosity.StatLineQuery) (curiosity.StatLineAnswer, error) {
	f.record("stat lines", q, append(scopeInts(q.Scope), q.TeamID, q.OpponentID, q.BeforeGameID, int64(q.Limit))...)
	return f.statLines, f.err
}

func (f *fakeCuriosityReader) Milestones(_ context.Context, q curiosity.MilestoneQuery) (curiosity.MilestoneAnswer, error) {
	f.record("milestones", q, int64(q.Value), int64(q.Limit))
	return f.milestones, f.err
}

func (f *fakeCuriosityReader) PlayerMilestones(_ context.Context, q curiosity.PlayerMilestoneQuery) (curiosity.PlayerMilestoneAnswer, error) {
	f.record("player milestones", q, q.PlayerID)
	return f.playerMiles, f.err
}

func (f *fakeCuriosityReader) UpcomingMilestones(_ context.Context, q curiosity.UpcomingQuery) (curiosity.UpcomingAnswer, error) {
	f.record("upcoming milestones", q, int64(q.Margin), int64(q.Limit))
	return f.upcoming, f.err
}
