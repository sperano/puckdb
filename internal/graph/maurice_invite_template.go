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

// inviteLanguage is the template language of a GraphQL language.
func inviteLanguage(language model.MauriceInviteLanguage) memberinvite.Language {
	switch language {
	case model.MauriceInviteLanguageFr:
		return memberinvite.LanguageFrench
	case model.MauriceInviteLanguageEn:
		return memberinvite.LanguageEnglish
	}
	return memberinvite.Language(language) // refused downstream as unknown
}

// inviteChoice is the invitation language of a GraphQL choice; omitted, both.
func inviteChoice(choice *model.MauriceInviteLanguageChoice) memberinvite.Choice {
	if choice == nil {
		return memberinvite.ChoiceBoth
	}
	switch *choice {
	case model.MauriceInviteLanguageChoiceFr:
		return memberinvite.ChoiceFrench
	case model.MauriceInviteLanguageChoiceEn:
		return memberinvite.ChoiceEnglish
	case model.MauriceInviteLanguageChoiceBoth:
		return memberinvite.ChoiceBoth
	}
	return memberinvite.Choice(*choice) // refused downstream as unknown
}

// graphLanguage is the GraphQL language of a template language.
func graphLanguage(language memberinvite.Language) model.MauriceInviteLanguage {
	if language == memberinvite.LanguageEnglish {
		return model.MauriceInviteLanguageEn
	}
	return model.MauriceInviteLanguageFr
}

func (r *Resolver) mauriceInviteTemplate(ctx context.Context, instance string, language model.MauriceInviteLanguage) (*model.MauriceInviteTemplate, error) {
	if r.MauriceMembers == nil {
		return nil, errMembersAdminNotConfigured
	}
	stored, err := r.MauriceMembers.InviteTemplate(ctx, instance, inviteLanguage(language))
	if err != nil {
		return nil, clientMemberError("mauriceInviteTemplate", err)
	}
	return toInviteTemplate(strings.TrimSpace(instance), stored), nil
}

func (r *Resolver) setMauriceInviteTemplate(ctx context.Context, instance, subject, body string,
	language model.MauriceInviteLanguage,
) (*model.MauriceInviteTemplate, error) {
	if r.MauriceMembers == nil {
		return nil, errMembersAdminNotConfigured
	}
	stored, err := r.MauriceMembers.SetInviteTemplate(ctx, instance, inviteLanguage(language),
		memberinvite.Template{Subject: subject, Body: body}, time.Now())
	if err != nil {
		return nil, clientMemberError("setMauriceInviteTemplate", err)
	}
	log.Info().Str("instance", strings.TrimSpace(instance)).Str("language", string(stored.Language)).
		Msg("set maurice invitation template")
	return toInviteTemplate(strings.TrimSpace(instance), stored), nil
}

func (r *Resolver) resetMauriceInviteTemplate(ctx context.Context, instance string, language model.MauriceInviteLanguage) (*model.MauriceInviteTemplate, error) {
	if r.MauriceMembers == nil {
		return nil, errMembersAdminNotConfigured
	}
	stored, err := r.MauriceMembers.ResetInviteTemplate(ctx, instance, inviteLanguage(language))
	if err != nil {
		return nil, clientMemberError("resetMauriceInviteTemplate", err)
	}
	log.Info().Str("instance", strings.TrimSpace(instance)).Str("language", string(stored.Language)).
		Msg("reset maurice invitation template")
	return toInviteTemplate(strings.TrimSpace(instance), stored), nil
}

func (r *Resolver) previewMauriceInvite(ctx context.Context, instance string, email, subject, body *string,
	language *model.MauriceInviteLanguageChoice,
) (*model.MauriceInvitePreview, error) {
	if r.MauriceMembers == nil {
		return nil, errMembersAdminNotConfigured
	}
	preview, err := r.MauriceMembers.PreviewInvite(ctx, instance, memberadmin.PreviewRequest{
		Language: inviteChoice(language), Email: email, Subject: subject, Body: body,
	})
	if err != nil {
		return nil, clientMemberError("previewMauriceInvite", err)
	}
	return toInvitePreview(preview), nil
}

func toInviteTemplate(instance string, stored memberinvite.StoredTemplate) *model.MauriceInviteTemplate {
	placeholders := memberinvite.Placeholders()
	out := &model.MauriceInviteTemplate{
		Instance:     instance,
		Language:     graphLanguage(stored.Language),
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
