package graph

import (
	"context"
	"fmt"
	"slices"

	"github.com/99designs/gqlgen/graphql"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

// ErrorCodeFieldNotServed is the extensions.code of an operation naming a
// root field the instance does not serve (RootFieldAllowlist).
const ErrorCodeFieldNotServed = "FIELD_NOT_SERVED"

// typenameField is the meta field every operation may select.
const typenameField = "__typename"

// MemberRootFields are the only root fields a member instance (one serving
// people other than the owner, through the cloudflare login provider)
// serves: the caller's own Maurice conversations and turns, the configured
// model, their greeting name and time zone, their team picker and their
// answers to Maurice's surveys, each scoped to the
// caller's user and so to the instance. Workflows, data, draft, simulation,
// replay, admin and reporting fields stay with the owner's instance: they
// are not scoped to an instance, and some write shared data or use the
// owner's Yahoo grant.
var MemberRootFields = map[ast.Operation][]string{
	ast.Query: {
		"mauriceConversations", "mauriceConversation", "mauriceTurn",
		"mauriceModel", "mauriceMe", "mauriceTeamChoices",
	},
	ast.Mutation: {
		"mauriceChat", "mauriceChatStart", "mauriceDeleteConversation",
		"mauriceSetTeams", "mauriceDismissTeamOffer", "mauriceSetTimezone",
		"mauriceSubmitSurvey",
	},
}

// RootFieldAllowlist is a gqlgen extension refusing, before anything
// executes, an operation that selects a root field it does not list
// (fragments, aliases and introspection included; __typename is always
// served). An operation mixing listed and unlisted fields runs none of them.
type RootFieldAllowlist struct {
	fields map[ast.Operation][]string
	// roots names the schema's root type of each operation type (Validate),
	// for the type conditions of fragments on it.
	roots map[ast.Operation]string
}

var (
	_ graphql.HandlerExtension     = (*RootFieldAllowlist)(nil)
	_ graphql.OperationInterceptor = (*RootFieldAllowlist)(nil)
)

// NewRootFieldAllowlist serves only fields' root fields, by operation type.
func NewRootFieldAllowlist(fields map[ast.Operation][]string) *RootFieldAllowlist {
	return &RootFieldAllowlist{fields: fields}
}

// ExtensionName implements graphql.HandlerExtension.
func (*RootFieldAllowlist) ExtensionName() string { return "RootFieldAllowlist" }

// Validate implements graphql.HandlerExtension: every listed field must exist
// in the schema, so a renamed field fails startup instead of going unserved.
func (a *RootFieldAllowlist) Validate(schema graphql.ExecutableSchema) error {
	a.roots = map[ast.Operation]string{}
	for _, op := range []ast.Operation{ast.Query, ast.Mutation, ast.Subscription} {
		if root := rootType(schema.Schema(), op); root != nil {
			a.roots[op] = root.Name
		}
	}
	for op, names := range a.fields {
		root := rootType(schema.Schema(), op)
		if root == nil {
			return fmt.Errorf("root field allowlist: the schema has no %s type", op)
		}
		for _, name := range names {
			if root.Fields.ForName(name) == nil {
				return fmt.Errorf("root field allowlist: %s has no field %q", root.Name, name)
			}
		}
	}
	return nil
}

// InterceptOperation implements graphql.OperationInterceptor.
// Before Validate, fragments are collected whatever their type condition:
// more fields, never fewer.
func (a *RootFieldAllowlist) InterceptOperation(ctx context.Context, next graphql.OperationHandler) graphql.ResponseHandler {
	opCtx := graphql.GetOperationContext(ctx)
	if opCtx.Operation == nil {
		return next(ctx)
	}
	op := opCtx.Operation.Operation
	var satisfies []string
	if root, ok := a.roots[op]; ok {
		satisfies = []string{root}
	}
	for _, field := range graphql.CollectFields(opCtx, opCtx.Operation.SelectionSet, satisfies) {
		if field.Name == typenameField || slices.Contains(a.fields[op], field.Name) {
			continue
		}
		return graphql.OneShot(&graphql.Response{Errors: gqlerror.List{{
			Message:    fmt.Sprintf("%s %s is not served on this instance", op, field.Name),
			Extensions: map[string]any{"code": ErrorCodeFieldNotServed},
		}}})
	}
	return next(ctx)
}

// rootType is schema's root type of op, nil when it has none.
func rootType(schema *ast.Schema, op ast.Operation) *ast.Definition {
	if schema == nil {
		return nil
	}
	switch op {
	case ast.Query:
		return schema.Query
	case ast.Mutation:
		return schema.Mutation
	case ast.Subscription:
		return schema.Subscription
	}
	return nil
}
