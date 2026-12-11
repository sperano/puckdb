package cmd

import (
	"math"
	"testing"

	"github.com/sperano/puckdb/internal/config"
	"github.com/stretchr/testify/assert"
)

func TestWinProbRequestValidation(t *testing.T) {
	valid := winProbRequest{first: 2020, firstHoldout: 2022, lastHoldout: 2024, gameType: "regular_season", ridge: config.DefaultWinProbRidge}
	assert.NoError(t, valid.validateEval())
	valid.target = 2022
	assert.NoError(t, valid.validatePublish())

	tests := []winProbRequest{
		{first: 0, firstHoldout: 2022, lastHoldout: 2022, gameType: "regular_season", ridge: 1},
		{first: 2020, firstHoldout: 2021, lastHoldout: 2021, gameType: "regular_season", ridge: 1},
		{first: 2020, firstHoldout: 2022, lastHoldout: 2021, gameType: "regular_season", ridge: 1},
		{first: 2020, firstHoldout: 2022, lastHoldout: 2022, gameType: "preseason", ridge: 1},
		{first: 2020, firstHoldout: 2022, lastHoldout: 2022, gameType: "playoffs", ridge: math.NaN()},
	}
	for _, request := range tests {
		assert.Error(t, request.validateEval())
	}
}
