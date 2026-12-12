package config

import (
	"runtime"

	"github.com/rs/zerolog/log"
)

var (
	BuildNumber = BuildNumberNotAvailable
)

// TryItURL points to the wiki page listing, for every shipped feature, the
// commands to set it up and try it.
const TryItURL = "https://github.com/sperano/wiki/blob/main/puckdb/try-it.md"

func LogIntro() {
	log.Info().Int("cpus", runtime.NumCPU()).Str("build", BuildNumber).Msgf("PuckDB")
	log.Info().Msgf("See what's shipped and how to try it: %s", TryItURL)
}
