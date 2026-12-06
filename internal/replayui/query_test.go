package replayui

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/sperano/puckdb/internal/graph/generated"
)

// replayQueryPattern extracts the page's REPLAY_QUERY template literal.
var replayQueryPattern = regexp.MustCompile("(?s)const REPLAY_QUERY = `(.*?)`;")

func pageQuery(t *testing.T) string {
	t.Helper()
	source, err := os.ReadFile("web/app.js")
	if err != nil {
		t.Fatalf("read app.js: %v", err)
	}
	match := replayQueryPattern.FindSubmatch(source)
	if match == nil {
		t.Fatal("app.js has no REPLAY_QUERY template literal")
	}
	return string(match[1])
}

func apiSchema() *ast.Schema {
	return generated.NewExecutableSchema(generated.Config{}).Schema()
}

// TestPageQueryMatchesSchema validates the query app.js sends against the
// API's GraphQL schema (nil rules: gqlparser's default validation rules), which the Node tests (fake fetch) never see.
func TestPageQueryMatchesSchema(t *testing.T) {
	if _, errs := gqlparser.LoadQueryWithRules(apiSchema(), pageQuery(t), nil); len(errs) > 0 {
		t.Fatalf("REPLAY_QUERY does not validate against the schema: %v", errs)
	}
}

// TestPageQueryValidationRejectsUnknownField checks the validation above can
// fail: the same query with a field the schema lacks is refused.
func TestPageQueryValidationRejectsUnknownField(t *testing.T) {
	const unknown = "notAReplayField"
	query := strings.Replace(pageQuery(t), "duration", "duration "+unknown, 1)
	_, errs := gqlparser.LoadQueryWithRules(apiSchema(), query, nil)
	if len(errs) != 1 || !strings.Contains(errs[0].Message, `Cannot query field "`+unknown+`"`) {
		t.Fatalf("want one unknown-field error for %s, got %v", unknown, errs)
	}
}
