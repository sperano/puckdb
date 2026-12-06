package documentaryview

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/sperano/puckdb/internal/documentary"
)

// BuildInput is the loaded evidence and labels for one authorized league.
type BuildInput struct {
	League          League
	Teams           []Team
	PlayerNames     map[int32]string
	Timeline        documentary.Timeline
	TurningPoints   documentary.TurningPoints
	TurningPointErr error
}

// Build makes a stable, filterable story. Unsupported category rules retain
// timeline coverage instead of making the whole documentary unavailable.
func Build(in BuildInput) Story {
	story := Story{League: in.League, From: in.Timeline.From, Through: in.Timeline.To,
		Teams: slices.Clone(in.Teams), Coverage: in.Timeline.Coverage,
		TurningPointsState: TurningPointsAvailable, Events: []Event{}}
	if in.TurningPointErr != nil {
		story.TurningPointsState = TurningPointsUnsupported
		story.TurningPointsNote = in.TurningPointErr.Error()
		return story
	}
	teamNames := make(map[int32]string, len(in.Teams))
	for _, team := range in.Teams {
		teamNames[team.ID] = team.Name
	}
	for _, swing := range in.TurningPoints.StandingsSwings {
		story.Events = append(story.Events, standingEvent(swing, teamNames[swing.TeamID]))
	}
	for _, move := range in.TurningPoints.MoveProduction {
		story.Events = append(story.Events, productionEvent(KindMove, move, teamNames, in.PlayerNames))
	}
	for _, bench := range in.TurningPoints.BenchProduction {
		story.Events = append(story.Events, productionEvent(KindBench, bench, teamNames, in.PlayerNames))
	}
	sort.SliceStable(story.Events, func(i, j int) bool {
		if story.Events[i].Date != story.Events[j].Date {
			return story.Events[i].Date < story.Events[j].Date
		}
		if story.Events[i].TeamID != story.Events[j].TeamID {
			return story.Events[i].TeamID < story.Events[j].TeamID
		}
		return story.Events[i].Title < story.Events[j].Title
	})
	return story
}

func standingEvent(s documentary.StandingSwing, teamName string) Event {
	direction := "rose"
	if s.Places < 0 {
		direction = "fell"
	}
	detail := fmt.Sprintf("Official rank %s from %d to %d", direction, s.PreviousRank, s.Rank)
	if s.Tied {
		detail += "; at least one rank was tied"
	}
	return Event{Date: s.Date, Kind: KindStanding, TeamID: s.TeamID, TeamName: teamName,
		Title: fmt.Sprintf("%s changed places", displayTeam(teamName, s.TeamID)), Detail: detail,
		Perspective: s.Perspective, Sources: sourcesOf(s.SourceKeys), PreviousRank: s.PreviousRank, Rank: s.Rank}
}

func productionEvent(kind string, p documentary.ProductionAttribution, teams map[int32]string,
	players map[int32]string,
) Event {
	player := players[p.PlayerID]
	if player == "" {
		player = fmt.Sprintf("Player %d", p.PlayerID)
	}
	title, detail := player+" after "+p.MoveType, fmt.Sprintf("Production over %d roster days", p.Days)
	date := p.DecisionDate
	if kind == KindBench {
		title, detail, date = player+" on the bench", fmt.Sprintf("Production left on the bench over %d days", p.Days), p.From
	}
	sourceKeys := slices.Clone(p.SourceKeys)
	if p.MoveKey != "" {
		sourceKeys = append(sourceKeys, p.MoveKey)
	}
	return Event{Date: date, Kind: kind, TeamID: p.TeamID, TeamName: teams[p.TeamID],
		PlayerID: p.PlayerID, PlayerName: player, Title: title, Detail: detail,
		Perspective: p.Perspective, Categories: categoriesOf(p.Categories), Sources: sourcesOf(sourceKeys)}
}

func categoriesOf(values []documentary.CategoryTotal) []Category {
	result := make([]Category, len(values))
	for i, value := range values {
		result[i] = Category{Label: value.Label, Value: value.Value}
	}
	return result
}

func sourcesOf(keys []string) []Source {
	slices.Sort(keys)
	keys = slices.Compact(keys)
	result := make([]Source, 0, len(keys))
	for _, key := range keys {
		source := Source{Kind: sourceKind(key), Key: key}
		if strings.HasPrefix(key, "game:") {
			if id, err := strconv.ParseInt(strings.TrimPrefix(key, "game:"), 10, 64); err == nil && id > 0 {
				source.URL = fmt.Sprintf("/replay/?game=%d", id)
			}
		}
		result = append(result, source)
	}
	return result
}

func sourceKind(key string) string {
	switch {
	case strings.HasPrefix(key, "game:"):
		return "game"
	case strings.Contains(key, ".tr.") || strings.Contains(key, ".transaction."):
		return "move"
	default:
		return "record"
	}
}

func displayTeam(name string, id int32) string {
	if name != "" {
		return name
	}
	return fmt.Sprintf("Team %d", id)
}
