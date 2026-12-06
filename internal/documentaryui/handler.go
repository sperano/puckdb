// Package documentaryui serves the authenticated fantasy season documentary.
package documentaryui

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"net/http"
	"strconv"

	"github.com/rs/zerolog/log"
	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/documentaryview"
	"github.com/sperano/puckdb/internal/httpx"
)

//go:embed web/index.html web/app.js web/style.css
var assets embed.FS

type Reader interface {
	Leagues(context.Context, string) ([]documentaryview.League, error)
	Story(context.Context, string, int32) (documentaryview.Story, error)
}

func Handler(prefix string) http.Handler {
	root, err := fs.Sub(assets, "web")
	if err != nil {
		panic(err)
	}
	return httpx.EmbeddedPage(root, prefix)
}

func LeaguesHandler(reader Reader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, err := appuser.Current(r.Context())
		if err != nil {
			writeError(w, http.StatusUnauthorized, err)
			return
		}
		leagues, err := reader.Leagues(r.Context(), user.ID)
		if err != nil {
			writeInternalError(w, "list documentary leagues", err)
			return
		}
		writeJSON(w, leagues)
	}
}

func StoryHandler(reader Reader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, err := appuser.Current(r.Context())
		if err != nil {
			writeError(w, http.StatusUnauthorized, err)
			return
		}
		value, err := strconv.ParseInt(r.URL.Query().Get("league"), 10, 32)
		if err != nil || value < 1 || value > math.MaxInt32 {
			writeError(w, http.StatusBadRequest, errors.New("league must be a positive 32-bit integer"))
			return
		}
		story, err := reader.Story(r.Context(), user.ID, int32(value))
		if errors.Is(err, documentaryview.ErrLeagueNotLinked) {
			writeError(w, http.StatusForbidden, err)
			return
		}
		if err != nil {
			writeInternalError(w, "load documentary story", err)
			return
		}
		writeJSON(w, story)
	}
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func writeInternalError(w http.ResponseWriter, operation string, err error) {
	log.Error().Err(err).Str("operation", operation).Msg("documentary request failed")
	writeError(w, http.StatusInternalServerError, errors.New("internal system error"))
}
