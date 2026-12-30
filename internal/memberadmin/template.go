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

// InviteTemplate reads instance's invitation template, the default when it
// has none.
func (s Service) InviteTemplate(ctx context.Context, instance string) (memberinvite.StoredTemplate, error) {
	instance, err := instanceName(instance)
	if err != nil {
		return memberinvite.StoredTemplate{}, err
	}
	return s.templates().Template(ctx, instance)
}

// SetInviteTemplate validates and stores instance's invitation template
// (memberinvite.ErrInvalidTemplate when refused), updated at at.
func (s Service) SetInviteTemplate(ctx context.Context, instance string, template memberinvite.Template, at time.Time) (memberinvite.StoredTemplate, error) {
	instance, err := instanceName(instance)
	if err != nil {
		return memberinvite.StoredTemplate{}, err
	}
	return s.templates().SetTemplate(ctx, instance, template, at)
}

// ResetInviteTemplate deletes instance's stored template and returns the
// default now in force.
func (s Service) ResetInviteTemplate(ctx context.Context, instance string) (memberinvite.StoredTemplate, error) {
	instance, err := instanceName(instance)
	if err != nil {
		return memberinvite.StoredTemplate{}, err
	}
	if _, err := s.templates().ResetTemplate(ctx, instance); err != nil {
		return memberinvite.StoredTemplate{}, err
	}
	return memberinvite.StoredTemplate{Template: memberinvite.DefaultTemplate(), IsDefault: true}, nil
}

// PreviewInvite renders an invitation of instance without sending or
// storing anything: the draft subject and body where given, the instance's
// template for the part that is nil, for the member with email (any member,
// ErrMemberNotFound otherwise) or, with a nil email, for SampleInvitee. The
// draft is validated as SetInviteTemplate validates it, and the link is the
// instance's --invite-urls entry (ErrInviteURLNotConfigured without one).
func (s Service) PreviewInvite(ctx context.Context, instance string, email, subject, body *string) (Preview, error) {
	instance, err := instanceName(instance)
	if err != nil {
		return Preview{}, err
	}
	url, ok := s.Sender.Config.URLs[instance]
	if !ok {
		return Preview{}, fmt.Errorf("%w: %s (--invite-urls)", ErrInviteURLNotConfigured, instance)
	}
	template, err := s.draft(ctx, instance, subject, body)
	if err != nil {
		return Preview{}, err
	}
	invitee, sample, err := s.previewInvitee(ctx, instance, email)
	if err != nil {
		return Preview{}, err
	}
	renderedSubject, renderedBody := template.Render(invitee, url)
	return Preview{To: invitee.Email, Subject: renderedSubject, Body: renderedBody, Sample: sample}, nil
}

// draft is the stored template with the given parts replaced, validated;
// with both parts given, the stored template is not read, so a stored row
// Validate refuses does not block a complete draft.
func (s Service) draft(ctx context.Context, instance string, subject, body *string) (memberinvite.Template, error) {
	var template memberinvite.Template
	if subject == nil || body == nil {
		stored, err := s.templates().Template(ctx, instance)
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
