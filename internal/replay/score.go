package replay

import "fmt"

// finalScore derives the result: the timed goals' score, plus one for the
// shootout winner, compared with the stored score. The shootout attempts
// table is the shootout's source; without it, the play by play's shootout
// goals stand in. Without any play by play nothing is derived.
func (b *builder) finalScore(events []Event) FinalScore {
	g := b.in.Game
	f := FinalScore{Recorded: Score{Home: g.HomeScore, Away: g.AwayScore}}
	if len(b.in.Events) == 0 {
		return f
	}
	derived := Score{}
	if n := len(events); n > 0 {
		derived = events[n-1].Score
	}
	f.Derived = &derived
	if b.hasShootout() {
		f.Shootout = b.shootoutGoals(events)
		switch winner := b.shootoutWinner(f.Shootout); winner {
		case g.HomeTeamID:
			derived.Home++
		case g.AwayTeamID:
			derived.Away++
		}
	}
	f.Matches = derived == f.Recorded
	if !f.Matches && g.IsFinal() {
		b.issue(Issue{Kind: IssueFinalScoreMismatch, Detail: fmt.Sprintf(
			"derived %d-%d (home-away), stored %d-%d", derived.Home, derived.Away, f.Recorded.Home, f.Recorded.Away)})
	}
	return f
}

func (b *builder) hasShootout() bool {
	for _, p := range b.periods {
		if p.Type == PeriodShootout {
			return true
		}
	}
	return len(b.in.Shootout) > 0
}

// shootoutGoals counts shootout goals per club, and reports a shootout
// whose attempts and play-by-play shots disagree in number.
func (b *builder) shootoutGoals(events []Event) Score {
	var fromAttempts, fromEvents Score
	shots := 0
	for _, e := range events {
		if e.PeriodType != PeriodShootout || !shootoutShotTypes[e.Type] {
			continue
		}
		shots++
		if e.Type == "goal" && e.TeamID != nil {
			b.count(&fromEvents, *e.TeamID)
		}
	}
	for _, a := range b.in.Shootout {
		if a.Goal {
			b.count(&fromAttempts, a.TeamID)
		}
	}
	if len(b.in.Shootout) > 0 && len(b.in.Events) > 0 && shots != len(b.in.Shootout) {
		b.issue(Issue{Kind: IssueShootoutMismatch, Detail: fmt.Sprintf(
			"%d shootout attempts, %d shootout shots in the play by play; attempts kept", len(b.in.Shootout), shots)})
	}
	if len(b.in.Shootout) > 0 {
		return fromAttempts
	}
	return fromEvents
}

func (b *builder) count(s *Score, teamID int64) {
	switch teamID {
	case b.in.Game.HomeTeamID:
		s.Home++
	case b.in.Game.AwayTeamID:
		s.Away++
	}
}

// shootoutWinner is the club of the attempt marked game winner, else the
// club with more shootout goals, else 0.
func (b *builder) shootoutWinner(goals Score) int64 {
	for _, a := range b.in.Shootout {
		if a.GameWinner {
			return a.TeamID
		}
	}
	switch {
	case goals.Home > goals.Away:
		return b.in.Game.HomeTeamID
	case goals.Away > goals.Home:
		return b.in.Game.AwayTeamID
	}
	return 0
}
