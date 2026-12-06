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

// queryPattern extracts each `const <NAME>_QUERY = `...`;` template literal.
var queryPattern = regexp.MustCompile("(?s)const ([A-Z_]+_QUERY) = `(.*?)`;")

// pageScripts are the shipped scripts that send GraphQL queries.
var pageScripts = []string{"web/app.js", "web/panels.js"}

// wantQueries are the queries the page sends, so a renamed constant the
// pattern no longer finds fails instead of going unchecked.
var wantQueries = []string{"REPLAY_QUERY", "FANTASY_TEAMS_QUERY", "FANTASY_NIGHT_QUERY"}

// pageQueries returns every query constant of the page scripts by name.
func pageQueries(t *testing.T) map[string]string {
	t.Helper()
	queries := map[string]string{}
	for _, script := range pageScripts {
		source, err := os.ReadFile(script)
		if err != nil {
			t.Fatalf("read %s: %v", script, err)
		}
		for _, m := range queryPattern.FindAllSubmatch(source, -1) {
			queries[string(m[1])] = string(m[2])
		}
	}
	for _, name := range wantQueries {
		if _, ok := queries[name]; !ok {
			t.Fatalf("no %s template literal in %v", name, pageScripts)
		}
	}
	return queries
}

func apiSchema() *ast.Schema {
	return generated.NewExecutableSchema(generated.Config{}).Schema()
}

// TestPageQueriesMatchSchema validates every query the page sends against
// the API's GraphQL schema (nil rules: gqlparser's default validation
// rules), which the Node tests (fake fetch) never see.
func TestPageQueriesMatchSchema(t *testing.T) {
	for name, query := range pageQueries(t) {
		if _, errs := gqlparser.LoadQueryWithRules(apiSchema(), query, nil); len(errs) > 0 {
			t.Errorf("%s does not validate against the schema: %v", name, errs)
		}
	}
}

// TestPageQueryValidationRejectsUnknownField checks the validation above can
// fail: the replay query with a field the schema lacks is refused.
func TestPageQueryValidationRejectsUnknownField(t *testing.T) {
	const unknown = "notAReplayField"
	query := strings.Replace(pageQueries(t)["REPLAY_QUERY"], "duration", "duration "+unknown, 1)
	_, errs := gqlparser.LoadQueryWithRules(apiSchema(), query, nil)
	if len(errs) != 1 || !strings.Contains(errs[0].Message, `Cannot query field "`+unknown+`"`) {
		t.Fatalf("want one unknown-field error for %s, got %v", unknown, errs)
	}
}
