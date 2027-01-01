package memberinvite

import (
	"strings"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// bilingualDefault is the invitation of an instance with no stored
// template and no language chosen: both defaults composed.
func bilingualDefault() Template {
	return Compose(DefaultTemplate(LanguageFrench), DefaultTemplate(LanguageEnglish))
}

// The two default templates composed render, byte for byte, the bilingual
// text the invitation had before templates had a language.
func TestMessage_DefaultTemplate(t *testing.T) {
	at := time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)
	email := Message(bilingualDefault(), appuser.Invitee{Email: "zoe@example.com", Name: "Zoé"}, "https://maurice.example.com", "maurice@example.com", at)

	assert.Equal(t, "maurice@example.com", email.From)
	assert.Equal(t, []string{"zoe@example.com"}, email.To)
	assert.Equal(t, "Invitation à Maurice / Invitation to Maurice", email.Subject)
	assert.Equal(t, at, email.Date)
	assert.Equal(t, `Bonjour Zoé,

Tu es invité·e à essayer Maurice, l'assistant hockey du pool :
https://maurice.example.com

Connecte-toi avec cette adresse courriel (zoe@example.com).

--

Hi Zoé,

You are invited to try Maurice, the pool's hockey assistant:
https://maurice.example.com

Sign in with this email address (zoe@example.com).
`, email.Body)
	_, err := email.Message()
	require.NoError(t, err, "the invitation renders")
}

func TestMessage_DefaultFrenchAlone(t *testing.T) {
	email := Message(DefaultTemplate(LanguageFrench), appuser.Invitee{Email: "zoe@example.com", Name: "Zoé"},
		"https://maurice.example.com", "maurice@example.com", time.Time{})
	assert.Equal(t, "Invitation à Maurice", email.Subject)
	assert.Equal(t, `Bonjour Zoé,

Tu es invité·e à essayer Maurice, l'assistant hockey du pool :
https://maurice.example.com

Connecte-toi avec cette adresse courriel (zoe@example.com).
`, email.Body)
}

func TestMessage_DefaultEnglishAlone(t *testing.T) {
	email := Message(DefaultTemplate(LanguageEnglish), appuser.Invitee{Email: "zoe@example.com", Name: "Zoé"},
		"https://maurice.example.com", "maurice@example.com", time.Time{})
	assert.Equal(t, "Invitation to Maurice", email.Subject)
	assert.Equal(t, `Hi Zoé,

You are invited to try Maurice, the pool's hockey assistant:
https://maurice.example.com

Sign in with this email address (zoe@example.com).
`, email.Body)
}

func TestMessage_WithoutName(t *testing.T) {
	email := Message(bilingualDefault(), appuser.Invitee{Email: "x@example.com"}, "https://m.example.com", "m@example.com", time.Time{})
	assert.True(t, strings.HasPrefix(email.Body, "Bonjour ,\n"), email.Body)
	assert.Contains(t, email.Body, "\n--\n\nHi ,\n")
}

func TestMessage_RendersTheGivenTemplate(t *testing.T) {
	template := Template{Subject: "Salut {{name}}", Body: "Hi {{name}}, go to {{url}} as {{email}}."}
	email := Message(template, appuser.Invitee{Email: "zoe@example.com", Name: "Zoé"}, "https://m.example.com", "m@example.com", time.Time{})
	assert.Equal(t, "Salut Zoé", email.Subject)
	assert.Equal(t, "Hi Zoé, go to https://m.example.com as zoe@example.com.", email.Body)
}

func TestValidateURL(t *testing.T) {
	for _, ok := range []string{"https://maurice.puckdb.ai", "http://localhost:3000/"} {
		assert.NoError(t, ValidateURL(ok), ok)
	}
	for raw, want := range map[string]string{
		"":                     "is not an absolute http(s) URL",
		"maurice.puckdb.ai":    "is not an absolute http(s) URL",
		"ftp://example.com":    "is not an absolute http(s) URL",
		"https://":             "is not an absolute http(s) URL",
		"https://exa mple.com": "invalid character",
	} {
		err := ValidateURL(raw)
		require.Error(t, err, raw)
		assert.Contains(t, err.Error(), want, raw)
	}
}
