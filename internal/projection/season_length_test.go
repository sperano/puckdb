package projection

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	lengthTarget        = 20262027
	lengthLastSeason    = 20252026
	lengthShortSeason   = 20202021
	lengthShortTarget   = 20212022
	lengthTargetGames   = 84
	lengthFullGames     = 82
	lengthShortGames    = 56
	lengthSkater        = 9_001
	lengthIronman       = 9_002
	lengthStarter       = 9_003
	lengthFloatEpsilon  = 1e-9
	lengthStarterGames  = 60
	lengthStarterStarts = 58
)

var lengthAsOf = time.Date(2026, time.September, 20, 0, 0, 0, 0, time.UTC)

func lengthInput(lengths ...SeasonLength) Input {
	return Input{
		TargetSeason: lengthTarget, AsOf: lengthAsOf,
		Skaters: []SkaterSeason{
			skaterSeason(lengthSkater, lengthLastSeason, "C", 41, 10, 10),
			skaterSeason(lengthIronman, lengthLastSeason, "D", lengthFullGames, 5, 20),
		},
		Goalies: []GoalieSeason{
			pinGoalie(lengthStarter, time.Time{}, lengthLastSeason, lengthStarterGames, lengthStarterGames, lengthStarterStarts),
		},
		SeasonLengths: lengths,
	}
}

func gamesPlayed(t *testing.T, snapshot Snapshot, playerID int64) Estimate {
	t.Helper()
	return findProjection(t, snapshot, playerKey(playerID)).Value(StatGamesPlayed)
}

// TestSeasonLengthModelFollowsTargetSeason checks nhl-baseline-v8 projects
// over the target season's 84 games: MaxGames (SeasonGames) becomes 84, a
// skater who played half of an 82-game season expects half of 84, and an
// ironman is no longer capped at 82. nhl-baseline-v7 on the same input keeps
// the 82-game line.
func TestSeasonLengthModelFollowsTargetSeason(t *testing.T) {
	t.Parallel()

	input := lengthInput(
		SeasonLength{Season: lengthLastSeason, ClubGames: lengthFullGames},
		SeasonLength{Season: lengthTarget, ClubGames: lengthTargetGames},
	)
	v8 := mustGenerate(t, versionConfig(SeasonLengthModelVersion), input)
	require.Equal(t, float64(lengthTargetGames), v8.Config.MaxGames)
	require.Equal(t, float64(lengthTargetGames), v8.Config.SeasonGames())
	require.InDelta(t, 42.0, gamesPlayed(t, v8, lengthSkater).Mean, lengthFloatEpsilon)
	require.InDelta(t, float64(lengthTargetGames), gamesPlayed(t, v8, lengthIronman).Mean, lengthFloatEpsilon)
	require.LessOrEqual(t, gamesPlayed(t, v8, lengthIronman).High, float64(lengthTargetGames))

	v7 := mustGenerate(t, versionConfig(GoalieShareModelVersion), input)
	require.Equal(t, float64(DefaultMaxGames), v7.Config.MaxGames)
	require.InDelta(t, 41.0, gamesPlayed(t, v7, lengthSkater).Mean, lengthFloatEpsilon)
	require.InDelta(t, float64(lengthFullGames), gamesPlayed(t, v7, lengthIronman).Mean, lengthFloatEpsilon)
}

// TestSeasonLengthModelScalesShortenedHistorySeason checks a 2020-21 season
// of 56 games counts as a share of its length: 50 games of 56 project 50/56
// of the target season's 82, where nhl-baseline-v7 reads the raw 50.
func TestSeasonLengthModelScalesShortenedHistorySeason(t *testing.T) {
	t.Parallel()

	input := Input{
		TargetSeason: lengthShortTarget, AsOf: time.Date(2021, time.September, 20, 0, 0, 0, 0, time.UTC),
		Skaters: []SkaterSeason{skaterSeason(lengthSkater, lengthShortSeason, "C", 50, 10, 10)},
		Goalies: []GoalieSeason{pinGoalie(lengthStarter, time.Time{}, lengthShortSeason, 42, 42, 40)},
		SeasonLengths: []SeasonLength{
			{Season: lengthShortSeason, ClubGames: lengthShortGames},
			{Season: lengthShortTarget, ClubGames: lengthFullGames},
		},
	}
	v8 := mustGenerate(t, versionConfig(SeasonLengthModelVersion), input)
	require.InDelta(t, 50.0*lengthFullGames/lengthShortGames, gamesPlayed(t, v8, lengthSkater).Mean, lengthFloatEpsilon)
	require.InDelta(t, 42.0*lengthFullGames/lengthShortGames, gamesPlayed(t, v8, lengthStarter).Mean, lengthFloatEpsilon)
	require.InDelta(t, 40.0*lengthFullGames/lengthShortGames, goalieStarts(t, v8, lengthStarter), lengthFloatEpsilon)

	v7 := mustGenerate(t, versionConfig(GoalieShareModelVersion), input)
	require.InDelta(t, 50.0, gamesPlayed(t, v7, lengthSkater).Mean, lengthFloatEpsilon)
	require.InDelta(t, 40.0, goalieStarts(t, v7, lengthStarter), lengthFloatEpsilon)
}

// TestSeasonLengthModelScalesPerGameRatesNot checks the scaling moves games
// and the totals that follow them, never the per-game rates: TOI per game
// and goals per game are the same over 84 games as over 82.
func TestSeasonLengthModelScalesPerGameRatesNot(t *testing.T) {
	t.Parallel()

	known := mustGenerate(t, versionConfig(SeasonLengthModelVersion), lengthInput(
		SeasonLength{Season: lengthLastSeason, ClubGames: lengthFullGames},
		SeasonLength{Season: lengthTarget, ClubGames: lengthTargetGames},
	))
	unknown := mustGenerate(t, versionConfig(SeasonLengthModelVersion), lengthInput(
		SeasonLength{Season: lengthLastSeason, ClubGames: lengthFullGames},
	))
	require.Equal(t, float64(DefaultMaxGames), unknown.Config.MaxGames, "an unknown target length keeps the config's")
	for _, playerID := range []int64{lengthSkater, lengthIronman, lengthStarter} {
		withLength := findProjection(t, known, playerKey(playerID))
		without := findProjection(t, unknown, playerKey(playerID))
		for _, stat := range []Stat{StatGamesPlayed, StatTOISeconds, StatShotsAgainst, StatSaves} {
			if _, ok := withLength.Values[stat]; !ok {
				continue
			}
			perGameKnown := withLength.Value(stat).Mean / known.Config.SeasonGames()
			perGameUnknown := without.Value(stat).Mean / unknown.Config.SeasonGames()
			require.InDelta(t, perGameUnknown, perGameKnown, lengthFloatEpsilon, "player %d %s", playerID, stat)
		}
	}
}

// TestSeasonLengthModelKeepsSeasonsWithoutLength checks a history season
// the input has no length for counts at its raw games.
func TestSeasonLengthModelKeepsSeasonsWithoutLength(t *testing.T) {
	t.Parallel()

	snapshot := mustGenerate(t, versionConfig(SeasonLengthModelVersion), lengthInput(
		SeasonLength{Season: lengthTarget, ClubGames: lengthTargetGames},
	))
	require.InDelta(t, 41.0, gamesPlayed(t, snapshot, lengthSkater).Mean, lengthFloatEpsilon)
}

// TestSeasonLengthGoalieShareUsesTargetLength checks the start share's
// share × MaxGames reads the target season's length: a goalie who started
// every recent game of his club and 58 of 82 last season starts
// blend·84 + (1−blend)·58·84/82.
func TestSeasonLengthGoalieShareUsesTargetLength(t *testing.T) {
	t.Parallel()

	input := lengthInput(
		SeasonLength{Season: lengthLastSeason, ClubGames: lengthFullGames},
		SeasonLength{Season: lengthTarget, ClubGames: lengthTargetGames},
	)
	input.TargetTeams = []PlayerTeam{{PlayerID: lengthStarter, TeamID: pinClubID}}
	input.GoalieStarts = []GoalieStart{{
		TeamID: pinClubID, PlayerID: lengthStarter, Season: lengthLastSeason,
		GameDate: time.Date(2026, time.April, 10, 0, 0, 0, 0, time.UTC), RecencyRank: 1, RegularSeasonRank: 1,
	}}
	cfg := versionConfig(SeasonLengthModelVersion)
	snapshot := mustGenerate(t, cfg, input)
	want := cfg.GoalieShareBlend*lengthTargetGames +
		(1-cfg.GoalieShareBlend)*lengthStarterStarts*lengthTargetGames/lengthFullGames
	require.InDelta(t, want, goalieStarts(t, snapshot, lengthStarter), lengthFloatEpsilon)
}

func TestSeasonLengthModelRefusesInvalidLengths(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		lengths []SeasonLength
		want    string
	}{
		{"zero", []SeasonLength{{Season: lengthLastSeason}}, "season 20252026 length must be positive and finite, got 0"},
		{"negative", []SeasonLength{{Season: lengthLastSeason, ClubGames: -1}}, "season 20252026 length must be positive and finite, got -1"},
		{"not a number", []SeasonLength{{Season: lengthTarget, ClubGames: math.NaN()}}, "season 20262027 length must be positive and finite, got NaN"},
		{"conflicting", []SeasonLength{
			{Season: lengthTarget, ClubGames: lengthTargetGames}, {Season: lengthTarget, ClubGames: lengthFullGames},
		}, "season 20262027 has conflicting lengths 84 and 82"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Generate(versionConfig(SeasonLengthModelVersion), lengthInput(tc.lengths...))
			require.EqualError(t, err, tc.want)
		})
	}

	repeated := lengthInput(
		SeasonLength{Season: lengthTarget, ClubGames: lengthTargetGames},
		SeasonLength{Season: lengthTarget, ClubGames: lengthTargetGames},
	)
	snapshot := mustGenerate(t, versionConfig(SeasonLengthModelVersion), repeated)
	require.Equal(t, float64(lengthTargetGames), snapshot.Config.MaxGames, "a repeated identical length is accepted")

	_, err := Generate(versionConfig(GoalieShareModelVersion), lengthInput(SeasonLength{Season: lengthLastSeason}))
	require.NoError(t, err, "earlier versions never read the lengths")
}

// TestSeasonLengthSourceHash checks nhl-baseline-v8's source hash covers the
// lengths it reads (the history window and the target season) and no other,
// and that earlier versions' hashes ignore them.
func TestSeasonLengthSourceHash(t *testing.T) {
	t.Parallel()

	base := []SeasonLength{
		{Season: lengthLastSeason, ClubGames: lengthFullGames}, {Season: lengthTarget, ClubGames: lengthTargetGames},
	}
	hash := func(cfg Config, lengths []SeasonLength) string {
		t.Helper()
		hash, err := sourceDataHash(cfg, lengthInput(lengths...))
		require.NoError(t, err)
		return hash
	}
	v8 := versionConfig(SeasonLengthModelVersion)
	reference := hash(v8, base)
	require.NotEqual(t, reference, hash(v8, []SeasonLength{base[0], {Season: lengthTarget, ClubGames: lengthFullGames}}), "target length")
	require.NotEqual(t, reference, hash(v8, []SeasonLength{{Season: lengthLastSeason, ClubGames: lengthShortGames}, base[1]}), "history length")
	outside := append(append([]SeasonLength{}, base...),
		SeasonLength{Season: 20102011, ClubGames: lengthFullGames}, SeasonLength{Season: 20272028, ClubGames: lengthTargetGames})
	require.Equal(t, reference, hash(v8, outside), "lengths outside the window and the target")

	v7 := versionConfig(GoalieShareModelVersion)
	require.Equal(t, hash(v7, nil), hash(v7, base))
}
