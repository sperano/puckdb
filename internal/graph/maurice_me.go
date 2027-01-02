package graph

import (
	"context"
	"errors"

	"github.com/rs/zerolog/log"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/membertz"
)

// timezoneField is the extensions.field of an INVALID_ARGUMENT error about a
// time zone (mauriceSetTimezone, updateMauriceMember).
const timezoneField = "timezone"

// MauriceTimezones reads and sets the time zone of the caller's own member
// row (membertz.PGStore in production); every call is scoped by the user
// behind the request.
type MauriceTimezones interface {
	ForUser(ctx context.Context, userID string) (string, error)
	SetForUser(ctx context.Context, userID, name string) (string, error)
}

// errTimezonesNotConfigured is returned by mauriceSetTimezone when the
// resolver has no MauriceTimezones (no database).
var errTimezonesNotConfigured = errors.New("maurice time zones are not configured")

// mauriceMe returns the caller's greeting name and stored time zone,
// resolving their login identity (so it fails like every Maurice field
// without one). Without a MauriceTimezones the zone is null, and so it is
// when the lookup fails (logged), as Maurice's prompt then falls back to the
// default zone; only the request's own end fails the query.
func (r *Resolver) mauriceMe(ctx context.Context) (*model.MauriceMe, error) {
	user, err := appuser.Current(ctx)
	if err != nil {
		return nil, err
	}
	me := &model.MauriceMe{FirstName: user.FirstName}
	if r.MauriceTimezones == nil {
		return me, nil
	}
	zone, err := r.MauriceTimezones.ForUser(ctx, user.ID)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil, err
	}
	if err != nil {
		log.Error().Err(err).Str("user_id", user.ID).Msg("read maurice member time zone")
		return me, nil
	}
	me.Timezone = optionalString(zone)
	return me, nil
}

// mauriceSetTimezone sets the caller's own zone (nil or empty clears it) and
// returns their profile with it.
func (r *Resolver) mauriceSetTimezone(ctx context.Context, timezone *string) (*model.MauriceMe, error) {
	if r.MauriceTimezones == nil {
		return nil, errTimezonesNotConfigured
	}
	user, err := appuser.Current(ctx)
	if err != nil {
		return nil, err
	}
	zone, err := r.MauriceTimezones.SetForUser(ctx, user.ID, derefString(timezone))
	if err != nil {
		return nil, clientTimezoneError("mauriceSetTimezone", err)
	}
	log.Info().Str("user_id", user.ID).Str("timezone", zone).Msg("set maurice member time zone")
	return &model.MauriceMe{FirstName: user.FirstName, Timezone: optionalString(zone)}, nil
}

// clientTimezoneError gives an invalid zone INVALID_ARGUMENT with its field,
// a caller without a member row MEMBER_NOT_FOUND, returns the request's own
// end as it is, and otherwise logs err and returns errMauriceInternal.
func clientTimezoneError(op string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if gqlErr := invalidTimezoneError(err); gqlErr != nil {
		return gqlErr
	}
	if errors.Is(err, membertz.ErrNotAMember) {
		return &gqlerror.Error{Message: err.Error(), Extensions: map[string]any{"code": ErrorCodeMemberNotFound}}
	}
	log.Error().Err(err).Str("operation", op).Msg("maurice time zone request failed")
	return errMauriceInternal
}

// invalidTimezoneError is the INVALID_ARGUMENT error, with field timezone, of
// a membertz.ErrInvalidTimezone; nil for any other error.
func invalidTimezoneError(err error) *gqlerror.Error {
	if !errors.Is(err, membertz.ErrInvalidTimezone) {
		return nil
	}
	return &gqlerror.Error{Message: err.Error(), Extensions: map[string]any{
		"code": ErrorCodeInvalidArgument, "field": timezoneField,
	}}
}
