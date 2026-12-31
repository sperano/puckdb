package memberadmin

import (
	"context"
	"fmt"
	"time"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/memberinvite"
)

// SampleInvitee is who PreviewInvite renders for when given no email.
var SampleInvitee = appuser.Invitee{Email: "jean@example.com", Name: "Jean"}

// Preview is an invitation rendered without sending: to whom, its subject
// and body, and whether it was rendered for SampleInvitee.
type Preview struct {
	To      string
	Subject string
	Body    string
	Sample  bool
}

func (s Service) templates() *memberinvite.PGStore { return memberinvite.NewPGStore(s.Sender.Pool) }

// InviteTemplate reads instance's invitation template in language, the
// default when it has none.
func (s Service) InviteTemplate(ctx context.Context, instance string, language memberinvite.Language) (memberinvite.StoredTemplate, error) {
	instance, err := instanceName(instance)
	if err != nil {
		return memberinvite.StoredTemplate{}, err
	}
	return s.templates().Template(ctx, instance, language)
}

// SetInviteTemplate validates and stores instance's invitation template in
// language (memberinvite.ErrInvalidTemplate when refused), updated at at.
func (s Service) SetInviteTemplate(ctx context.Context, instance string, language memberinvite.Language,
	template memberinvite.Template, at time.Time,
) (memberinvite.StoredTemplate, error) {
	instance, err := instanceName(instance)
	if err != nil {
		return memberinvite.StoredTemplate{}, err
	}
	return s.templates().SetTemplate(ctx, instance, language, template, at)
}

// ResetInviteTemplate deletes instance's stored template in language and
// returns the default now in force.
func (s Service) ResetInviteTemplate(ctx context.Context, instance string, language memberinvite.Language) (memberinvite.StoredTemplate, error) {
	instance, err := instanceName(instance)
	if err != nil {
		return memberinvite.StoredTemplate{}, err
	}
	if _, err := s.templates().ResetTemplate(ctx, instance, language); err != nil {
		return memberinvite.StoredTemplate{}, err
	}
	return memberinvite.StoredTemplate{
		Template: memberinvite.DefaultTemplate(language), Language: language, IsDefault: true,
	}, nil
}

// PreviewRequest is what PreviewInvite renders: the invitation's language
// (the zero Choice is both), the member's email (nil: SampleInvitee) and a
// draft subject and body (nil: the stored template's).
type PreviewRequest struct {
	Language memberinvite.Choice
	Email    *string
	Subject  *string
	Body     *string
}

// PreviewInvite renders an invitation of instance without sending or
// storing anything: the instance's text in req.Language (one template, or
// both composed, as sent), for the member with req.Email (any member,
// ErrMemberNotFound otherwise) or, with a nil email, for SampleInvitee. A
// draft subject or body replaces the stored part of the one language it is
// written in, so it needs French or English (ErrInvalidArgument with both);
// it is validated as SetInviteTemplate validates it. The link is the
// instance's --invite-urls entry (ErrInviteURLNotConfigured without one).
func (s Service) PreviewInvite(ctx context.Context, instance string, req PreviewRequest) (Preview, error) {
	instance, err := instanceName(instance)
	if err != nil {
		return Preview{}, err
	}
	if req.Language.Languages() == nil {
		return Preview{}, fmt.Errorf("%w: %q", memberinvite.ErrUnknownLanguage, req.Language)
	}
	url, ok := s.Sender.Config.URLs[instance]
	if !ok {
		return Preview{}, fmt.Errorf("%w: %s (--invite-urls)", ErrInviteURLNotConfigured, instance)
	}
	template, err := s.previewText(ctx, instance, req.Language, req.Subject, req.Body)
	if err != nil {
		return Preview{}, err
	}
	invitee, sample, err := s.previewInvitee(ctx, instance, req.Email)
	if err != nil {
		return Preview{}, err
	}
	renderedSubject, renderedBody := template.Render(invitee, url)
	return Preview{To: invitee.Email, Subject: renderedSubject, Body: renderedBody, Sample: sample}, nil
}

// previewText is the text a preview renders: with a draft, the one
// language's draft (both refused); without, the stored text of choice,
// composed as sent.
func (s Service) previewText(ctx context.Context, instance string, choice memberinvite.Choice,
	subject, body *string,
) (memberinvite.Template, error) {
	if subject == nil && body == nil {
		return s.templates().Templates(ctx, instance, choice)
	}
	languages := choice.Languages()
	if len(languages) != 1 {
		return memberinvite.Template{}, fmt.Errorf(
			"%w: a draft subject or body is one language's: preview it in FR or EN", ErrInvalidArgument)
	}
	return s.draft(ctx, instance, languages[0], subject, body)
}

// draft is the stored template in language with the given parts replaced,
// validated; with both parts given, the stored template is not read, so a
// stored row Validate refuses does not block a complete draft.
func (s Service) draft(ctx context.Context, instance string, language memberinvite.Language,
	subject, body *string,
) (memberinvite.Template, error) {
	var template memberinvite.Template
	if subject == nil || body == nil {
		stored, err := s.templates().Template(ctx, instance, language)
		if err != nil {
			return memberinvite.Template{}, err
		}
		template = stored.Template
	}
	if subject != nil {
		template.Subject = *subject
	}
	if body != nil {
		template.Body = *body
	}
	if err := template.Validate(); err != nil {
		return memberinvite.Template{}, err
	}
	return template, nil
}

// previewInvitee is the member with email, or SampleInvitee (sample) when
// email is nil.
func (s Service) previewInvitee(ctx context.Context, instance string, email *string) (appuser.Invitee, bool, error) {
	if email == nil {
		return SampleInvitee, true, nil
	}
	key := emailKey(*email)
	if key == "" {
		return appuser.Invitee{}, false, fmt.Errorf("%w: email is blank", ErrInvalidEmail)
	}
	members, err := s.Sender.members(ctx, instance)
	if err != nil {
		return appuser.Invitee{}, false, err
	}
	member, ok := members.Lookup(key)
	if !ok {
		return appuser.Invitee{}, false, fmt.Errorf("%w: %s on %s", ErrMemberNotFound, key, instance)
	}
	return appuser.Invitee{Email: key, Name: member.Name}, false, nil
}
