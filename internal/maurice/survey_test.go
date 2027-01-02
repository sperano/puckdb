package maurice

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSurveyRating_Valid(t *testing.T) {
	for _, r := range []SurveyRating{SurveyBad, SurveyFine, SurveyGood, SurveyDismissed} {
		assert.True(t, r.Valid(), r)
	}
	for _, r := range []SurveyRating{"", "GOOD", "great", "good "} {
		assert.False(t, r.Valid(), r)
	}
}

// An unknown rating is refused before the store is asked (the service has
// none here).
func TestService_SubmitSurveyRefusesUnknownRating(t *testing.T) {
	err := (&service{}).SubmitSurvey(context.Background(), "user", "turn", "great")
	require.ErrorIs(t, err, ErrInvalidSurveyRating)
	assert.EqualError(t, err, `unknown survey rating "great"`)
}

func TestSurveyRefusal(t *testing.T) {
	assert.ErrorIs(t, surveyRefusal(false, false), ErrSurveyNotOffered)
	assert.ErrorIs(t, surveyRefusal(true, true), ErrSurveyAlreadyAnswered)
	assert.EqualError(t, surveyRefusal(true, false), "survey response not stored")
}
