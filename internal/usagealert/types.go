// Package usagealert precomputes and serves the player change radar's
// alerts: the sustained usage changes internal/usagechange detects over one
// season's games up to a cutoff (internal/usagefeature's per-game inputs),
// stored as immutable snapshots after each import with their cutoff,
// coverage, calculation versions and every compared player's metric
// statuses, so a reader can tell "no alert: stable" from "no alert: input
// missing".
//
// Refresh reuses the player feature refresh rules (playerfeature's season
// selection, cutoff and input revision): a snapshot is fresh until an
// import bumps the season's input revision, and an alert expires
// AlertLifetimeDays after the last game of its recent window, so a player
// out of the lineup, or a season no longer refreshed, stops reading as a
// current change.
//
// League-independent, like the features it reads (TestPackageImportsNoLeagueCode).
// Rules, examples and limits on wiki puckdb/usage-alerts.md.
package usagealert

import (
	"time"

	"github.com/sperano/puckdb/internal/usagechange"
)

// CalculationVersion identifies how alerts are selected, ranked, expired
// and hashed from a detection report. Bump it whenever the same report
// would give other alerts, ranks, expiry dates or another content hash.
// Feature and detection versions are stored apart (Set.FeatureVersion,
// Set.DetectionVersion) and enter the content hash.
const CalculationVersion = "usage-alerts-v1"

const (
	// AlertLifetimeDays is how long after the last game of its recent
	// window an alert stays active: about seven games of a club's
	// schedule. Past it the recent usage no longer describes the player's
	// current role (an injury, a demotion, a season over or no longer
	// refreshed), so reads leave the alert out unless asked for expired
	// ones.
	AlertLifetimeDays = 14
	// RetainedSnapshotsPerSeason is how many snapshots of a season a store
	// keeps, besides the one it stored or reused (playerfeature's rule).
	RetainedSnapshotsPerSeason = 5
)

// Coverage describes the final regular-season games up to the cutoff by
// input, and the players compared. A metric whose input a window lacks is
// usagechange.StatusMissing, never a stable comparison, so readers state
// these counts with the alerts.
type Coverage struct {
	FinalGames            int       `json:"final_games"`
	ShiftChartGames       int       `json:"shift_chart_games"`
	PlayByPlayGames       int       `json:"play_by_play_games"`
	LogsImportedGames     int       `json:"logs_imported_games"`
	LogsMissingGames      int       `json:"logs_missing_games"`
	LogsUnverifiableGames int       `json:"logs_unverifiable_games"`
	LatestGameDate        time.Time `json:"-"`
	Skaters               int       `json:"skaters"`
	Goalies               int       `json:"goalies"`
	// Statuses counts the comparisons per metric and status, by metric
	// then status.
	Statuses []StatusCount `json:"statuses"`
}

// StatusCount is how many players' comparisons of Metric ended in Status.
type StatusCount struct {
	Metric usagechange.MetricName `json:"metric"`
	Status usagechange.Status     `json:"status"`
	Count  int                    `json:"count"`
}

// PlayerStatus is one compared player and each metric's status.
type PlayerStatus struct {
	PlayerID int64                                         `json:"player_id"`
	Role     usagechange.Role                              `json:"role"`
	TeamID   int64                                         `json:"team_id"`
	Metrics  map[usagechange.MetricName]usagechange.Status `json:"metrics"`
}

// Alert is one detected change (a usagechange.StatusChange comparison),
// ranked within its snapshot, with its expiry date.
type Alert struct {
	usagechange.Comparison
	// Rank orders the snapshot's alerts: usage before production, then by
	// |Z|, then player, role and metric; 1 is first.
	Rank int
	// ExpiresOn is the recent window's last game date plus
	// AlertLifetimeDays; the alert is active through that day.
	ExpiresOn time.Time
}

// Expired reports whether the alert is no longer active on today's date.
func (a Alert) Expired(today time.Time) bool {
	return dateOnly(today).After(a.ExpiresOn)
}

// Set is one season's alerts up to a cutoff, as stored in a snapshot.
type Set struct {
	Season             int
	Cutoff             time.Time
	CalculationVersion string
	FeatureVersion     string // usagefeature.CalculationVersion
	DetectionVersion   string // usagechange.DetectionVersion
	// ContentHash identifies the content: versions, cutoff, coverage,
	// players and alerts (hash.go). Unchanged detections give the same
	// hash whatever import ran in between.
	ContentHash string
	// InputRevision is the season's input revision the build read with
	// its rows (usagefeature.Input.InputRevision); not part of the hash.
	InputRevision int64
	Coverage      Coverage
	Players       []PlayerStatus // by player, then role
	Alerts        []Alert        // by rank
}

// Snapshot is a stored Set.
type Snapshot struct {
	ID         string
	CreatedAt  time.Time
	LastSeenAt time.Time
	Set
}

func dateOnly(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
