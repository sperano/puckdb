package graph

import (
	"context"
	"errors"
	"time"

	"github.com/99designs/gqlgen/graphql"
	"github.com/rs/zerolog/log"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/memberadmin"
	"github.com/sperano/puckdb/internal/memberinvite"
)

// Error codes (extensions.code) of the @mauriceMembersAdmin fields.
const (
	ErrorCodeInvalidArgument        = "INVALID_ARGUMENT"
	ErrorCodeInvalidEmail           = "INVALID_EMAIL"
	ErrorCodeMemberExists           = "MEMBER_EXISTS"
	ErrorCodeMemberNotFound         = "MEMBER_NOT_FOUND"
	ErrorCodeSMTPNotConfigured      = "SMTP_NOT_CONFIGURED"
	ErrorCodeInviteURLNotConfigured = "INVITE_URL_NOT_CONFIGURED"
)

// memberErrorCodes maps each members admin error a client can act on to its
// code.
var memberErrorCodes = []struct {
	err  error
	code string
}{
	{memberadmin.ErrInvalidArgument, ErrorCodeInvalidArgument},
	{memberadmin.ErrInvalidEmail, ErrorCodeInvalidEmail},
	{memberadmin.ErrMemberExists, ErrorCodeMemberExists},
	{memberadmin.ErrMemberNotFound, ErrorCodeMemberNotFound},
	{memberadmin.ErrSMTPNotConfigured, ErrorCodeSMTPNotConfigured},
	{memberadmin.ErrInviteURLNotConfigured, ErrorCodeInviteURLNotConfigured},
	{memberinvite.ErrInvalidTemplate, ErrorCodeInvalidTemplate},
	{memberinvite.ErrUnknownLanguage, ErrorCodeInvalidArgument},
}

// MauriceMembersAdmin serves the @mauriceMembersAdmin fields
// (memberadmin.Service in production).
type MauriceMembersAdmin interface {
	Roster(ctx context.Context, instance string) (memberadmin.Roster, error)
	Create(ctx context.Context, instance string, entry appuser.MemberEntry) (memberadmin.Member, error)
	Update(ctx context.Context, instance, email string, patch memberadmin.Patch) (memberadmin.Member, error)
	Delete(ctx context.Context, instance, email string) error
	SendInvites(ctx context.Context, instance string, emails []string, resend bool, language memberinvite.Choice) ([]memberadmin.SendResult, error)
	AccessList(ctx context.Context, instance string) ([]string, error)
	RecordAccess(ctx context.Context, instance string, emails []string, at time.Time) (time.Time, error)
	SetActive(ctx context.Context, instance, email string, active bool) (bool, error)
	InviteTemplate(ctx context.Context, instance string, language memberinvite.Language) (memberinvite.StoredTemplate, error)
	SetInviteTemplate(ctx context.Context, instance string, language memberinvite.Language, template memberinvite.Template, at time.Time) (memberinvite.StoredTemplate, error)
	ResetInviteTemplate(ctx context.Context, instance string, language memberinvite.Language) (memberinvite.StoredTemplate, error)
	PreviewInvite(ctx context.Context, instance string, req memberadmin.PreviewRequest) (memberadmin.Preview, error)
}

// errMembersAdminNotConfigured is returned when the resolver has no members
// admin (no database).
var errMembersAdminNotConfigured = errors.New("maurice members admin is not configured")

// clientMemberError gives a members admin error the client can act on its
// code, returns the request's own end as it is, and otherwise logs err and
// returns errMauriceInternal, so no SQL or driver text reaches the client.
func clientMemberError(op string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if gqlErr := invalidTimezoneError(err); gqlErr != nil {
		return gqlErr
	}
	for _, known := range memberErrorCodes {
		if errors.Is(err, known.err) {
			return &gqlerror.Error{Message: err.Error(), Extensions: map[string]any{"code": known.code}}
		}
	}
	log.Error().Err(err).Str("operation", op).Msg("maurice members admin request failed")
	return errMauriceInternal
}

func (r *Resolver) mauriceMembers(ctx context.Context, instance string) (*model.MauriceMembers, error) {
	if r.MauriceMembers == nil {
		return nil, errMembersAdminNotConfigured
	}
	roster, err := r.MauriceMembers.Roster(ctx, instance)
	if err != nil {
		return nil, clientMemberError("mauriceMembers", err)
	}
	out := &model.MauriceMembers{
		Instance:           instance,
		Members:            make([]*model.MauriceMember, 0, len(roster.Members)),
		UnlistedUsers:      make([]*model.MauriceUnlistedUser, 0, len(roster.Unlisted)),
		PendingRevocations: nonNilStrings(roster.Access.PendingRevocations),
		AccessAppliedAt:    roster.Grants.AppliedAt,
		PendingSteps:       toAccessSteps(roster.Access.Steps),
	}
	for _, member := range roster.Members {
		m := toMauriceMember(member)
		if access, gated := roster.Access.Access(member.Email); gated {
			m.Access = new(memberAccesses[access])
		}
		out.Members = append(out.Members, m)
	}
	for _, user := range roster.Unlisted {
		out.UnlistedUsers = append(out.UnlistedUsers, &model.MauriceUnlistedUser{
			ID:             user.ID,
			AuthProvider:   user.AuthProvider,
			Username:       user.Username,
			DisplayName:    optionalString(user.DisplayName),
			Email:          optionalString(user.Email),
			FirstSeenAt:    user.FirstSeenAt,
			LastActivityAt: user.LastActivityAt,
		})
	}
	return out, nil
}

func (r *Resolver) createMauriceMember(ctx context.Context, input model.CreateMauriceMemberInput) (*model.MauriceMember, error) {
	if r.MauriceMembers == nil {
		return nil, errMembersAdminNotConfigured
	}
	entry := appuser.MemberEntry{Email: input.Email, Member: appuser.Member{
		Name:       derefString(input.Name),
		YahooEmail: derefString(input.YahooEmail),
		Invite:     input.Invite != nil && *input.Invite,
		Active:     input.Active != nil && *input.Active,
	}}
	member, err := r.MauriceMembers.Create(ctx, input.Instance, entry)
	if err != nil {
		return nil, clientMemberError("createMauriceMember", err)
	}
	log.Info().Str("instance", input.Instance).Str("email", member.Email).Msg("created maurice member")
	return toMauriceMember(member), nil
}

func (r *Resolver) updateMauriceMember(ctx context.Context, instance, email string, input model.UpdateMauriceMemberInput) (*model.MauriceMember, error) {
	if r.MauriceMembers == nil {
		return nil, errMembersAdminNotConfigured
	}
	patch := memberadmin.Patch{Invite: input.Invite, Active: input.Active}
	if value, set := input.Name.ValueOK(); set {
		patch.Name = new(derefString(value))
	}
	if value, set := input.YahooEmail.ValueOK(); set {
		patch.YahooEmail = new(derefString(value))
	}
	if value, set := input.Timezone.ValueOK(); set {
		patch.Timezone = new(derefString(value))
	}
	member, err := r.MauriceMembers.Update(ctx, instance, email, patch)
	if err != nil {
		return nil, clientMemberError("updateMauriceMember", err)
	}
	log.Info().Str("instance", instance).Str("email", member.Email).Msg("updated maurice member")
	return toMauriceMember(member), nil
}

func (r *Resolver) deleteMauriceMember(ctx context.Context, instance, email string) (bool, error) {
	if r.MauriceMembers == nil {
		return false, errMembersAdminNotConfigured
	}
	if err := r.MauriceMembers.Delete(ctx, instance, email); err != nil {
		return false, clientMemberError("deleteMauriceMember", err)
	}
	log.Info().Str("instance", instance).Str("email", email).Msg("deleted maurice member")
	return true, nil
}

func (r *Resolver) sendMauriceInvites(ctx context.Context, instance string, emails []string, resend *bool,
	language *model.MauriceInviteLanguageChoice,
) ([]*model.MauriceInviteResult, error) {
	if r.MauriceMembers == nil {
		return nil, errMembersAdminNotConfigured
	}
	results, err := r.MauriceMembers.SendInvites(ctx, instance, emails, resend != nil && *resend, inviteChoice(language))
	if err != nil && results == nil {
		return nil, clientMemberError("sendMauriceInvites", err)
	}
	if err != nil {
		// The call stopped after its sends began: every email's result
		// is returned, beside the error, so the sent ones are known.
		graphql.AddError(ctx, clientMemberError("sendMauriceInvites", err))
	}
	out := make([]*model.MauriceInviteResult, 0, len(results))
	for _, result := range results {
		out = append(out, toInviteResult(result))
	}
	return out, nil
}

func (r *Resolver) mauriceAccessList(ctx context.Context, instance string) ([]string, error) {
	if r.MauriceMembers == nil {
		return nil, errMembersAdminNotConfigured
	}
	emails, err := r.MauriceMembers.AccessList(ctx, instance)
	if err != nil {
		return nil, clientMemberError("mauriceAccessList", err)
	}
	return nonNilStrings(emails), nil
}

func (r *Resolver) recordMauriceAccess(ctx context.Context, instance string, emails []string) (*time.Time, error) {
	if r.MauriceMembers == nil {
		return nil, errMembersAdminNotConfigured
	}
	at, err := r.MauriceMembers.RecordAccess(ctx, instance, emails, time.Now())
	if err != nil {
		return nil, clientMemberError("recordMauriceAccess", err)
	}
	log.Info().Str("instance", instance).Int("emails", len(emails)).Time("applied_at", at).
		Msg("recorded cloudflare access apply")
	return &at, nil
}

func (r *Resolver) setMauriceMemberActive(ctx context.Context, instance, email string, active bool) (bool, error) {
	if r.MauriceMembers == nil {
		return false, errMembersAdminNotConfigured
	}
	was, err := r.MauriceMembers.SetActive(ctx, instance, email, active)
	if err != nil {
		return false, clientMemberError("setMauriceMemberActive", err)
	}
	log.Info().Str("instance", instance).Str("email", email).Bool("active", active).Bool("was_active", was).
		Msg("set maurice member active")
	return was, nil
}

// memberAccesses maps each member access to its GraphQL value.
var memberAccesses = map[memberadmin.Access]model.MauriceMemberAccess{
	memberadmin.AccessGranted:      model.MauriceMemberAccessGranted,
	memberadmin.AccessPendingGrant: model.MauriceMemberAccessPendingGrant,
	memberadmin.AccessInactive:     model.MauriceMemberAccessInactive,
}

func toAccessSteps(steps []memberadmin.AccessStep) []*model.MauriceAccessStep {
	out := make([]*model.MauriceAccessStep, 0, len(steps))
	for _, step := range steps {
		out = append(out, &model.MauriceAccessStep{
			Recipe: step.Recipe, Reason: step.Reason,
			Grant: nonNilStrings(step.Grant), Revoke: nonNilStrings(step.Revoke),
		})
	}
	return out
}

func toMauriceMember(member memberadmin.Member) *model.MauriceMember {
	out := &model.MauriceMember{
		Email:      member.Email,
		Name:       optionalString(member.Name),
		YahooEmail: optionalString(member.YahooEmail),
		Invite:     member.Invite,
		Active:     member.Active,
		Timezone:   optionalString(member.Timezone),
		CreatedAt:  member.CreatedAt,
		UpdatedAt:  member.UpdatedAt,
		Login: &model.MauriceMemberLogin{
			FirstLoginAt:   member.Login.FirstLoginAt,
			LastActivityAt: member.Login.LastActivityAt,
		},
		LoggedInSinceLastInvite: member.LoggedInSinceLastInvite(),
	}
	if inv := member.Invitation; inv != nil {
		out.Invitation = &model.MauriceMemberInvitation{
			FirstSentAt: inv.FirstSentAt, LastSentAt: inv.LastSentAt, SendCount: inv.Sends,
		}
	}
	return out
}

var (
	inviteStatuses = map[memberadmin.SendStatus]model.MauriceInviteStatus{
		memberadmin.SendSent:    model.MauriceInviteStatusSent,
		memberadmin.SendSkipped: model.MauriceInviteStatusSkipped,
		memberadmin.SendFailed:  model.MauriceInviteStatusFailed,
	}
	inviteSkipReasons = map[memberadmin.SkipReason]model.MauriceInviteSkipReason{
		memberadmin.SkipAlreadySent:     model.MauriceInviteSkipReasonAlreadySent,
		memberadmin.SkipNotMember:       model.MauriceInviteSkipReasonNotAMember,
		memberadmin.SkipNotMarkedInvite: model.MauriceInviteSkipReasonNotMarkedInvite,
		memberadmin.SkipAccessPending:   model.MauriceInviteSkipReasonAccessPending,
		memberadmin.SkipInactive:        model.MauriceInviteSkipReasonInactive,
	}
)

func toInviteResult(result memberadmin.SendResult) *model.MauriceInviteResult {
	out := &model.MauriceInviteResult{
		Email:     result.Email,
		Status:    inviteStatuses[result.Status],
		Error:     optionalString(result.Error),
		SendCount: result.Sends,
	}
	if reason, ok := inviteSkipReasons[result.SkipReason]; ok {
		out.SkipReason = &reason
	}
	if !result.SentAt.IsZero() {
		out.SentAt = new(result.SentAt.UTC())
	}
	return out
}
