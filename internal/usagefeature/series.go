package usagefeature

import "time"

// Observation is one game's input to one metric: its numerator and
// denominator in raw units (seconds, games, shots), and whether the game
// has the input. A metric over a window sums the covered observations.
type Observation struct {
	Numerator, Denominator float64
	Covered                bool
}

// observe builds a covered observation.
func observe(num, den float64) Observation {
	return Observation{Numerator: num, Denominator: den, Covered: true}
}

// SkaterGameUsage is a skater's input to each metric in one game played;
// the units are those of the SkaterUsage metric of the same name, before
// scaling.
type SkaterGameUsage struct {
	GameID, TeamID   int64
	Date             time.Time
	TOI              Observation // seconds / 1
	Even             Observation // seconds / 1, shift chart
	PowerPlay        Observation // seconds / 1, shift chart
	ShortHanded      Observation // seconds / 1, shift chart
	PowerPlayShare   Observation // skater's / club's power-play seconds
	ShortHandedShare Observation // skater's / club's short-handed seconds
	Shots            Observation // shots / TOI seconds
	ShotAttempts     Observation // attempts / TOI seconds, play by play
	PowerPlayPoints  Observation // points / 1, game logs
}

// SkaterSeries is a skater's games played, in date order.
type SkaterSeries struct {
	PlayerID int64
	Games    []SkaterGameUsage
}

// GoalieClubGame is one game of a goalie's current club, played or not.
type GoalieClubGame struct {
	GameID       int64
	Date         time.Time
	Lineup       bool        // the club's box score lists its goalies; false: Dressed is unknown
	Dressed      bool        // listed in the club's box score
	Appeared     bool        // time on ice > 0
	Start        Observation // started / 1; covered when the club's starter is known
	ShotsAgainst Observation // shots against / TOI seconds; covered on an appearance
}

// GoalieSeries is the games of a goalie's current club (the club of his
// latest box-score row, dressed or played) since his latest stint with it
// began, in date order: the club's games before he joined it are not his.
type GoalieSeries struct {
	PlayerID, TeamID int64
	Games            []GoalieClubGame
}

// Series is one season's per-game usage inputs up to the cutoff: what
// Extract sums into windows, kept game by game for change detection.
type Series struct {
	Season             int
	Cutoff             time.Time
	CalculationVersion string
	Games              []Game         // final games, date order
	Skaters            []SkaterSeries // by player
	Goalies            []GoalieSeries // by player
}

// ExtractSeries returns the per-game inputs of one season up to in.Cutoff,
// with Extract's validation and definitions.
func ExtractSeries(in Input) (Series, error) {
	s, err := normalize(in)
	if err != nil {
		return Series{}, err
	}
	out := Series{
		Season: in.Season, Cutoff: dateOnly(in.Cutoff), CalculationVersion: CalculationVersion,
		Games: s.games,
	}
	for _, rows := range byPlayer(s.skaters, func(r SkaterGame) int64 { return r.PlayerID }) {
		out.Skaters = append(out.Skaters, SkaterSeries{PlayerID: rows[0].PlayerID, Games: s.skaterGames(rows)})
	}
	for _, rows := range byPlayer(s.goalies, func(r GoalieGame) int64 { return r.PlayerID }) {
		if g, ok := s.goalieSeries(rows); ok {
			out.Goalies = append(out.Goalies, g)
		}
	}
	return out, nil
}

func (s *season) skaterGames(rows []SkaterGame) []SkaterGameUsage {
	out := make([]SkaterGameUsage, len(rows))
	for i, r := range rows {
		out[i] = s.skaterGame(r)
	}
	return out
}

// skaterGame reads every input of one box-score row.
func (s *season) skaterGame(r SkaterGame) SkaterGameUsage {
	game := s.games[s.order[r.GameID]]
	toi := float64(r.TOISeconds)
	u := SkaterGameUsage{
		GameID: r.GameID, TeamID: r.TeamID, Date: game.Date,
		TOI:   observe(toi, 1),
		Shots: observe(float64(r.ShotsOnGoal), toi),
	}
	if strength, ok := s.strength[gamePlayer{r.GameID, r.PlayerID}]; game.ShiftChart && ok {
		club := s.clubStrength[gamePlayer{r.GameID, r.TeamID}]
		u.Even = observe(float64(strength.Even), 1)
		u.PowerPlay = observe(float64(strength.PowerPlay), 1)
		u.ShortHanded = observe(float64(strength.ShortHanded), 1)
		u.PowerPlayShare = observe(float64(strength.PowerPlay), float64(club.PowerPlay))
		u.ShortHandedShare = observe(float64(strength.ShortHanded), float64(club.ShortHanded))
	}
	if game.PlayByPlay {
		u.ShotAttempts = observe(float64(s.attempts[gamePlayer{r.GameID, r.PlayerID}]), toi)
	}
	if game.Logs == LogsImported {
		u.PowerPlayPoints = observe(float64(r.PowerPlayPoints), 1)
	}
	return u
}

// goalieSeries is the goalie's current club's games since his latest stint
// with it began; false for a goalie who never appeared.
func (s *season) goalieSeries(rows []GoalieGame) (GoalieSeries, bool) {
	club, first, ok := currentStint(rows)
	if !ok {
		return GoalieSeries{}, false
	}
	mine := map[int64]GoalieGame{}
	for _, r := range rows[first:] {
		mine[r.GameID] = r
	}
	out := GoalieSeries{PlayerID: rows[0].PlayerID, TeamID: club}
	since := s.order[rows[first].GameID]
	for _, g := range s.clubGames(club) {
		if s.order[g.ID] >= since {
			out.Games = append(out.Games, s.goalieClubGame(g, club, mine))
		}
	}
	return out, true
}

func (s *season) goalieClubGame(g Game, club int64, mine map[int64]GoalieGame) GoalieClubGame {
	u := GoalieClubGame{GameID: g.ID, Date: g.Date, Lineup: len(s.clubGoalies[gamePlayer{g.ID, club}]) > 0}
	row, played := mine[g.ID]
	u.Dressed = played
	if played && row.TOISeconds > 0 {
		u.Appeared = true
		u.ShotsAgainst = observe(float64(row.ShotsAgainst), float64(row.TOISeconds))
	}
	if s.starterKnown(g.ID, club) {
		started := 0.0
		if played && *row.Starter {
			started = 1
		}
		u.Start = observe(started, 1)
	}
	return u
}
