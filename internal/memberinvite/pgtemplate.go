package memberinvite

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// ErrUnknownLanguage is the error kind of a template language that is not
// one (Language.Valid), or a Choice that is not one.
var ErrUnknownLanguage = errors.New("unknown invitation language")

// StoredTemplate is an instance's invitation template in one language: the
// stored one, or DefaultTemplate (IsDefault, UpdatedAt nil) when the
// instance has none in it.
type StoredTemplate struct {
	Template
	Language  Language
	IsDefault bool
	// UpdatedAt is when the stored template was last set (UTC); nil for
	// the default.
	UpdatedAt *time.Time
}

func checkLanguage(language Language) error {
	if !language.Valid() {
		return fmt.Errorf("%w: %q", ErrUnknownLanguage, language)
	}
	return nil
}

// Template reads instance's invitation template in language
// (app_member_invite_templates), DefaultTemplate when it has none. A stored
// template Validate refuses (one written past the api) is an error, so no
// invitation goes out with it.
func (s *PGStore) Template(ctx context.Context, instance string, language Language) (StoredTemplate, error) {
	if err := checkLanguage(language); err != nil {
		return StoredTemplate{}, err
	}
	row, err := sqlcdb.New(s.pool).GetMemberInviteTemplate(ctx, sqlcdb.GetMemberInviteTemplateParams{
		Instance: instance, Language: string(language),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredTemplate{Template: DefaultTemplate(language), Language: language, IsDefault: true}, nil
	}
	if err != nil {
		return StoredTemplate{}, fmt.Errorf("read %s invitation template: %w", language, err)
	}
	template := Template{Subject: row.Subject, Body: row.Body}
	if err := template.Validate(); err != nil {
		return StoredTemplate{}, fmt.Errorf("stored %s invitation template of %s: %w", language, instance, err)
	}
	updated := row.UpdatedAt.Time.UTC()
	return StoredTemplate{Template: template, Language: language, UpdatedAt: &updated}, nil
}

// Templates reads instance's template of each language choice uses and
// gives the invitation text of choice (For): one template, or both composed,
// French then English.
func (s *PGStore) Templates(ctx context.Context, instance string, choice Choice) (Template, error) {
	languages := choice.Languages()
	if languages == nil {
		return Template{}, fmt.Errorf("%w: %q", ErrUnknownLanguage, choice)
	}
	templates := make(map[Language]Template, len(languages))
	for _, language := range languages {
		stored, err := s.Template(ctx, instance, language)
		if err != nil {
			return Template{}, err
		}
		templates[language] = stored.Template
	}
	return For(choice, templates)
}

// SetTemplate validates template and stores it as instance's template in
// language, updated at at, replacing the one stored in that language.
func (s *PGStore) SetTemplate(ctx context.Context, instance string, language Language, template Template, at time.Time) (StoredTemplate, error) {
	if err := checkLanguage(language); err != nil {
		return StoredTemplate{}, err
	}
	if err := template.Validate(); err != nil {
		return StoredTemplate{}, err
	}
	updated, err := sqlcdb.New(s.pool).UpsertMemberInviteTemplate(ctx, sqlcdb.UpsertMemberInviteTemplateParams{
		Instance:  instance,
		Language:  string(language),
		Subject:   template.Subject,
		Body:      template.Body,
		UpdatedAt: pgtype.Timestamptz{Time: at, Valid: true},
	})
	if err != nil {
		return StoredTemplate{}, fmt.Errorf("store %s invitation template: %w", language, err)
	}
	at = updated.Time.UTC()
	return StoredTemplate{Template: template, Language: language, UpdatedAt: &at}, nil
}

// ResetTemplate deletes instance's stored template in language, so
// DefaultTemplate applies again; it reports whether one was stored.
func (s *PGStore) ResetTemplate(ctx context.Context, instance string, language Language) (bool, error) {
	if err := checkLanguage(language); err != nil {
		return false, err
	}
	n, err := sqlcdb.New(s.pool).DeleteMemberInviteTemplate(ctx, sqlcdb.DeleteMemberInviteTemplateParams{
		Instance: instance, Language: string(language),
	})
	if err != nil {
		return false, fmt.Errorf("reset %s invitation template: %w", language, err)
	}
	return n > 0, nil
}
