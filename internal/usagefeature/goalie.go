package usagefeature

import "github.com/sperano/puckdb/internal/playerfeature"

func (s *season) goalieUsage() []GoalieUsage {
	var out []GoalieUsage
	for _, rows := range byPlayer(s.goalies, func(r GoalieGame) int64 { return r.PlayerID }) {
		series, ok := s.goalieSeries(rows)
		if !ok {
			continue // dressed, never played
		}
		for _, w := range playerfeature.Windows() {
			out = append(out, goalieWindow(w, series.PlayerID, series.TeamID, windowTail(series.Games, w)))
		}
	}
	return out
}

// latestClub is the club of the goalie's latest appearance (time on ice).
func latestClub(rows []GoalieGame) (int64, bool) {
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].TOISeconds > 0 {
			return rows[i].TeamID, true
		}
	}
	return 0, false
}

// clubGames is the club's final games in date order.
func (s *season) clubGames(club int64) []Game {
	var games []Game
	for _, g := range s.games {
		if g.HomeTeamID == club || g.AwayTeamID == club {
			games = append(games, g)
		}
	}
	return games
}

func goalieWindow(w playerfeature.Window, player, club int64, games []GoalieClubGame) GoalieUsage {
	u := GoalieUsage{
		PlayerID: player, Window: w, TeamID: club, ClubGames: len(games),
		FirstGameDate: games[0].Date, LastGameDate: games[len(games)-1].Date,
	}
	var starts, workload tally
	for _, g := range games {
		if g.Appeared {
			u.Appearances++
		}
		if g.Start.Covered && g.Start.Numerator > 0 {
			u.Starts++
		}
		starts.observe(g.Start)
		workload.observe(g.ShotsAgainst)
	}
	u.StartShare = starts.metric(len(games), 1)
	u.ShotsAgainstPer60 = ratio(workload.num, workload.den, workload.covered, workload.covered, secondsPerHour)
	if u.Appearances == 0 {
		u.ShotsAgainstPer60.Status = StatusNotApplicable
	}
	return u
}

// starterKnown reports whether the club's box score of the game lists its
// goalies, each with a starter flag.
func (s *season) starterKnown(game, club int64) bool {
	rows := s.clubGoalies[gamePlayer{game, club}]
	for _, r := range rows {
		if r.Starter == nil {
			return false
		}
	}
	return len(rows) > 0
}
