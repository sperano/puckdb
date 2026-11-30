package simulation

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
)

// A failed research query stores a bounded kind, never the database
// error's text: its cancellation, timeout or SQLSTATE, through wrapping.
func TestResearchFailureReason(t *testing.T) {
	pgErr := &pgconn.PgError{Code: "42P01", Message: `relation "games" does not exist`}
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"canceled", fmt.Errorf("simulation: research standings: %w", context.Canceled), "research query failed: canceled"},
		{"timeout", fmt.Errorf("simulation: research standings: %w", context.DeadlineExceeded), "research query failed: timeout"},
		{"postgres", fmt.Errorf("simulation: research standings: %w", pgErr), "research query failed: SQLSTATE 42P01"},
		{"other", errors.New("simulation: research standings: conn closed"), "research query failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, researchFailureReason(tc.err))
		})
	}
}
