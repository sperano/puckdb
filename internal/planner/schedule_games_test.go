package planner

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func mergeConstraints() Constraints {
	return Constraints{DayZone: dayZone}
}

func TestMergeGamesTakesScheduledGamesPastTheImportedDays(t *testing.T) {
	start := time.Date(2026, 12, 10, 0, 30, 0, 0, time.UTC) // 16:30 Pacific on 12-09
	imported := []importedGame{
		{Game: Game{ID: 1, HomeTeamID: 10, AwayTeamID: 20, Day: day(12, 7), Playable: true}, Date: day(12, 7)},
	}
	scheduled := map[int64]ScheduledGame{
		1: {ID: 1, HomeTeamID: 10, AwayTeamID: 20, Date: day(12, 7), Playable: true},
		2: {ID: 2, HomeTeamID: 30, AwayTeamID: 10, Date: day(12, 9), Start: start, Playable: true},
		3: {ID: 3, HomeTeamID: 10, AwayTeamID: 40, Date: day(12, 14), Playable: true}, // after the window
		4: {ID: 4, HomeTeamID: 10, AwayTeamID: 40, Date: day(12, 6), Playable: true},  // before it
	}

	games := mergeGames(mergeConstraints(), day(12, 7), day(12, 13), imported, scheduled)

	assert.Equal(t, []Game{
		{ID: 1, HomeTeamID: 10, AwayTeamID: 20, Day: day(12, 7), Playable: true},
		{ID: 2, HomeTeamID: 30, AwayTeamID: 10, Day: day(12, 9), Start: start, Playable: true},
	}, games)
}

func TestMergeGamesKeepsImportedGamesNoScheduleLists(t *testing.T) {
	imported := []importedGame{
		{Game: Game{ID: 5, HomeTeamID: 20, AwayTeamID: 30, Day: day(12, 8)}, Date: day(12, 8)},
		{Game: Game{ID: 6, HomeTeamID: 20, AwayTeamID: 40, Day: day(12, 9), Playable: true}, Date: day(12, 9)},
	}
	scheduled := map[int64]ScheduledGame{
		7: {ID: 7, HomeTeamID: 10, AwayTeamID: 50, Date: day(12, 8), Playable: true},
	}

	games := mergeGames(mergeConstraints(), day(12, 7), day(12, 13), imported, scheduled)

	assert.Equal(t, []Game{
		{ID: 5, HomeTeamID: 20, AwayTeamID: 30, Day: day(12, 8)},
		{ID: 7, HomeTeamID: 10, AwayTeamID: 50, Day: day(12, 8), Playable: true},
		{ID: 6, HomeTeamID: 20, AwayTeamID: 40, Day: day(12, 9), Playable: true},
	}, games)
}

func TestMergeGamesHandlesPostponedGames(t *testing.T) {
	tests := []struct {
		name      string
		imported  []importedGame
		scheduled ScheduledGame
		want      []Game
	}{
		{
			name:      "postponed in the schedule",
			scheduled: ScheduledGame{ID: 8, HomeTeamID: 10, AwayTeamID: 20, Date: day(12, 9)},
			want:      []Game{{ID: 8, HomeTeamID: 10, AwayTeamID: 20, Day: day(12, 9)}},
		},
		{
			name: "postponed in the imported row, not in the cached schedule",
			imported: []importedGame{
				{Game: Game{ID: 8, HomeTeamID: 10, AwayTeamID: 20, Day: day(12, 9)}, Date: day(12, 9)},
			},
			scheduled: ScheduledGame{ID: 8, HomeTeamID: 10, AwayTeamID: 20, Date: day(12, 9), Playable: true},
			want:      []Game{{ID: 8, HomeTeamID: 10, AwayTeamID: 20, Day: day(12, 9)}},
		},
		{
			name: "rescheduled inside the window",
			imported: []importedGame{
				{Game: Game{ID: 8, HomeTeamID: 10, AwayTeamID: 20, Day: day(12, 8)}, Date: day(12, 8)},
			},
			scheduled: ScheduledGame{ID: 8, HomeTeamID: 10, AwayTeamID: 20, Date: day(12, 12), Playable: true},
			want:      []Game{{ID: 8, HomeTeamID: 10, AwayTeamID: 20, Day: day(12, 12), Playable: true}},
		},
		{
			name: "rescheduled out of the window",
			imported: []importedGame{
				{Game: Game{ID: 8, HomeTeamID: 10, AwayTeamID: 20, Day: day(12, 8)}, Date: day(12, 8)},
			},
			scheduled: ScheduledGame{ID: 8, HomeTeamID: 10, AwayTeamID: 20, Date: day(12, 20), Playable: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheduled := map[int64]ScheduledGame{tt.scheduled.ID: tt.scheduled}

			games := mergeGames(mergeConstraints(), day(12, 7), day(12, 13), tt.imported, scheduled)

			assert.Equal(t, tt.want, games)
		})
	}
}
