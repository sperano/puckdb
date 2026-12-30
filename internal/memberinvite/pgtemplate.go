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

// StoredTemplate is an instance's invitation template: the stored one, or
// DefaultTemplate (IsDefault, UpdatedAt nil) when the instance has none.
type StoredTemplate struct {
	Template
	IsDefault bool
	// UpdatedAt is when the stored template was last set (UTC); nil for
	// the default.
	UpdatedAt *time.Time
}

// Template reads instance's invitation template (app_member_invite_templates),
// DefaultTemplate when it has none. A stored template Validate refuses (one
// written past the api) is an error, so no invitation goes out with it.
func (s *PGStore) Template(ctx context.Context, instance string) (StoredTemplate, error) {
	row, err := sqlcdb.New(s.pool).GetMemberInviteTemplate(ctx, instance)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredTemplate{Template: DefaultTemplate(), IsDefault: true}, nil
	}
	if err != nil {
		return StoredTemplate{}, fmt.Errorf("read invitation template: %w", err)
	}
	template := Template{Subject: row.Subject, Body: row.Body}
	if err := template.Validate(); err != nil {
		return StoredTemplate{}, fmt.Errorf("stored invitation template of %s: %w", instance, err)
	}
	updated := row.UpdatedAt.Time.UTC()
	return StoredTemplate{Template: template, UpdatedAt: &updated}, nil
}

// SetTemplate validates template and stores it as instance's, updated at
// at, replacing the one stored.
func (s *PGStore) SetTemplate(ctx context.Context, instance string, template Template, at time.Time) (StoredTemplate, error) {
	if err := template.Validate(); err != nil {
		return StoredTemplate{}, err
	}
	updated, err := sqlcdb.New(s.pool).UpsertMemberInviteTemplate(ctx, sqlcdb.UpsertMemberInviteTemplateParams{
		Instance:  instance,
		Subject:   template.Subject,
		Body:      template.Body,
		UpdatedAt: pgtype.Timestamptz{Time: at, Valid: true},
	})
	if err != nil {
		return StoredTemplate{}, fmt.Errorf("store invitation template: %w", err)
	}
	at = updated.Time.UTC()
	return StoredTemplate{Template: template, UpdatedAt: &at}, nil
}

// ResetTemplate deletes instance's stored template, so DefaultTemplate
// applies again; it reports whether one was stored.
func (s *PGStore) ResetTemplate(ctx context.Context, instance string) (bool, error) {
	n, err := sqlcdb.New(s.pool).DeleteMemberInviteTemplate(ctx, instance)
	if err != nil {
		return false, fmt.Errorf("reset invitation template: %w", err)
	}
	return n > 0, nil
}
