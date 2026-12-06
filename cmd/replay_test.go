package cmd

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/sperano/puckdb/internal/replay"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseGameID(t *testing.T) {
	t.Parallel()

	id, err := parseGameID("2024020033")
	require.NoError(t, err)
	assert.Equal(t, int64(2024020033), id)
	for _, bad := range []string{"", "0", "-5", "12x", "9223372036854775808"} {
		_, err := parseGameID(bad)
		assert.EqualError(t, err, `game id "`+bad+`": want a positive integer`)
	}
}

func TestWriteTimelineEncodesTheTimeline(t *testing.T) {
	t.Parallel()

	tl, err := replay.Build(replay.Input{Game: replay.Game{ID: 7, State: "OFF", LastPeriod: 1, HomeTeamID: 1, AwayTeamID: 2}})
	require.NoError(t, err)
	var buf bytes.Buffer
	require.NoError(t, writeTimeline(&buf, tl))

	var got struct {
		Game struct {
			ID int64 `json:"id"`
		} `json:"game"`
		Duration int32 `json:"duration"`
		Gaps     []struct {
			Kind string `json:"kind"`
		} `json:"gaps"`
	}
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, int64(7), got.Game.ID)
	assert.Equal(t, int32(1200), got.Duration)
	require.Len(t, got.Gaps, 2)
	assert.Equal(t, []string{"no_shift_chart", "no_play_by_play"}, []string{got.Gaps[0].Kind, got.Gaps[1].Kind})
}
