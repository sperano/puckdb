package planner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/sperano/nhl-api-go/nhl"

	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/resource"
	"github.com/sperano/puckdb/internal/store"
)

// ErrNoSchedule means a club's season schedule is not cached.
var ErrNoSchedule = errors.New("no cached club schedule")

// ScheduleSource reads a club's season schedule; LoadTeamWeek takes the
// window's games from it, since the games table only holds imported days.
type ScheduleSource interface {
	// ClubSchedule returns the club's regular-season games of the season
	// (start year), or ErrNoSchedule when the source has none.
	ClubSchedule(ctx context.Context, season int, teamAbbrev string) (ClubSchedule, error)
}

// ClubSchedule is one club's regular-season schedule as of FetchedAt.
type ClubSchedule struct {
	Games     []ScheduledGame
	FetchedAt time.Time
}

// ScheduledGame is one game of a club schedule.
type ScheduledGame struct {
	ID                     int64
	HomeTeamID, AwayTeamID int64
	// Date is the NHL game date, at midnight UTC.
	Date time.Time
	// Start is the scheduled start; zero when unknown.
	Start    time.Time
	Playable bool
	// Cancelled is a game the NHL cancelled: it will never be played.
	Cancelled bool
}

// notPlayableScheduleStates are the NHL schedule states of a game that will
// not be played on its listed date.
var notPlayableScheduleStates = []string{
	string(nhl.GameScheduleStatePostponed), string(nhl.GameScheduleStateSuspended),
	string(nhl.GameScheduleStateCancelled), string(nhl.GameScheduleStateDontPlay),
}

// CachedSchedules reads the club schedules the season fetch caches
// (resource.ClubScheduleSeason), refetched on every fetch while the season
// has a game left to finish.
type CachedSchedules struct {
	Storage store.Storage
}

// cachedScheduleGame is the part of a cached club schedule game the planner
// reads. GameScheduleState is empty in a file cached before nhl-api-go's
// ScheduleGame kept the field, until the season fetch refetches it.
type cachedScheduleGame struct {
	ID                int64   `json:"id"`
	GameType          int     `json:"gameType"`
	GameDate          *string `json:"gameDate"`
	StartTimeUTC      string  `json:"startTimeUTC"`
	GameState         string  `json:"gameState"`
	GameScheduleState string  `json:"gameScheduleState"`
	HomeTeam          struct {
		ID int64 `json:"id"`
	} `json:"homeTeam"`
	AwayTeam struct {
		ID int64 `json:"id"`
	} `json:"awayTeam"`
}

// ClubSchedule implements ScheduleSource; FetchedAt is the file's
// modification time.
func (s CachedSchedules) ClubSchedule(ctx context.Context, season int, teamAbbrev string) (ClubSchedule, error) {
	res := resource.ClubScheduleSeason{Season: nhl.NewSeason(season), TeamAbbrev: teamAbbrev}
	info, err := resource.Stat(ctx, s.Storage, res)
	if errors.Is(err, os.ErrNotExist) {
		return ClubSchedule{}, fmt.Errorf("%s %d: %w", teamAbbrev, season, ErrNoSchedule)
	}
	if err != nil {
		return ClubSchedule{}, fmt.Errorf("stat club schedule %s %d: %w", teamAbbrev, season, err)
	}
	data, err := resource.Read(ctx, s.Storage, res)
	if err != nil {
		return ClubSchedule{}, fmt.Errorf("read club schedule %s %d: %w", teamAbbrev, season, err)
	}
	var file struct {
		Games []cachedScheduleGame `json:"games"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return ClubSchedule{}, fmt.Errorf("parse club schedule %s %d: %w", teamAbbrev, season, err)
	}
	schedule := ClubSchedule{FetchedAt: info.ModTime()}
	for _, game := range file.Games {
		if game.GameType != int(nhl.GameTypeRegularSeason) {
			continue
		}
		scheduled, err := game.scheduled()
		if err != nil {
			return ClubSchedule{}, fmt.Errorf("club schedule %s %d game %d: %w", teamAbbrev, season, game.ID, err)
		}
		schedule.Games = append(schedule.Games, scheduled)
	}
	return schedule, nil
}

// ScheduledGames implements projection.ScheduleSource: the club's
// regular-season games in its cached schedule of the season (start year),
// cancelled games left out, postponed ones kept; false when none is cached.
func (s CachedSchedules) ScheduledGames(ctx context.Context, season int, teamAbbrev string) (int, bool, error) {
	schedule, err := s.ClubSchedule(ctx, season, teamAbbrev)
	if errors.Is(err, ErrNoSchedule) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	games := 0
	for _, game := range schedule.Games {
		if !game.Cancelled {
			games++
		}
	}
	return games, true, nil
}

func (g cachedScheduleGame) scheduled() (ScheduledGame, error) {
	if g.GameDate == nil {
		return ScheduledGame{}, errors.New("no game date")
	}
	date, err := time.Parse(time.DateOnly, *g.GameDate)
	if err != nil {
		return ScheduledGame{}, fmt.Errorf("game date: %w", err)
	}
	game := ScheduledGame{
		ID: g.ID, HomeTeamID: g.HomeTeam.ID, AwayTeamID: g.AwayTeam.ID, Date: date,
		Playable: g.GameState != string(nhl.GameStatePostponed) && g.GameState != string(nhl.GameStateSuspended) &&
			!slices.Contains(notPlayableScheduleStates, g.GameScheduleState),
		Cancelled: g.GameScheduleState == string(nhl.GameScheduleStateCancelled),
	}
	if g.StartTimeUTC != "" {
		if game.Start, err = time.Parse(time.RFC3339, g.StartTimeUTC); err != nil {
			return ScheduledGame{}, fmt.Errorf("start time: %w", err)
		}
	}
	return game, nil
}

// CachedSchedules gives the projection the target season's length.
var _ projection.ScheduleSource = CachedSchedules{}
