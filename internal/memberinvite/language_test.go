package memberinvite

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseChoice(t *testing.T) {
	for input, want := range map[string]Choice{
		"":     ChoiceBoth,
		"  ":   ChoiceBoth,
		"fr":   ChoiceFrench,
		"FR":   ChoiceFrench,
		" en ": ChoiceEnglish,
		"both": ChoiceBoth,
		"Both": ChoiceBoth,
	} {
		got, err := ParseChoice(input)
		require.NoError(t, err, input)
		assert.Equal(t, want, got, input)
	}
	_, err := ParseChoice("de")
	require.EqualError(t, err, `language "de": want fr, en or both`)
}

func TestChoice_Languages(t *testing.T) {
	assert.Equal(t, []Language{LanguageFrench}, ChoiceFrench.Languages())
	assert.Equal(t, []Language{LanguageEnglish}, ChoiceEnglish.Languages())
	assert.Equal(t, []Language{LanguageFrench, LanguageEnglish}, ChoiceBoth.Languages())
	assert.Equal(t, []Language{LanguageFrench, LanguageEnglish}, Choice("").Languages(), "the zero choice is both")
	assert.Nil(t, Choice("de").Languages())
}

func TestLanguage_Valid(t *testing.T) {
	assert.True(t, LanguageFrench.Valid())
	assert.True(t, LanguageEnglish.Valid())
	assert.False(t, Language("both").Valid(), "both is a choice, not a template language")
	assert.False(t, Language("").Valid())
}

// Compose puts French first, joins the subjects with " / " and the bodies
// with a "--" line, however many line breaks end the French body.
func TestCompose(t *testing.T) {
	french := Template{Subject: "Salut {{name}}", Body: "{{greeting_fr}} {{url}}\n\n\n"}
	english := Template{Subject: "Hi {{name}}", Body: "{{greeting_en}} {{url}}"}
	assert.Equal(t, Template{
		Subject: "Salut {{name}} / Hi {{name}}",
		Body:    "{{greeting_fr}} {{url}}\n\n--\n\n{{greeting_en}} {{url}}",
	}, Compose(french, english))

	noBreak := Template{Subject: "Salut", Body: "{{url}}"}
	assert.Equal(t, "{{url}}\n\n--\n\n{{greeting_en}} {{url}}", Compose(noBreak, english).Body)
}

func TestFor(t *testing.T) {
	french := Template{Subject: "Salut", Body: "fr {{url}}\n"}
	english := Template{Subject: "Hi", Body: "en {{url}}\n"}
	templates := map[Language]Template{LanguageFrench: french, LanguageEnglish: english}

	got, err := For(ChoiceFrench, templates)
	require.NoError(t, err)
	assert.Equal(t, french, got)
	got, err = For(ChoiceEnglish, templates)
	require.NoError(t, err)
	assert.Equal(t, english, got)
	got, err = For(ChoiceBoth, templates)
	require.NoError(t, err)
	assert.Equal(t, Template{Subject: "Salut / Hi", Body: "fr {{url}}\n\n--\n\nen {{url}}\n"}, got)

	_, err = For("de", templates)
	require.EqualError(t, err, `unknown invitation language "de"`)
	_, err = For(ChoiceBoth, map[Language]Template{LanguageFrench: french})
	require.EqualError(t, err, "no en invitation template")
}
