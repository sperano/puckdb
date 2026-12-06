package weekplan

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/draftrank"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// Queries is the database access Service needs; *sqlcdb.Queries satisfies
// it.
type Queries interface {
	planner.Queries
	GetLatestYahooLeagueRosterDateOnOrBefore(ctx context.Context, arg sqlcdb.GetLatestYahooLeagueRosterDateOnOrBeforeParams) (pgtype.Date, error)
	ListTradeReplacementPlayers(ctx context.Context, arg sqlcdb.ListTradeReplacementPlayersParams) ([]sqlcdb.ListTradeReplacementPlayersRow, error)
	GetLatestRegularSeasonGameDate(ctx context.Context, season int32) (pgtype.Date, error)
}

// RankingReader is the draft ranking read path the projection comes from;
// *draftrank.Service satisfies it.
type RankingReader interface {
	Read(ctx context.Context, ref draftrank.LeagueRef, snapshotID uuid.UUID) (draftrank.Read, error)
}

// ProjectionLoader reads a stored projection snapshot; *projection.PGStore
// satisfies it.
type ProjectionLoader interface {
	LoadSnapshot(ctx context.Context, id uuid.UUID) (projection.Snapshot, error)
}

// Service plans a team's week from the database, the served draft ranking's
// projection and the cached club schedules.
type Service struct {
	Queries     Queries
	Rankings    RankingReader
	Projections ProjectionLoader
	// Schedules gives the clubs' future games; nil, or a source that has
	// none, leaves the games of imported days only (Report.Schedule says
	// so).
	Schedules planner.ScheduleSource
}

// noSchedules is the schedule source of a Service without one.
type noSchedules struct{}

func (noSchedules) ClubSchedule(context.Context, int, string) (planner.ClubSchedule, error) {
	return planner.ClubSchedule{}, planner.ErrNoSchedule
}

func (s Service) schedules() planner.ScheduleSource {
	if s.Schedules == nil {
		return noSchedules{}
	}
	return s.Schedules
}

// waiverAssumption is stated because the imported pool does not tell free
// agents from players on waivers.
const waiverAssumption = "every unrostered player of the league's pool is taken to be on waivers: " +
	"he can start from the claim's processing day (the pool does not tell free agents from waiver players)"

// Plan ranks the team's plans for the requested window. A league whose
// rules block planning returns a report with Blocking and no plan; a league
// without a served draft ranking projection fails with ErrNoProjection.
func (s Service) Plan(ctx context.Context, req Request) (Report, error) {
	if err := validate(req); err != nil {
		return Report{}, err
	}
	rules, err := draft.LoadRulesSnapshot(ctx, s.Queries, req.Season, req.LeagueID)
	if err != nil {
		return Report{}, err
	}
	c := planner.ConstraintsFor(rules)
	report := Report{Season: req.Season, LeagueID: req.LeagueID, TeamID: req.TeamID, LeagueKey: c.LeagueKey, Now: req.Now}
	report.From, report.To = window(c, req)
	report.Issues, report.Blocking = splitIssues(c.Issues)
	if len(report.Blocking) > 0 {
		return report, nil
	}
	inputs, err := s.loadInputs(ctx, c, req, &report)
	if err != nil {
		return Report{}, err
	}
	if err := report.plan(inputs, req); err != nil {
		return Report{}, err
	}
	report.Warnings = inputs.warnings(&report)
	return report, nil
}

func validate(req Request) error {
	switch {
	case req.MaxAdds < 0 || req.MaxAdds > planner.MaxSearchAdds:
		return fmt.Errorf("%w: max adds %d is outside 0..%d", ErrInvalidRequest, req.MaxAdds, planner.MaxSearchAdds)
	case math.IsNaN(req.CarryGames) || req.CarryGames < 0 || req.CarryGames > MaxCarryGames:
		return fmt.Errorf("%w: carry games %v is outside 0..%d", ErrInvalidRequest, req.CarryGames, MaxCarryGames)
	}
	return nil
}

func splitIssues(issues []planner.RuleIssue) (other, blocking []planner.RuleIssue) {
	for _, issue := range issues {
		if issue.Blocking {
			blocking = append(blocking, issue)
		} else {
			other = append(other, issue)
		}
	}
	return other, blocking
}

// inputs is everything loaded for one plan.
type inputs struct {
	week        planner.TeamWeek
	read        draftrank.Read
	projections map[int]projection.PlayerProjection
	// seasonGames is the club games the projections' season totals spread
	// over (projection.Config.SeasonGames of their snapshot).
	seasonGames   float64
	pool          map[int]sqlcdb.ListYahooLeaguePlayersWithNHLRow
	poolFetchedAt time.Time
	candidates    []planner.Candidate
	clubAbbrevs   map[int64]string
}

func (s Service) loadInputs(ctx context.Context, c planner.Constraints, req Request, report *Report) (inputs, error) {
	var in inputs
	projected, err := in.loadRanking(ctx, s, req)
	if err != nil {
		return inputs{}, err
	}
	nhlToYahoo, err := in.loadPool(ctx, s.Queries, c)
	if err != nil {
		return inputs{}, err
	}
	in.projections = projectionsByYahooID(projected, nhlToYahoo)
	rows, err := s.unrostered(ctx, c, req)
	if err != nil {
		return inputs{}, err
	}
	offered, clubs := in.offer(rows)
	report.Candidates, report.NotOffered = len(offered), len(rows)-len(offered)
	in.week, err = planner.LoadTeamWeek(ctx, s.Queries, s.schedules(), planner.TeamWeekRequest{
		Season: req.Season, LeagueID: req.LeagueID, TeamID: req.TeamID,
		From: report.From, To: report.To, Now: req.Now, ExtraClubs: clubs,
	})
	if err != nil {
		return inputs{}, err
	}
	if in.candidates, err = availableCandidates(in.week.Constraints, offered, req.Now); err != nil {
		return inputs{}, err
	}
	through, err := s.Queries.GetLatestRegularSeasonGameDate(ctx, int32(draft.NHLSeasonID(req.Season)))
	if err != nil {
		return inputs{}, fmt.Errorf("find the end of season %d's imported games: %w", req.Season, err)
	}
	report.ScheduledThrough = through.Time
	if in.clubAbbrevs, err = clubAbbrevs(ctx, s.Queries, req.Season); err != nil {
		return inputs{}, err
	}
	return in, nil
}

// loadRanking reads the league's served draft ranking and the players of
// the projection snapshot behind it.
func (in *inputs) loadRanking(ctx context.Context, s Service, req Request) ([]projection.PlayerProjection, error) {
	read, err := s.Rankings.Read(ctx, draftrank.LeagueRef{Season: req.Season, LeagueID: req.LeagueID}, uuid.Nil)
	if errors.Is(err, draftrank.ErrUnknownLeague) {
		return nil, fmt.Errorf("league %d: %w: no draft ranking was ever computed (refreshDraftRankings)", req.LeagueID, ErrNoProjection)
	}
	if err != nil {
		return nil, fmt.Errorf("load draft ranking of league %d: %w", req.LeagueID, err)
	}
	if read.Snapshot == nil || read.Snapshot.Projection.SnapshotID == uuid.Nil {
		return nil, fmt.Errorf("league %d: %w: no draft ranking snapshot is served (refreshDraftRankings)", req.LeagueID, ErrNoProjection)
	}
	in.read = read
	snapshot, err := s.Projections.LoadSnapshot(ctx, read.Snapshot.Projection.SnapshotID)
	if err != nil {
		return nil, err
	}
	in.seasonGames = snapshot.Config.SeasonGames()
	return snapshot.Players, nil
}

// loadPool reads the league's player pool (names, eligibility, statuses and
// NHL matches) and returns each matched NHL player's Yahoo ID.
func (in *inputs) loadPool(ctx context.Context, q Queries, c planner.Constraints) (map[int64]int, error) {
	rows, err := q.ListYahooLeaguePlayersWithNHL(ctx, c.LeagueKey)
	if err != nil {
		return nil, fmt.Errorf("load the player pool of league %s: %w", c.LeagueKey, err)
	}
	in.pool = make(map[int]sqlcdb.ListYahooLeaguePlayersWithNHLRow, len(rows))
	nhlToYahoo := make(map[int64]int, len(rows))
	for _, row := range rows {
		in.pool[int(row.PlayerID)] = row
		if row.NhlPlayerID.Valid {
			nhlToYahoo[row.NhlPlayerID.Int64] = int(row.PlayerID)
		}
		if row.FetchedAt.Valid && row.FetchedAt.Time.After(in.poolFetchedAt) {
			in.poolFetchedAt = row.FetchedAt.Time
		}
	}
	return nhlToYahoo, nil
}

// unrostered reads the league's pool players on no team's roster on the
// league's latest roster day by the current fantasy day; none when no
// roster is imported.
func (s Service) unrostered(ctx context.Context, c planner.Constraints, req Request) ([]sqlcdb.ListTradeReplacementPlayersRow, error) {
	date, err := s.Queries.GetLatestYahooLeagueRosterDateOnOrBefore(ctx, sqlcdb.GetLatestYahooLeagueRosterDateOnOrBeforeParams{
		LeagueID: int32(req.LeagueID), OnOrBefore: pgtype.Date{Time: c.FantasyDay(req.Now), Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("find roster date of league %d: %w", req.LeagueID, err)
	}
	if !date.Valid {
		return nil, nil
	}
	rows, err := s.Queries.ListTradeReplacementPlayers(ctx, sqlcdb.ListTradeReplacementPlayersParams{
		LeagueKey: c.LeagueKey, LeagueID: int32(req.LeagueID), RosterDate: date,
	})
	if err != nil {
		return nil, fmt.Errorf("load unrostered players of league %s: %w", c.LeagueKey, err)
	}
	return rows, nil
}

// offer keeps the unrostered players the optimizer can use (projected, on
// an NHL club, able to play) and lists their clubs.
func (in *inputs) offer(rows []sqlcdb.ListTradeReplacementPlayersRow) ([]planner.RosterPlayer, []int64) {
	var players []planner.RosterPlayer
	var clubs []int64
	for _, row := range rows {
		availability := planner.AvailabilityFromYahoo(row.Status, true)
		if _, projected := in.projections[int(row.YahooPlayerID)]; !projected || row.NHLTeamID == 0 || !availability.CanPlay() {
			continue
		}
		players = append(players, planner.RosterPlayer{
			YahooPlayerID: int(row.YahooPlayerID), Name: row.FullName, EligiblePositions: row.EligiblePositions,
			Slot: draft.SlotBench, Availability: availability, NHLTeamID: row.NHLTeamID,
		})
		if !slices.Contains(clubs, row.NHLTeamID) {
			clubs = append(clubs, row.NHLTeamID)
		}
	}
	slices.Sort(clubs)
	return players, clubs
}

// availableCandidates makes the offered players candidates from the claim
// processing day of a claim made now (waiverAssumption).
func availableCandidates(c planner.Constraints, players []planner.RosterPlayer, now time.Time) ([]planner.Candidate, error) {
	if len(players) == 0 {
		return nil, nil
	}
	from, err := c.ClaimProcessDate(now)
	if err != nil {
		return nil, err
	}
	candidates := make([]planner.Candidate, 0, len(players))
	for _, player := range players {
		candidates = append(candidates, planner.Candidate{Player: player, AvailableFrom: from})
	}
	return candidates, nil
}

// clubAbbrevs names the season's NHL clubs.
func clubAbbrevs(ctx context.Context, q Queries, season int) (map[int64]string, error) {
	teams, err := q.GetSeasonTeams(ctx, int32(draft.NHLSeasonID(season)))
	if err != nil {
		return nil, fmt.Errorf("load season %d teams: %w", season, err)
	}
	out := make(map[int64]string, len(teams))
	for _, team := range teams {
		out[team.TeamID] = team.Abbrev
	}
	return out, nil
}
