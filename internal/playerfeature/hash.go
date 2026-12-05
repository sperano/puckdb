package playerfeature

import (
	"fmt"
	"time"

	"github.com/sperano/puckdb/internal/canonhash"
)

// hashInput is the canonical shape of a snapshot's input identity
// (player_feature_snapshots.input_hash): the season, the cutoff, every game
// with its state, and the box-score rows of the final games, in normalize's
// order. Changing it changes every stored hash: bump CalculationVersion.
type hashInput struct {
	Season  int          `json:"season"`
	Cutoff  string       `json:"cutoff"`
	Games   []hashGame   `json:"games"`
	Skaters []SkaterGame `json:"skaters"`
	Goalies []GoalieGame `json:"goalies"`
}

type hashGame struct {
	ID         int64     `json:"id"`
	Date       string    `json:"date"`
	State      GameState `json:"state"`
	HomeTeamID int64     `json:"home"`
	AwayTeamID int64     `json:"away"`
}

// inputHash hashes a normalized input under CalculationVersion.
func inputHash(in Input) (string, error) {
	games := make([]hashGame, len(in.Games))
	for i, g := range in.Games {
		games[i] = hashGame{
			ID: g.ID, Date: g.Date.Format(time.DateOnly), State: g.State,
			HomeTeamID: g.HomeTeamID, AwayTeamID: g.AwayTeamID,
		}
	}
	hash, err := canonhash.Versioned(CalculationVersion, hashInput{
		Season: in.Season, Cutoff: in.Cutoff.Format(time.DateOnly),
		Games: games, Skaters: in.Skaters, Goalies: in.Goalies,
	})
	if err != nil {
		return "", fmt.Errorf("hash player feature input: %w", err)
	}
	return hash, nil
}
