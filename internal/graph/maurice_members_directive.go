package graph

import (
	"context"
	"errors"

	"github.com/99designs/gqlgen/graphql"
)

var (
	// errMembersAdminDenied is returned by @mauriceMembersAdmin to a request
	// without an Authentik identity in the admin group, or on an instance
	// whose login provider is not Authentik.
	errMembersAdminDenied = errors.New("access denied: maurice members admin requires the Authentik admin group")
	// errMembersAdminDisabled is returned by @mauriceMembersAdmin to an
	// admin while --maurice-members-admin-enabled is off.
	errMembersAdminDisabled = errors.New("maurice members admin is disabled")
)

// MembersAdminAuth configures the @mauriceMembersAdmin directive, which
// gates the Maurice members admin fields. The command layer reads it from
// --maurice-members-admin-enabled, --auth-provider and --admin-group.
type MembersAdminAuth struct {
	// Enabled turns the members admin fields on; off (the default) refuses
	// them.
	Enabled bool
	// Provider is the instance's login provider; only
	// appuser.ProviderAuthentik can authorize them.
	Provider string
	// Group is the Authentik admin group a requester must be in.
	Group string
}

// Validate refuses the members admin enabled where nothing could authorize
// it: on an instance whose login provider is not Authentik, or without an
// admin group. Disabled is always valid.
func (auth MembersAdminAuth) Validate() error {
	return validateAuthentikFeature("maurice members admin", auth.Enabled, auth.Provider, auth.Group)
}

// NewMauriceMembersAdminDirective returns the @mauriceMembersAdmin
// directive, which authorizes a request under the same conditions as
// @mauriceReporting (NewMauriceReportingDirective), with its own switch.
func NewMauriceMembersAdminDirective(auth MembersAdminAuth) func(ctx context.Context, obj any, next graphql.Resolver) (any, error) {
	return authentikAdminGate{
		name: "maurice members admin", enabled: auth.Enabled, provider: auth.Provider, group: auth.Group,
		denied: errMembersAdminDenied, disabled: errMembersAdminDisabled,
	}.directive
}
