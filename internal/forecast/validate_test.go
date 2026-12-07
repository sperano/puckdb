package forecast

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/projection"
)

func validInput() Input {
	return Input{
		Season:  20252026,
		Cutoff:  date(10),
		From:    date(10),
		Through: date(20),
		Played:  []Game{{ID: 1, Date: date(9)}},
		Schedule: []Game{
			{ID: 2, Date: date(10), HomeTeamID: 10, AwayTeamID: 20},
			{ID: 3, Date: date(20), HomeTeamID: 20, AwayTeamID: 10},
		},
		Skaters: []SkaterGame{{PlayerID: 1, GameID: 1, Date: date(9)}},
		Goalies: []GoalieGame{{PlayerID: 2, GameID: 1, Date: date(9)}},
	}
}

func withPrior(in Input, mutate func(*projection.Snapshot)) Input {
	in.Prior = projection.Snapshot{
		TargetSeason: in.Season,
		AsOf:         date(1),
		Config:       projConfig(),
		Players:      []projection.PlayerProjection{{PlayerKey: "p"}},
	}
	mutate(&in.Prior)
	return in
}

func TestValidateInputAccepts(t *testing.T) {
	tests := []struct {
		name string
		in   Input
	}{
		{"valid", validInput()},
		{"empty window of one day", func() Input {
			in := validInput()
			in.Through = in.From
			in.Schedule = []Game{{ID: 2, Date: date(10), HomeTeamID: 10, AwayTeamID: 20}}
			return in
		}()},
		{"empty prior of any season", func() Input {
			in := validInput()
			in.Prior = projection.Snapshot{TargetSeason: 1, AsOf: date(30)}
			return in
		}()},
		{"from after cutoff", func() Input {
			in := validInput()
			in.From = date(12)
			in.Schedule = []Game{{ID: 2, Date: date(12), HomeTeamID: 10, AwayTeamID: 20}}
			return in
		}()},
		{"prior as of the cutoff", withPrior(validInput(), func(s *projection.Snapshot) { s.AsOf = date(10) })},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, validateInput(tt.in))
		})
	}
}

func TestValidateInputRejects(t *testing.T) {
	tests := []struct {
		name   string
		in     Input
		kind   error
		detail string
	}{
		{"missing cutoff", mutated(func(in *Input) { in.Cutoff = time.Time{} }), ErrWindow, "required"},
		{"missing from", mutated(func(in *Input) { in.From = time.Time{} }), ErrWindow, "required"},
		{"missing through", mutated(func(in *Input) { in.Through = time.Time{} }), ErrWindow, "required"},
		{"from before cutoff", mutated(func(in *Input) { in.From = date(9) }), ErrWindow,
			"from 2025-10-09 is before the cutoff 2025-10-10"},
		{"through before from", mutated(func(in *Input) { in.Through = date(9) }), ErrWindow,
			"through 2025-10-09 is before from 2025-10-10"},
		{"skater on the cutoff day", mutated(func(in *Input) {
			in.Skaters = append(in.Skaters, SkaterGame{PlayerID: 7, GameID: 4, Date: date(10)})
		}), ErrLeakage, "skater 7 in game 4 on 2025-10-10"},
		{"skater after the cutoff", mutated(func(in *Input) {
			in.Skaters = append(in.Skaters, SkaterGame{PlayerID: 7, GameID: 4, Date: date(15)})
		}), ErrLeakage, "skater 7"},
		{"goalie on the cutoff day", mutated(func(in *Input) {
			in.Goalies = append(in.Goalies, GoalieGame{PlayerID: 8, GameID: 5, Date: date(10)})
		}), ErrLeakage, "goalie 8 in game 5 on 2025-10-10"},
		{"played game on the cutoff day", mutated(func(in *Input) {
			in.Played = append(in.Played, Game{ID: 6, Date: date(10)})
		}), ErrLeakage, "played game 6 on 2025-10-10"},
		{"schedule game before the window", mutated(func(in *Input) {
			in.Schedule = append(in.Schedule, Game{ID: 6, Date: date(9), HomeTeamID: 10, AwayTeamID: 20})
		}), ErrWindow, "scheduled game 6 on 2025-10-09 is outside the window"},
		{"schedule game after the window", mutated(func(in *Input) {
			in.Schedule = append(in.Schedule, Game{ID: 6, Date: date(21), HomeTeamID: 10, AwayTeamID: 20})
		}), ErrWindow, "scheduled game 6 on 2025-10-21 is outside the window"},
		{"duplicate played game", mutated(func(in *Input) {
			in.Played = append(in.Played, Game{ID: 1, Date: date(8)})
		}), ErrWindow, "game 1 listed twice"},
		{"game both played and scheduled", mutated(func(in *Input) {
			in.Schedule = append(in.Schedule, Game{ID: 1, Date: date(12), HomeTeamID: 10, AwayTeamID: 20})
		}), ErrWindow, "game 1 listed twice"},
		{"duplicate scheduled game", mutated(func(in *Input) {
			in.Schedule = append(in.Schedule, Game{ID: 2, Date: date(12), HomeTeamID: 10, AwayTeamID: 20})
		}), ErrWindow, "game 2 listed twice"},
		{"scheduled game without a home club", mutated(func(in *Input) {
			in.Schedule = append(in.Schedule, Game{ID: 6, Date: date(12), AwayTeamID: 20})
		}), ErrWindow, "game 6 has no club on a side"},
		{"scheduled game without an away club", mutated(func(in *Input) {
			in.Schedule = append(in.Schedule, Game{ID: 6, Date: date(12), HomeTeamID: 10})
		}), ErrWindow, "game 6 has no club on a side"},
		{"scheduled game with one club on both sides", mutated(func(in *Input) {
			in.Schedule = append(in.Schedule, Game{ID: 6, Date: date(12), HomeTeamID: 10, AwayTeamID: 10})
		}), ErrWindow, "game 6 has club 10 on both sides"},
		{"prior of another season", withPrior(validInput(), func(s *projection.Snapshot) { s.TargetSeason = 20242025 }),
			ErrPriorMismatch, "projection of season 20242025 for season 20252026"},
		{"prior as of after the cutoff", withPrior(validInput(), func(s *projection.Snapshot) { s.AsOf = date(11) }),
			ErrPriorMismatch, "projection as of 2025-10-11 is after the cutoff 2025-10-10"},
		{"prior without season games", withPrior(validInput(), func(s *projection.Snapshot) { s.Config.MaxGames = 0 }),
			ErrPriorMismatch, "spreads its totals over no games"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateInput(tt.in)
			require.ErrorIs(t, err, tt.kind)
			require.ErrorContains(t, err, tt.detail)
		})
	}
}

func TestValidateInputErrorKindsAreDistinct(t *testing.T) {
	err := validateInput(mutated(func(in *Input) { in.Played[0].Date = date(10) }))
	require.ErrorIs(t, err, ErrLeakage)
	require.NotErrorIs(t, err, ErrWindow)
	require.NotErrorIs(t, err, ErrPriorMismatch)
}

func mutated(f func(*Input)) Input {
	in := validInput()
	f(&in)
	return in
}
