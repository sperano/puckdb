// Package documentaryview presents documentary evidence as an authenticated,
// league-scoped season story for the browser client.
package documentaryview

import "github.com/sperano/puckdb/internal/documentary"

const (
	TurningPointsAvailable   = "available"
	TurningPointsUnsupported = "unsupported"

	KindStanding = "standing"
	KindMove     = "move"
	KindBench    = "bench"
)

// League is one league the caller may open.
type League struct {
	ID          int32   `json:"id"`
	Name        string  `json:"name"`
	Season      int32   `json:"season"`
	LinkedTeams []int32 `json:"linked_teams"`
}

// Team is one rivalry filter option.
type Team struct {
	ID     int32  `json:"id"`
	Name   string `json:"name"`
	Linked bool   `json:"linked"`
}

// Source is drill-down evidence behind one story event.
type Source struct {
	Kind string `json:"kind"`
	Key  string `json:"key"`
	URL  string `json:"url,omitempty"`
}

// Category is one exact league-category total.
type Category struct {
	Label string   `json:"label"`
	Value *float64 `json:"value,omitempty"`
}

// Event is one filterable season turning point.
type Event struct {
	Date         string     `json:"date"`
	Kind         string     `json:"kind"`
	TeamID       int32      `json:"team_id"`
	TeamName     string     `json:"team_name"`
	PlayerID     int32      `json:"player_id,omitempty"`
	PlayerName   string     `json:"player_name,omitempty"`
	Title        string     `json:"title"`
	Detail       string     `json:"detail"`
	Perspective  string     `json:"perspective"`
	Categories   []Category `json:"categories,omitempty"`
	Sources      []Source   `json:"sources,omitempty"`
	PreviousRank int32      `json:"previous_rank,omitempty"`
	Rank         int32      `json:"rank,omitempty"`
}

// Story is the browser's complete league-scoped payload.
type Story struct {
	League             League               `json:"league"`
	From               string               `json:"from"`
	Through            string               `json:"through"`
	Teams              []Team               `json:"teams"`
	Coverage           documentary.Coverage `json:"coverage"`
	TurningPointsState string               `json:"turning_points_state"`
	TurningPointsNote  string               `json:"turning_points_note,omitempty"`
	Events             []Event              `json:"events"`
}
