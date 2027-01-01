package memberinvite

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/sperano/puckdb/internal/appuser"
)

// Bounds of an invitation template, in code points; the
// app_member_invite_templates CHECK constraints use the same numbers.
const (
	MaxSubjectRunes = 200
	MaxBodyRunes    = 10000
)

// The placeholders a template may use, each written {{name}}.
const (
	// PlaceholderName is the member's name, empty when none.
	PlaceholderName = "name"
	// PlaceholderEmail is the member's login email.
	PlaceholderEmail = "email"
	// PlaceholderURL is the instance's address (--invite-urls); every body
	// must hold it.
	PlaceholderURL = "url"
)

// Placeholder is one placeholder a template may use: its name, written
// {{name}}, and what it is replaced with.
type Placeholder struct {
	Name        string
	Description string
}

// placeholders lists every placeholder, in the order Placeholders gives.
var placeholders = []Placeholder{
	{PlaceholderName, "the member's name; empty when none, the spaces and tabs before it removed"},
	{PlaceholderEmail, "the member's login email"},
	{PlaceholderURL, "the instance's address (--invite-urls); required in the body"},
}

// Placeholders lists every placeholder a template may use.
func Placeholders() []Placeholder { return slices.Clone(placeholders) }

// knownPlaceholder reports whether name is a placeholder.
func knownPlaceholder(name string) bool {
	return slices.ContainsFunc(placeholders, func(p Placeholder) bool { return p.Name == name })
}

// placeholderNames lists the placeholder names, comma-separated.
func placeholderNames() string {
	names := make([]string, 0, len(placeholders))
	for _, p := range placeholders {
		names = append(names, "{{"+p.Name+"}}")
	}
	return strings.Join(names, ", ")
}

// The built-in templates of an instance without a stored one, per
// language; composed (Compose), they give the bilingual invitation.
const (
	// DefaultSubjectFrench is the built-in French subject.
	DefaultSubjectFrench = "Invitation à Maurice"
	// DefaultBodyFrench is the built-in Québec French body.
	DefaultBodyFrench = `Bonjour {{name}},

Tu es invité·e à essayer Maurice, l'assistant hockey du pool :
{{url}}

Connecte-toi avec cette adresse courriel ({{email}}).
`
	// DefaultSubjectEnglish is the built-in English subject.
	DefaultSubjectEnglish = "Invitation to Maurice"
	// DefaultBodyEnglish is the built-in English body.
	DefaultBodyEnglish = `Hi {{name}},

You are invited to try Maurice, the pool's hockey assistant:
{{url}}

Sign in with this email address ({{email}}).
`
)

// Template is an invitation's subject and body, plain text with
// placeholders. Rendering only substitutes them: nothing in a template runs.
type Template struct {
	Subject string
	Body    string
}

// DefaultTemplate is the built-in template of language, used while an
// instance stores none for it; the zero Template for a language that is
// not one.
func DefaultTemplate(language Language) Template {
	switch language {
	case LanguageFrench:
		return Template{Subject: DefaultSubjectFrench, Body: DefaultBodyFrench}
	case LanguageEnglish:
		return Template{Subject: DefaultSubjectEnglish, Body: DefaultBodyEnglish}
	}
	return Template{}
}

// ErrInvalidTemplate is the error kind of every template Validate refuses.
var ErrInvalidTemplate = errors.New("invalid invitation template")

// placeholderPattern matches one {{name}} placeholder; a name is taken as
// written, so {{ url }} names " url ", an unknown placeholder.
var placeholderPattern = regexp.MustCompile(`\{\{([^{}]*)\}\}`)

// Validate refuses a template whose subject is empty (or only {{name}},
// empty for a member without a name), not one line or over
// MaxSubjectRunes, whose body is empty, over MaxBodyRunes or lacks {{url}},
// that uses an unknown placeholder or leaves a "{{" or "}}" unpaired, or
// that is not valid UTF-8 or holds a NUL character (which PostgreSQL text
// refuses). Each error wraps ErrInvalidTemplate and names
// the problem.
func (t Template) Validate() error {
	if err := checkPart("subject", t.Subject, MaxSubjectRunes); err != nil {
		return err
	}
	if strings.ContainsAny(t.Subject, "\r\n") {
		return fmt.Errorf("%w: the subject must be one line", ErrInvalidTemplate)
	}
	if strings.TrimSpace(strings.ReplaceAll(t.Subject, "{{"+PlaceholderName+"}}", "")) == "" {
		return fmt.Errorf("%w: the subject is empty for a member without a name", ErrInvalidTemplate)
	}
	if err := checkPart("body", t.Body, MaxBodyRunes); err != nil {
		return err
	}
	if !slices.Contains(usedPlaceholders(t.Body), PlaceholderURL) {
		return fmt.Errorf("%w: the body must contain {{%s}}", ErrInvalidTemplate, PlaceholderURL)
	}
	return nil
}

// checkPart refuses an empty, invalid UTF-8, NUL-holding or too long part,
// or one with an unknown or unpaired placeholder.
func checkPart(part, text string, maxRunes int) error {
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("%w: the %s is empty", ErrInvalidTemplate, part)
	}
	if !utf8.ValidString(text) {
		return fmt.Errorf("%w: the %s is not valid UTF-8", ErrInvalidTemplate, part)
	}
	if strings.ContainsRune(text, 0) {
		return fmt.Errorf("%w: the %s holds a NUL character", ErrInvalidTemplate, part)
	}
	if n := utf8.RuneCountInString(text); n > maxRunes {
		return fmt.Errorf("%w: the %s has %d characters, at most %d", ErrInvalidTemplate, part, n, maxRunes)
	}
	for _, name := range usedPlaceholders(text) {
		if !knownPlaceholder(name) {
			return fmt.Errorf("%w: unknown placeholder {{%s}} in the %s (known: %s)",
				ErrInvalidTemplate, name, part, placeholderNames())
		}
	}
	rest := placeholderPattern.ReplaceAllString(text, "")
	if strings.Contains(rest, "{{") || strings.Contains(rest, "}}") {
		return fmt.Errorf("%w: unpaired {{ or }} in the %s", ErrInvalidTemplate, part)
	}
	return nil
}

// usedPlaceholders lists the placeholder names text uses, in order.
func usedPlaceholders(text string) []string {
	var names []string
	for _, match := range placeholderPattern.FindAllStringSubmatch(text, -1) {
		names = append(names, match[1])
	}
	return names
}

// Render gives the subject and body for invitee at the instance's
// instanceURL. Each placeholder is replaced once, in one pass, so a value
// holding "{{url}}" stays as it is; a line break in a value becomes a space
// in the subject, which must stay one line. For a member without a name,
// {{name}} also takes the spaces and tabs before it, so "Bonjour {{name}}," reads
// "Bonjour,". A placeholder Validate would refuse is left as written.
func (t Template) Render(invitee appuser.Invitee, instanceURL string) (subject, body string) {
	values := placeholderValues(invitee, instanceURL)
	subjectValues := make(map[string]string, len(values))
	for name, value := range values {
		subjectValues[name] = oneLine(value)
	}
	subjectText, bodyText := t.Subject, t.Body
	if invitee.Name == "" {
		subjectText, bodyText = dropSpaceBeforeName(subjectText), dropSpaceBeforeName(bodyText)
	}
	return substitute(subjectText, subjectValues), substitute(bodyText, values)
}

// nameToken is the {{name}} placeholder as written in a template.
const nameToken = "{{" + PlaceholderName + "}}"

// spacedName is {{name}} with the run of spaces and tabs that separates it
// from the word before it (never a line break, so a line keeps its place).
var spacedName = regexp.MustCompile(`[ \t]+` + regexp.QuoteMeta(nameToken))

// dropSpaceBeforeName removes the spaces and tabs before each {{name}}, for
// a member whose name renders empty.
func dropSpaceBeforeName(text string) string {
	return spacedName.ReplaceAllLiteralString(text, nameToken)
}

func placeholderValues(invitee appuser.Invitee, instanceURL string) map[string]string {
	return map[string]string{
		PlaceholderName:  invitee.Name,
		PlaceholderEmail: invitee.Email,
		PlaceholderURL:   instanceURL,
	}
}

func substitute(text string, values map[string]string) string {
	return placeholderPattern.ReplaceAllStringFunc(text, func(match string) string {
		if value, ok := values[match[2:len(match)-2]]; ok {
			return value
		}
		return match
	})
}

var lineBreaks = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")

func oneLine(s string) string { return lineBreaks.Replace(s) }
