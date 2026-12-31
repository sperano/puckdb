package memberinvite

import (
	"fmt"
	"strings"
)

// Language is the language of one stored invitation template
// (app_member_invite_templates.language).
type Language string

const (
	// LanguageFrench is the Québec French template.
	LanguageFrench Language = "fr"
	// LanguageEnglish is the English template.
	LanguageEnglish Language = "en"
)

// Languages lists the template languages, French first.
func Languages() []Language { return []Language{LanguageFrench, LanguageEnglish} }

// Valid reports whether l is a template language.
func (l Language) Valid() bool { return l == LanguageFrench || l == LanguageEnglish }

// Choice is the language an invitation is sent or previewed in: one
// template's, or both, French then English (Compose).
type Choice string

const (
	// ChoiceFrench sends the French template alone.
	ChoiceFrench Choice = "fr"
	// ChoiceEnglish sends the English template alone.
	ChoiceEnglish Choice = "en"
	// ChoiceBoth sends both templates composed, French then English; the
	// zero Choice means it too, so a caller naming no language sends the
	// bilingual invitation.
	ChoiceBoth Choice = "both"
)

// Languages lists the templates c is made of, in order; nil for a Choice
// that is none of the above. The zero Choice is ChoiceBoth.
func (c Choice) Languages() []Language {
	switch c {
	case ChoiceFrench:
		return []Language{LanguageFrench}
	case ChoiceEnglish:
		return []Language{LanguageEnglish}
	case ChoiceBoth, "":
		return Languages()
	}
	return nil
}

// ParseChoice reads a choice written fr, en or both, in any case; empty is
// ChoiceBoth.
func ParseChoice(s string) (Choice, error) {
	c := Choice(strings.ToLower(strings.TrimSpace(s)))
	if c == "" {
		return ChoiceBoth, nil
	}
	if c.Languages() == nil {
		return "", fmt.Errorf("language %q: want %s, %s or %s", s, ChoiceFrench, ChoiceEnglish, ChoiceBoth)
	}
	return c, nil
}

// Separators of a bilingual invitation (Compose).
const (
	// SubjectSeparator joins the French and English subjects.
	SubjectSeparator = " / "
	// BodySeparator joins the French body, its trailing line breaks
	// removed, and the English body.
	BodySeparator = "\n\n--\n\n"
)

// Compose is the bilingual invitation: the French subject, then the English
// one, joined by SubjectSeparator; the French body without its trailing
// line breaks, BodySeparator, then the English body. Composing the two
// default templates gives the bilingual text of an instance with none.
func Compose(french, english Template) Template {
	return Template{
		Subject: french.Subject + SubjectSeparator + english.Subject,
		Body:    strings.TrimRight(french.Body, "\r\n") + BodySeparator + english.Body,
	}
}

// For is the invitation text of choice from templates, holding the
// template of each language choice uses: one template, or both composed
// (Compose). It fails for a Choice that is not one, or a missing template.
func For(choice Choice, templates map[Language]Template) (Template, error) {
	languages := choice.Languages()
	if languages == nil {
		return Template{}, fmt.Errorf("unknown invitation language %q", choice)
	}
	parts := make([]Template, 0, len(languages))
	for _, l := range languages {
		t, ok := templates[l]
		if !ok {
			return Template{}, fmt.Errorf("no %s invitation template", l)
		}
		parts = append(parts, t)
	}
	if len(parts) == 1 {
		return parts[0], nil
	}
	return Compose(parts[0], parts[1]), nil
}
