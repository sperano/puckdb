package graph

import (
	"context"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/memberadmin"
	"github.com/sperano/puckdb/internal/memberinvite"
)

// ErrorCodeInvalidTemplate is the code of an invitation template the
// members admin refuses (memberinvite.ErrInvalidTemplate).
const ErrorCodeInvalidTemplate = "INVALID_TEMPLATE"

func (r *Resolver) mauriceInviteTemplate(ctx context.Context, instance string) (*model.MauriceInviteTemplate, error) {
	if r.MauriceMembers == nil {
		return nil, errMembersAdminNotConfigured
	}
	stored, err := r.MauriceMembers.InviteTemplate(ctx, instance)
	if err != nil {
		return nil, clientMemberError("mauriceInviteTemplate", err)
	}
	return toInviteTemplate(strings.TrimSpace(instance), stored), nil
}

func (r *Resolver) setMauriceInviteTemplate(ctx context.Context, instance, subject, body string) (*model.MauriceInviteTemplate, error) {
	if r.MauriceMembers == nil {
		return nil, errMembersAdminNotConfigured
	}
	stored, err := r.MauriceMembers.SetInviteTemplate(ctx, instance, memberinvite.Template{Subject: subject, Body: body}, time.Now())
	if err != nil {
		return nil, clientMemberError("setMauriceInviteTemplate", err)
	}
	log.Info().Str("instance", strings.TrimSpace(instance)).Msg("set maurice invitation template")
	return toInviteTemplate(strings.TrimSpace(instance), stored), nil
}

func (r *Resolver) resetMauriceInviteTemplate(ctx context.Context, instance string) (*model.MauriceInviteTemplate, error) {
	if r.MauriceMembers == nil {
		return nil, errMembersAdminNotConfigured
	}
	stored, err := r.MauriceMembers.ResetInviteTemplate(ctx, instance)
	if err != nil {
		return nil, clientMemberError("resetMauriceInviteTemplate", err)
	}
	log.Info().Str("instance", strings.TrimSpace(instance)).Msg("reset maurice invitation template")
	return toInviteTemplate(strings.TrimSpace(instance), stored), nil
}

func (r *Resolver) previewMauriceInvite(ctx context.Context, instance string, email, subject, body *string) (*model.MauriceInvitePreview, error) {
	if r.MauriceMembers == nil {
		return nil, errMembersAdminNotConfigured
	}
	preview, err := r.MauriceMembers.PreviewInvite(ctx, instance, email, subject, body)
	if err != nil {
		return nil, clientMemberError("previewMauriceInvite", err)
	}
	return toInvitePreview(preview), nil
}

func toInviteTemplate(instance string, stored memberinvite.StoredTemplate) *model.MauriceInviteTemplate {
	placeholders := memberinvite.Placeholders()
	out := &model.MauriceInviteTemplate{
		Instance:     instance,
		Subject:      stored.Subject,
		Body:         stored.Body,
		IsDefault:    stored.IsDefault,
		UpdatedAt:    stored.UpdatedAt,
		Placeholders: make([]*model.MauriceInvitePlaceholder, 0, len(placeholders)),
	}
	for _, p := range placeholders {
		out.Placeholders = append(out.Placeholders, &model.MauriceInvitePlaceholder{
			Token: "{{" + p.Name + "}}", Description: p.Description,
		})
	}
	return out
}

func toInvitePreview(p memberadmin.Preview) *model.MauriceInvitePreview {
	return &model.MauriceInvitePreview{To: p.To, Subject: p.Subject, Body: p.Body, Sample: p.Sample}
}
