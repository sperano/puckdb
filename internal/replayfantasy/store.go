package replayfantasy

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// readSnapshot reads a night in one snapshot, so a concurrent roster or box
// score import cannot mix two versions.
var readSnapshot = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}

// PGStore reads the night view from PostgreSQL.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewPGStore returns a store over pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

// Game reads the game's season and date, ErrGameNotFound for an unknown ID.
func (s *PGStore) Game(ctx context.Context, gameID int64) (Game, error) {
	return readGame(ctx, sqlcdb.New(s.pool), gameID)
}

func readGame(ctx context.Context, q *sqlcdb.Queries, gameID int64) (Game, error) {
	row, err := q.GetReplayGame(ctx, gameID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Game{}, ErrGameNotFound
	}
	if err != nil {
		return Game{}, fmt.Errorf("get game %d: %w", gameID, err)
	}
	return Game{ID: row.ID, Season: row.Season, Date: pgconv.FormatDate(row.GameDate)}, nil
}

// Night reads team's roster of the game's date and places each player
// against the game. It does not check who may see the team (Service does).
func (s *PGStore) Night(ctx context.Context, gameID int64, team Team) (Night, error) {
	var night Night
	err := pgx.BeginTxFunc(ctx, s.pool, readSnapshot, func(tx pgx.Tx) error {
		q := sqlcdb.New(tx)
		game, err := readGame(ctx, q, gameID)
		if err != nil {
			return err
		}
		night, err = loadNight(ctx, q, game, team)
		return err
	})
	if err != nil {
		return Night{}, fmt.Errorf("load fantasy night of game %d, team %d.%d: %w", gameID, team.LeagueID, team.TeamID, err)
	}
	return night, nil
}

func loadNight(ctx context.Context, q *sqlcdb.Queries, game Game, team Team) (Night, error) {
	date, err := pgconv.ParseDate(game.Date)
	if err != nil {
		return Night{}, fmt.Errorf("game date: %w", err)
	}
	roster, err := loadRoster(ctx, q, team, date)
	if err != nil {
		return Night{}, err
	}
	ids := nhlPlayerIDs(roster)
	if len(ids) == 0 {
		return Classify(game, team, roster, nil, nil), nil
	}
	appearances, err := loadAppearances(ctx, q, date, ids)
	if err != nil {
		return Night{}, err
	}
	scratches, err := loadScratches(ctx, q, game.ID, ids)
	if err != nil {
		return Night{}, err
	}
	return Classify(game, team, roster, appearances, scratches), nil
}

func loadRoster(ctx context.Context, q *sqlcdb.Queries, team Team, date pgtype.Date) ([]RosterEntry, error) {
	rows, err := q.ListReplayFantasyRoster(ctx, sqlcdb.ListReplayFantasyRosterParams{
		LeagueID: team.LeagueID, TeamID: team.TeamID, Date: date,
	})
	if err != nil {
		return nil, fmt.Errorf("list roster: %w", err)
	}
	roster := make([]RosterEntry, len(rows))
	for i, r := range rows {
		roster[i] = RosterEntry{YahooPlayerID: r.YahooPlayerID, Name: r.Name, SelectedPosition: r.SelectedPosition}
		if r.NhlPlayerID.Valid {
			id := r.NhlPlayerID.Int64
			roster[i].NHLPlayerID = &id
		}
	}
	return roster, nil
}

func loadAppearances(ctx context.Context, q *sqlcdb.Queries, date pgtype.Date, ids []int64) ([]Appearance, error) {
	rows, err := q.ListReplayFantasyAppearances(ctx, sqlcdb.ListReplayFantasyAppearancesParams{Date: date, PlayerIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list box-score appearances: %w", err)
	}
	out := make([]Appearance, len(rows))
	for i, r := range rows {
		out[i] = Appearance{GameID: r.GameID, PlayerID: r.PlayerID, TeamID: r.TeamID}
	}
	return out, nil
}

func loadScratches(ctx context.Context, q *sqlcdb.Queries, gameID int64, ids []int64) ([]Scratch, error) {
	rows, err := q.ListReplayFantasyScratches(ctx, sqlcdb.ListReplayFantasyScratchesParams{GameID: gameID, PlayerIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list scratches: %w", err)
	}
	out := make([]Scratch, len(rows))
	for i, r := range rows {
		out[i] = Scratch{PlayerID: r.PlayerID, TeamID: r.TeamID}
	}
	return out, nil
}
