package playerfeature

// skaterLines computes every skater's line for each window.
func skaterLines(in Input, games map[int64]Game) []SkaterLine {
	var lines []SkaterLine
	for _, rows := range byPlayer(in.Skaters, func(r SkaterGame) int64 { return r.PlayerID }) {
		for _, w := range windows {
			lines = append(lines, skaterLine(windowRows(rows, w), w, games))
		}
	}
	return lines
}

func skaterLine(rows []SkaterGame, w Window, games map[int64]Game) SkaterLine {
	played := make([]Game, len(rows))
	line := SkaterLine{PlayerID: rows[0].PlayerID}
	for i, r := range rows {
		played[i] = games[r.GameID]
		line.TOISeconds += r.TOISeconds
		line.Goals += r.Goals
		line.Assists += r.Assists
		line.Points += r.Points
		line.PlusMinus += r.PlusMinus
		line.ShotsOnGoal += r.ShotsOnGoal
		line.PowerPlayGoals += r.PowerPlayGoals
		line.PowerPlayPoints += r.PowerPlayPoints
		line.Hits += r.Hits
		line.BlockedShots += r.BlockedShots
		line.PenaltyMinutes += r.PenaltyMinutes
	}
	line.Span = span(w, played, rows[len(rows)-1].TeamID)
	return line
}

// goalieLines computes every goalie's line for each window of appearances
// (rows with time on ice).
func goalieLines(in Input, games map[int64]Game) []GoalieLine {
	appearances := make([]GoalieGame, 0, len(in.Goalies))
	for _, r := range in.Goalies {
		if r.TOISeconds > 0 {
			appearances = append(appearances, r)
		}
	}
	var lines []GoalieLine
	for _, rows := range byPlayer(appearances, func(r GoalieGame) int64 { return r.PlayerID }) {
		for _, w := range windows {
			lines = append(lines, goalieLine(windowRows(rows, w), w, games))
		}
	}
	return lines
}

func goalieLine(rows []GoalieGame, w Window, games map[int64]Game) GoalieLine {
	played := make([]Game, len(rows))
	line := GoalieLine{PlayerID: rows[0].PlayerID}
	for i, r := range rows {
		played[i] = games[r.GameID]
		line.TOISeconds += r.TOISeconds
		line.ShotsAgainst += r.ShotsAgainst
		line.Saves += r.Saves
		line.GoalsAgainst += r.GoalsAgainst
		if r.Starter {
			line.GamesStarted++
		}
		if r.Starter && r.GoalsAgainst == 0 && r.TOISeconds >= ShutoutMinTOISeconds {
			line.Shutouts++
		}
		switch r.Decision {
		case DecisionWin:
			line.Wins++
		case DecisionLoss:
			line.Losses++
		case DecisionOvertimeLoss:
			line.OvertimeLosses++
		}
	}
	line.Span = span(w, played, rows[len(rows)-1].TeamID)
	return line
}
