package memberinvite

import (
	"strings"
	"testing"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const renderURL = "https://maurice.example.com"

func TestDefaultTemplateIsValid(t *testing.T) {
	for _, language := range Languages() {
		require.NoError(t, DefaultTemplate(language).Validate(), language)
	}
}

func TestDefaultTemplate_UnknownLanguageIsZero(t *testing.T) {
	assert.Equal(t, Template{}, DefaultTemplate("de"))
}

func TestRender_EachPlaceholder(t *testing.T) {
	jean := appuser.Invitee{Email: "jean@example.com", Name: "Jean"}
	anonymous := appuser.Invitee{Email: "x@example.com"}
	tests := []struct {
		placeholder string
		invitee     appuser.Invitee
		want        string
	}{
		{"{{name}}", jean, "Jean"},
		{"{{name}}", anonymous, ""},
		{"{{email}}", jean, "jean@example.com"},
		{"{{url}}", jean, renderURL},
	}
	for _, tt := range tests {
		t.Run(tt.placeholder+"/"+tt.invitee.Email, func(t *testing.T) {
			template := Template{Subject: "[" + tt.placeholder + "]", Body: "{{url}} [" + tt.placeholder + "]"}
			require.NoError(t, template.Validate())
			subject, body := template.Render(tt.invitee, renderURL)
			assert.Equal(t, "["+tt.want+"]", subject)
			assert.Equal(t, renderURL+" ["+tt.want+"]", body)
		})
	}
}

func TestRender_EmptyNameTakesTheSpacesBeforeIt(t *testing.T) {
	template := Template{Subject: "Salut {{name}} !", Body: "Hi {{name}}, go to {{url}}.\n{{name}} Hello  {{name}}\nBonjour \t {{name}},"}
	subject, body := template.Render(appuser.Invitee{Email: "x@example.com"}, renderURL)
	assert.Equal(t, "Salut !", subject)
	assert.Equal(t, "Hi, go to "+renderURL+".\n Hello\nBonjour,", body)

	subject, body = template.Render(appuser.Invitee{Email: "x@example.com", Name: "Zoé"}, renderURL)
	assert.Equal(t, "Salut Zoé !", subject)
	assert.Equal(t, "Hi Zoé, go to "+renderURL+".\nZoé Hello  Zoé\nBonjour \t Zoé,", body)
}

func TestPlaceholders_ListsEveryPlaceholder(t *testing.T) {
	var names []string
	for _, p := range Placeholders() {
		names = append(names, p.Name)
		assert.NotEmpty(t, p.Description, p.Name)
	}
	assert.Equal(t, []string{"name", "email", "url"}, names)
}

// A value is substituted once: a name holding a placeholder stays literal.
func TestRender_DoesNotExpandValues(t *testing.T) {
	template := Template{Subject: "{{name}}", Body: "{{name}} {{url}}"}
	subject, body := template.Render(appuser.Invitee{Email: "a@example.com", Name: "{{url}}"}, renderURL)
	assert.Equal(t, "{{url}}", subject)
	assert.Equal(t, "{{url}} "+renderURL, body)
}

func TestRender_SubjectStaysOneLine(t *testing.T) {
	template := Template{Subject: "Hi {{name}}", Body: "{{name}} {{url}}"}
	subject, body := template.Render(appuser.Invitee{Email: "a@example.com", Name: "Jean\r\nBcc: x"}, renderURL)
	assert.Equal(t, "Hi Jean Bcc: x", subject)
	assert.Equal(t, "Jean\r\nBcc: x "+renderURL, body, "the body keeps the value as it is")
}

func TestValidate_Refusals(t *testing.T) {
	ok := DefaultTemplate(LanguageFrench)
	tests := []struct {
		name     string
		template Template
		want     string
	}{
		{"unknown placeholder in the body", Template{Subject: ok.Subject, Body: "{{url}} {{nom}}"},
			"invalid invitation template: unknown placeholder {{nom}} in the body (known: {{name}}, {{email}}, {{url}})"},
		{"unknown placeholder in the subject", Template{Subject: "Hi {{first_name}}", Body: ok.Body},
			"invalid invitation template: unknown placeholder {{first_name}} in the subject (known: {{name}}, {{email}}, {{url}})"},
		{"removed French greeting", Template{Subject: ok.Subject, Body: "{{greeting_fr}} {{url}}"},
			"invalid invitation template: unknown placeholder {{greeting_fr}} in the body (known: {{name}}, {{email}}, {{url}})"},
		{"removed English greeting", Template{Subject: "{{greeting_en}}", Body: ok.Body},
			"invalid invitation template: unknown placeholder {{greeting_en}} in the subject (known: {{name}}, {{email}}, {{url}})"},
		{"placeholder with spaces", Template{Subject: ok.Subject, Body: "{{ url }}"},
			"invalid invitation template: unknown placeholder {{ url }} in the body (known: {{name}}, {{email}}, {{url}})"},
		{"body without url", Template{Subject: ok.Subject, Body: "Hi {{name}}, come"},
			"invalid invitation template: the body must contain {{url}}"},
		{"url only in the subject", Template{Subject: "{{url}}", Body: "come"},
			"invalid invitation template: the body must contain {{url}}"},
		{"unclosed placeholder", Template{Subject: ok.Subject, Body: "{{url}} {{name"},
			"invalid invitation template: unpaired {{ or }} in the body"},
		{"stray closing braces", Template{Subject: "x }}", Body: ok.Body},
			"invalid invitation template: unpaired {{ or }} in the subject"},
		{"empty subject", Template{Subject: " ", Body: ok.Body}, "invalid invitation template: the subject is empty"},
		{"empty body", Template{Subject: ok.Subject, Body: "\n"}, "invalid invitation template: the body is empty"},
		{"subject with a line break", Template{Subject: "a\nb", Body: ok.Body}, "invalid invitation template: the subject must be one line"},
		{"subject with a carriage return", Template{Subject: "a\rb", Body: ok.Body}, "invalid invitation template: the subject must be one line"},
		{"subject too long", Template{Subject: strings.Repeat("é", MaxSubjectRunes+1), Body: ok.Body},
			"invalid invitation template: the subject has 201 characters, at most 200"},
		{"body too long", Template{Subject: ok.Subject, Body: "{{url}}" + strings.Repeat("é", MaxBodyRunes)},
			"invalid invitation template: the body has 10007 characters, at most 10000"},
		{"invalid UTF-8", Template{Subject: ok.Subject, Body: "{{url}} \xff"}, "invalid invitation template: the body is not valid UTF-8"},
		{"subject only the name", Template{Subject: " {{name}}{{name}} ", Body: ok.Body},
			"invalid invitation template: the subject is empty for a member without a name"},
		{"NUL in the subject", Template{Subject: "a\x00b", Body: ok.Body}, "invalid invitation template: the subject holds a NUL character"},
		{"NUL in the body", Template{Subject: ok.Subject, Body: "{{url}}\x00"}, "invalid invitation template: the body holds a NUL character"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.template.Validate()
			require.ErrorIs(t, err, ErrInvalidTemplate)
			assert.EqualError(t, err, tt.want)
		})
	}
}

func TestValidate_AcceptsTheNameWithOtherText(t *testing.T) {
	assert.NoError(t, Template{Subject: "Hi {{name}}", Body: "{{url}}"}.Validate())
	assert.NoError(t, Template{Subject: "Hi {{name}},", Body: "{{url}}"}.Validate())
}

func TestValidate_AcceptsTheBounds(t *testing.T) {
	template := Template{
		Subject: strings.Repeat("é", MaxSubjectRunes),
		Body:    "{{url}}" + strings.Repeat("é", MaxBodyRunes-len("{{url}}")),
	}
	assert.NoError(t, template.Validate())
}
