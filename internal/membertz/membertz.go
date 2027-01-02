// Package membertz stores and reads a Maurice member's time zone
// (app_members.timezone): an IANA name validated with time.LoadLocation,
// set by the member themself (GraphQL mauriceSetTimezone) or by an admin
// (updateMauriceMember), and read by Maurice for the date and time a turn's
// prompt gives as "today". Stored timestamps stay UTC; only what Maurice
// writes to the model follows the zone.
package membertz

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	// The image is built FROM scratch, with no system zone database.
	_ "time/tzdata"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sperano/puckdb/internal/sqlcdb"
)

// MaxNameLength bounds a stored zone name, as the column's CHECK does
// (migration 000060); the longest IANA name is 32 bytes.
const MaxNameLength = 64

// localName is the name time.LoadLocation maps to the process's own zone,
// which is no IANA zone and differs from pod to pod.
const localName = "Local"

var (
	// ErrInvalidTimezone: a name time.LoadLocation does not load as an IANA
	// zone (empty, "Local", unknown, or longer than MaxNameLength).
	ErrInvalidTimezone = errors.New("invalid time zone")
	// ErrNotAMember: the user's login email has no member row on their
	// instance, so there is no member to store a zone for.
	ErrNotAMember = errors.New("the user is not a member of the instance")
)

// Load validates name (surrounding spaces ignored) as an IANA zone and
// returns it with its name trimmed; ErrInvalidTimezone otherwise. The lookup
// is exact-case in the pod (embedded tzdata, no system zone database); on a
// case-insensitive host file system (macOS) a wrong-case name may load from
// the system's zoneinfo.
func Load(name string) (*time.Location, string, error) {
	name = strings.TrimSpace(name)
	if len(name) > MaxNameLength {
		// Never echo an unbounded input back to the client.
		return nil, "", fmt.Errorf("%w: a time zone name is at most %d bytes", ErrInvalidTimezone, MaxNameLength)
	}
	if name == "" || name == localName {
		return nil, "", fmt.Errorf("%w: %q is not an IANA time zone name", ErrInvalidTimezone, name)
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %q is not an IANA time zone name", ErrInvalidTimezone, name)
	}
	return loc, name, nil
}

// Normalize validates name as Load does and returns it trimmed, or "" for
// an empty (or blank) name, which clears a stored zone.
func Normalize(name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", nil
	}
	_, name, err := Load(name)
	return name, err
}

// PGStore reads and sets the zones of users' member rows.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewPGStore returns a store over pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

// ForUser returns the zone stored on the member row of userID's login email
// on userID's instance; "" when the user has no member row or the member no
// zone.
func (s *PGStore) ForUser(ctx context.Context, userID string) (string, error) {
	id, err := parseUserID(userID)
	if err != nil {
		return "", err
	}
	zone, err := sqlcdb.New(s.pool).GetUserMemberTimezone(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read member time zone: %w", err)
	}
	return zone.String, nil
}

// SetForUser stores name (Normalize; "" clears it) on the member row of
// userID's login email on userID's instance, and on no other row, and
// returns the stored name. ErrInvalidTimezone for a name Normalize refuses,
// ErrNotAMember when the user has no member row.
func (s *PGStore) SetForUser(ctx context.Context, userID, name string) (string, error) {
	name, err := Normalize(name)
	if err != nil {
		return "", err
	}
	id, err := parseUserID(userID)
	if err != nil {
		return "", err
	}
	_, err = sqlcdb.New(s.pool).SetUserMemberTimezone(ctx, sqlcdb.SetUserMemberTimezoneParams{
		Timezone: pgtype.Text{String: name, Valid: name != ""},
		UserID:   id,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotAMember
	}
	if err != nil {
		return "", fmt.Errorf("set member time zone: %w", err)
	}
	return name, nil
}

func parseUserID(userID string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return pgtype.UUID{}, fmt.Errorf("invalid user id %q: %w", userID, err)
	}
	return id, nil
}
