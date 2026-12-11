package mcpserver

import (
	"testing"

	"github.com/sperano/puckdb/internal/xgpublish"
	"github.com/stretchr/testify/require"
)

func TestXGShotMapToolPassesBoundedRequest(t *testing.T) {
	result, db := callNHLTool(t, xgShotMapToolName, map[string]any{"season": float64(testSeasonID), "game_id": float64(2025020001), "limit": float64(12)})
	require.False(t, result.IsError)
	require.Len(t, db.calls, 1)
	require.Equal(t, "xg shots read", db.calls[0].sql)
	require.Equal(t, []any{int32(testSeasonID), "regular_season", int64(2025020001), int64(0), int32(12)}, db.calls[0].args)
}

func TestXGToolsRejectInvalidBoundsBeforeReading(t *testing.T) {
	result, db := callNHLTool(t, xgShotMapToolName, map[string]any{"season": float64(testSeasonID), "limit": float64(xgpublish.MaxReadShots + 1)})
	require.True(t, result.IsError)
	require.Empty(t, db.calls)
	result, db = callNHLTool(t, xgQualityToolName, map[string]any{"season": float64(testSeasonID), "game_type": "all"})
	require.True(t, result.IsError)
	require.Empty(t, db.calls)
}
