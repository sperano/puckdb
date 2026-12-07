package forecast

import (
	"fmt"
	"time"

	"github.com/sperano/puckdb/internal/projection"
)

// caseDraws holds one holdout's draws of every model for its evaluated
// players: models[model][j][d] is evaluated player j's totals in draw d.
type caseDraws struct {
	players []PlayerForecast
	models  map[string][][]Line
}

func evaluateCase(cfg Config, activeDays int, c HoldoutCase, scores map[scoreKey]*score, pit sampler) (CaseSummary, error) {
	outcomes, err := windowOutcomes(c)
	if err != nil {
		return CaseSummary{}, err
	}
	joint, err := Simulate(cfg, c.Input)
	if err != nil {
		return CaseSummary{}, err
	}
	independent := cfg
	independent.TeamGameShape = 0
	noClub, err := Simulate(independent, c.Input)
	if err != nil {
		return CaseSummary{}, err
	}
	players, _ := buildPlayers(cfg, c.Input)
	since := c.Input.Cutoff.AddDate(0, 0, -activeDays)
	draws := caseDraws{models: map[string][][]Line{
		ModelJoint: nil, ModelNoClubFactor: nil, BaselinePace: nil, BaselinePreseason: nil,
	}}
	var active []player
	for i, p := range players {
		if p.history.games == 0 || p.history.latest.Before(since) || joint.Players[i].ClubGames == 0 {
			continue
		}
		active = append(active, p)
		draws.players = append(draws.players, joint.Players[i])
		draws.models[ModelJoint] = append(draws.models[ModelJoint], joint.Lines[i])
		draws.models[ModelNoClubFactor] = append(draws.models[ModelNoClubFactor], noClub.Lines[i])
	}
	draws.models[BaselinePace], draws.models[BaselinePreseason] = baselineDraws(cfg, active, draws.players)
	scorePlayers(draws, outcomes, scores, pit)
	clubs := scoreClubs(draws, outcomes, scores, pit)
	return CaseSummary{
		Cutoff: c.Input.Cutoff, From: c.Input.From, Through: c.Input.Through,
		Coverage: joint.Coverage, Evaluated: len(active), Clubs: clubs,
	}, nil
}

// windowOutcome is what a holdout's window observed: each player's totals
// over all his rows, and each skater's totals by the club of the row, so a
// skater traded mid-window counts in each club's total only for the games
// he played for it.
type windowOutcome struct {
	players map[int64]Line
	clubs   map[clubPlayer]Line
}

// clubPlayer is one skater's rows with one club.
type clubPlayer struct {
	team   int64
	player int64
}

// windowOutcomes sums each player's box-score rows of the window, refusing
// a row outside it.
func windowOutcomes(c HoldoutCase) (windowOutcome, error) {
	outcomes := windowOutcome{players: map[int64]Line{}, clubs: map[clubPlayer]Line{}}
	inWindow := func(date time.Time) bool {
		return !date.Before(c.Input.From) && !date.After(c.Input.Through)
	}
	for _, g := range c.Skaters {
		if !inWindow(g.Date) {
			return windowOutcome{}, fmt.Errorf("%w: outcome of skater %d on %s is outside the window", ErrWindow, g.PlayerID, day(g.Date))
		}
		row := skaterOutcome(g)
		line := outcomes.players[g.PlayerID]
		line.add(row)
		outcomes.players[g.PlayerID] = line
		key := clubPlayer{team: g.TeamID, player: g.PlayerID}
		club := outcomes.clubs[key]
		club.add(row)
		outcomes.clubs[key] = club
	}
	for _, g := range c.Goalies {
		if !inWindow(g.Date) {
			return windowOutcome{}, fmt.Errorf("%w: outcome of goalie %d on %s is outside the window", ErrWindow, g.PlayerID, day(g.Date))
		}
		line := outcomes.players[g.PlayerID]
		line.add(goalieOutcome(g))
		outcomes.players[g.PlayerID] = line
	}
	return outcomes, nil
}

func skaterOutcome(g SkaterGame) Line {
	var line Line
	line[lineGamesPlayed] = 1
	line[lineTOISeconds] = int32(g.TOISeconds)
	line[lineGoals] = int32(g.Goals)
	line[lineAssists] = int32(g.Assists)
	line[linePoints] = int32(g.Goals + g.Assists)
	line[linePlusMinus] = int32(g.PlusMinus)
	line[linePenaltyMinutes] = int32(g.PenaltyMinutes)
	line[linePowerPlayPoints] = int32(g.PowerPlayPoints)
	line[lineShotsOnGoal] = int32(g.ShotsOnGoal)
	line[lineHits] = int32(g.Hits)
	line[lineBlockedShots] = int32(g.BlockedShots)
	line[lineFaceoffsWon] = int32(g.FaceoffsWon)
	line[lineFaceoffsLost] = int32(g.FaceoffsLost)
	return line
}

// goalieOutcome counts a goalie's game: a start is a game played, a
// relief appearance too (the model forecasts starts only, so relief shows
// as outcome it did not forecast), and a dressed backup's game nothing.
func goalieOutcome(g GoalieGame) Line {
	var line Line
	if g.TOISeconds > 0 {
		line[lineGamesPlayed] = 1
	}
	if g.Started {
		line[lineGamesStarted] = 1
		if g.GoalsAgainst == 0 && g.TOISeconds >= shutoutMinTOI {
			line[lineShutouts] = 1
		}
	}
	if g.Won {
		line[lineWins] = 1
	}
	line[lineTOISeconds] = int32(g.TOISeconds)
	line[lineShotsAgainst] = int32(g.ShotsAgainst)
	line[lineSaves] = int32(g.Saves)
	line[lineGoalsAgainst] = int32(g.GoalsAgainst)
	return line
}

// baselineDraws draws both baselines for the active players, one sampler
// stream per draw.
func baselineDraws(cfg Config, active []player, forecasts []PlayerForecast) (pace, preseason [][]Line) {
	pace = make([][]Line, len(active))
	preseason = make([][]Line, len(active))
	paceRows := make([]simpleRates, len(active))
	preseasonRows := make([]simpleRates, len(active))
	for j, p := range active {
		pace[j], preseason[j] = make([]Line, cfg.Draws), make([]Line, cfg.Draws)
		paceRows[j] = paceRates(p.history, p.paceAvail, p.goaliePrior)
		if p.kind == projection.PlayerKindGoalie {
			preseasonRows[j] = preseasonGoalieRates(p.goaliePrior)
		} else {
			preseasonRows[j] = preseasonSkaterRates(p.skaterPrior)
		}
	}
	for d := range cfg.Draws {
		s := newSampler(cfg.Seed, baselineStreamBase+uint64(d))
		for j, p := range active {
			games := forecasts[j].ClubGames
			if p.kind == projection.PlayerKindGoalie {
				pace[j][d] = simpleGoalieGames(s, paceRows[j], games)
				preseason[j][d] = simpleGoalieGames(s, preseasonRows[j], games)
				continue
			}
			pace[j][d] = simpleSkaterGames(cfg, s, paceRows[j], games)
			preseason[j][d] = simpleSkaterGames(cfg, s, preseasonRows[j], games)
		}
	}
	return pace, preseason
}
