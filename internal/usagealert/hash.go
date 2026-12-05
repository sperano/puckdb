package usagealert

import (
	"fmt"

	"github.com/sperano/puckdb/internal/canonhash"
)

// hashContent is the canonical shape of a Set's content identity
// (usage_alert_snapshots.content_hash): what a reader is served, not the
// rows it came from, so an import that changes no detection reuses the
// snapshot and a correction that changes one stores a new snapshot.
// Changing it changes every stored hash: bump CalculationVersion.
type hashContent struct {
	Season           int            `json:"season"`
	Cutoff           string         `json:"cutoff"`
	FeatureVersion   string         `json:"feature_version"`
	DetectionVersion string         `json:"detection_version"`
	LatestGameDate   string         `json:"latest_game_date"`
	Coverage         Coverage       `json:"coverage"`
	Players          []PlayerStatus `json:"players"`
	Alerts           []alertJSON    `json:"alerts"`
}

// contentHash hashes s's content under CalculationVersion.
func contentHash(s Set) (string, error) {
	alerts := make([]alertJSON, len(s.Alerts))
	for i, a := range s.Alerts {
		alerts[i] = toAlertJSON(a)
	}
	hash, err := canonhash.Versioned(CalculationVersion, hashContent{
		Season: s.Season, Cutoff: dateText(s.Cutoff),
		FeatureVersion: s.FeatureVersion, DetectionVersion: s.DetectionVersion,
		LatestGameDate: dateText(s.Coverage.LatestGameDate), Coverage: s.Coverage,
		Players: s.Players, Alerts: alerts,
	})
	if err != nil {
		return "", fmt.Errorf("hash usage alerts: %w", err)
	}
	return hash, nil
}
