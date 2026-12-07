package forecast

// Helpers building a small synthetic season for the Simulate and Evaluate
// tests: three clubs, nine skaters (six projected, three not), three goalies
// (one a dressed backup), six games played before the cutoff and four
// scheduled in the window that follows it.

import (
	"time"

	"github.com/sperano/puckdb/internal/projection"
)

const (
	fxSeason = 20242025

	fxClubA int64 = 1
	fxClubB int64 = 2
	fxClubC int64 = 3

	// Skaters: club A has four (104 played one game, long before the
	// cutoff), clubs B and C fewer. 103, 104 and 203 have no projection.
	fxA1, fxA2, fxA3, fxA4 int64 = 101, 102, 103, 104
	fxB1, fxB2, fxB3       int64 = 201, 202, 203
	fxC1, fxC2             int64 = 301, 302
	// Goalies: A has a starter and a backup, B a starter, C none.
	fxGoalieA, fxBackupA, fxGoalieB int64 = 191, 192, 291

	fxToi         = 1100
	fxGoalieStart = RegulationSeconds
)

func fxDate(month time.Month, day int) time.Time {
	return time.Date(2024, month, day, 0, 0, 0, 0, time.UTC)
}

var (
	fxStart   = fxDate(time.October, 4)
	fxCutoff  = fxDate(time.November, 1)
	fxThrough = fxDate(time.November, 7)
)

// fxSeasonData is the synthetic season.
type fxSeasonData struct {
	Prior    projection.Snapshot
	Played   []Game
	Schedule []Game
	Skaters  []SkaterGame
	Goalies  []GoalieGame
}

// input is the forecast input of the season at the cutoff.
func (f fxSeasonData) input() Input {
	return Input{
		Season: fxSeason, Cutoff: fxCutoff, From: fxCutoff, Through: fxThrough,
		Prior: f.Prior, Played: f.Played, Schedule: f.Schedule, Skaters: f.Skaters, Goalies: f.Goalies,
	}
}

// fxPlayed lists the games played before the cutoff: club A plays 1, 2, 4,
// 5 and 6, club B 1, 3, 4 and 6, club C 2, 3 and 5.
var fxPlayed = []Game{
	{ID: 1, Date: fxDate(time.October, 15), HomeTeamID: fxClubA, AwayTeamID: fxClubB},
	{ID: 2, Date: fxDate(time.October, 17), HomeTeamID: fxClubC, AwayTeamID: fxClubA},
	{ID: 3, Date: fxDate(time.October, 19), HomeTeamID: fxClubB, AwayTeamID: fxClubC},
	{ID: 4, Date: fxDate(time.October, 22), HomeTeamID: fxClubB, AwayTeamID: fxClubA},
	{ID: 5, Date: fxDate(time.October, 25), HomeTeamID: fxClubA, AwayTeamID: fxClubC},
	{ID: 6, Date: fxDate(time.October, 28), HomeTeamID: fxClubB, AwayTeamID: fxClubA},
}

// fxSchedule lists the window's games: club A plays 11, 12 and 14, club B
// 11, 13 and 14, club C 12 and 13.
var fxSchedule = []Game{
	{ID: 11, Date: fxDate(time.November, 2), HomeTeamID: fxClubA, AwayTeamID: fxClubB},
	{ID: 12, Date: fxDate(time.November, 4), HomeTeamID: fxClubC, AwayTeamID: fxClubA},
	{ID: 13, Date: fxDate(time.November, 5), HomeTeamID: fxClubB, AwayTeamID: fxClubC},
	{ID: 14, Date: fxDate(time.November, 7), HomeTeamID: fxClubA, AwayTeamID: fxClubB},
}

// fxSkaterSpec is a skater of the fixture: his club, position and the games
// (IDs) he missed.
type fxSkaterSpec struct {
	id        int64
	team      int64
	position  string
	projected bool
	missed    []int64
	onlyGame  int64 // when set, the only game he played
}

var fxSkaters = []fxSkaterSpec{
	{id: fxA1, team: fxClubA, position: "C", projected: true},
	{id: fxA2, team: fxClubA, position: "D", projected: true, missed: []int64{2}},
	{id: fxA3, team: fxClubA, position: "L"},
	{id: fxA4, team: fxClubA, position: "L", onlyGame: 1},
	{id: fxB1, team: fxClubB, position: "C", projected: true},
	{id: fxB2, team: fxClubB, position: "D", projected: true},
	{id: fxB3, team: fxClubB, position: "L"},
	{id: fxC1, team: fxClubC, position: "C", projected: true},
	{id: fxC2, team: fxClubC, position: "L", projected: true},
}

func (s fxSkaterSpec) played(game Game) bool {
	if game.HomeTeamID != s.team && game.AwayTeamID != s.team {
		return false
	}
	if s.onlyGame != 0 {
		return game.ID == s.onlyGame
	}
	for _, m := range s.missed {
		if m == game.ID {
			return false
		}
	}
	return true
}

// fxSkaterRow is the deterministic box-score line of a skater in a game:
// goals never exceed shots, and centres take faceoffs.
func fxSkaterRow(s fxSkaterSpec, g Game) SkaterGame {
	k := int(s.id) + int(g.ID)
	row := SkaterGame{
		PlayerID: s.id, GameID: g.ID, TeamID: s.team, Date: g.Date, Position: s.position,
		TOISeconds: fxToi, ShotsOnGoal: 1 + k%4, Hits: 1 + k%3, BlockedShots: k % 2,
		PlusMinus: k%3 - 1,
	}
	if k%5 == 0 {
		row.Goals = 1
	}
	if k%3 == 0 {
		row.Assists = 1
	}
	if k%7 == 0 {
		row.PenaltyMinutes = 2
	}
	if s.position == "C" {
		row.FaceoffsWon, row.FaceoffsLost = 8, 7
	}
	return row
}

// fxGoalieRow is a goalie's line in a game: a start (26 saves on 28 shots)
// or a dressed backup.
func fxGoalieRow(id, team int64, g Game, started bool) GoalieGame {
	row := GoalieGame{PlayerID: id, GameID: g.ID, TeamID: team, Date: g.Date}
	if started {
		row.Started, row.Won = true, g.ID%2 == 0
		row.TOISeconds, row.ShotsAgainst, row.Saves, row.GoalsAgainst = fxGoalieStart, 28, 26, 2
	}
	return row
}

// fxSeasonOf builds the season. With backupStarts the backup of club A
// started game 4 and has a projection of 20 starts, so both of A's goalies
// share its starts; otherwise he never starts and projects none.
func fxSeasonOf(backupStarts bool) fxSeasonData {
	f := fxSeasonData{Played: fxPlayed, Schedule: fxSchedule, Prior: fxPrior(backupStarts)}
	for _, g := range fxPlayed {
		for _, s := range fxSkaters {
			if s.played(g) {
				f.Skaters = append(f.Skaters, fxSkaterRow(s, g))
			}
		}
		f.Goalies = append(f.Goalies, fxGoalieRows(g, backupStarts)...)
	}
	return f
}

func fxGoalieRows(g Game, backupStarts bool) []GoalieGame {
	var rows []GoalieGame
	if g.HomeTeamID == fxClubA || g.AwayTeamID == fxClubA {
		backupStart := backupStarts && g.ID == 4
		rows = append(rows, fxGoalieRow(fxGoalieA, fxClubA, g, !backupStart), fxGoalieRow(fxBackupA, fxClubA, g, backupStart))
	}
	if g.HomeTeamID == fxClubB || g.AwayTeamID == fxClubB {
		rows = append(rows, fxGoalieRow(fxGoalieB, fxClubB, g, true))
	}
	return rows
}

// fxPrior is the preseason projection: a line for every projected skater
// and goalie, as of the season's first day.
func fxPrior(backupStarts bool) projection.Snapshot {
	snapshot := projection.Snapshot{TargetSeason: fxSeason, AsOf: fxStart, Config: projection.DefaultConfig()}
	for _, s := range fxSkaters {
		if s.projected {
			snapshot.Players = append(snapshot.Players, fxSkaterProjection(s))
		}
	}
	backupGames := 0.0
	if backupStarts {
		backupGames = 20
	}
	snapshot.Players = append(snapshot.Players,
		fxGoalieProjection(fxGoalieA, fxClubA, 60, 0.91),
		fxGoalieProjection(fxBackupA, fxClubA, backupGames, 0.90),
		fxGoalieProjection(fxGoalieB, fxClubB, 55, 0.92),
	)
	return snapshot
}

func fxEstimates(values map[projection.Stat]float64) map[projection.Stat]projection.Estimate {
	result := make(map[projection.Stat]projection.Estimate, len(values))
	for stat, mean := range values {
		result[stat] = projection.Estimate{Mean: mean, Low: mean * 0.8, High: mean * 1.2}
	}
	return result
}

func fxSkaterProjection(s fxSkaterSpec) projection.PlayerProjection {
	id, team := s.id, s.team
	values := map[projection.Stat]float64{
		projection.StatGamesPlayed: 70, projection.StatTOISeconds: 70 * fxToi,
		projection.StatGoals: 20, projection.StatAssists: 30, projection.StatShotsOnGoal: 200,
		projection.StatPenaltyMinutes: 30, projection.StatHits: 80, projection.StatBlockedShots: 50,
		projection.StatPowerPlayPoints: 15, projection.StatPlusMinus: 5,
	}
	if s.position == "C" {
		values[projection.StatFaceoffsWon], values[projection.StatFaceoffsLost] = 400, 350
	}
	return projection.PlayerProjection{
		PlayerKey: "skater", PlayerID: &id, TeamID: &team, Kind: projection.PlayerKindSkater,
		Position: s.position, Values: fxEstimates(values),
	}
}

// fxGoalieProjection projects starts as games played, a 28-shot night
// and save percentage sv.
func fxGoalieProjection(id, team int64, starts, sv float64) projection.PlayerProjection {
	const shotsPerStart = 28.0
	shots := starts * shotsPerStart
	games := starts
	if starts == 0 {
		// A backup who never starts still projects one dressed game, so his
		// projection has ice time and is no cohort stand-in.
		games, shots = 1, shotsPerStart
	}
	values := map[projection.Stat]float64{
		projection.StatGamesPlayed: games, projection.StatGamesStarted: starts,
		projection.StatTOISeconds:   games * fxGoalieStart,
		projection.StatShotsAgainst: shots, projection.StatSaves: shots * sv,
		projection.StatWins: starts / 2, projection.StatShutouts: starts / 20,
	}
	return projection.PlayerProjection{
		PlayerKey: "goalie", PlayerID: &id, TeamID: &team, Kind: projection.PlayerKindGoalie,
		Position: "G", Values: fxEstimates(values),
	}
}

// fxLine builds a Line from its non-zero counts.
func fxLine(counts map[lineStat]int32) Line {
	var line Line
	for stat, n := range counts {
		line[stat] = n
	}
	return line
}
