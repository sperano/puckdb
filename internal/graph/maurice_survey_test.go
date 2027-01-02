package graph

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/maurice"
)

// fakeSurveys records SubmitSurvey calls on top of fakeTurns and answers
// with submitErr.
type fakeSurveys struct {
	fakeTurns
	submits   []string
	submitErr error
}

func (f *fakeSurveys) SubmitSurvey(_ context.Context, userID, turnID string, rating maurice.SurveyRating) error {
	f.submits = append(f.submits, fmt.Sprintf("%s %s %s", userID, turnID, rating))
	return f.submitErr
}

func succeededTurn(rating maurice.SurveyRating) *maurice.Turn {
	return &maurice.Turn{ID: "t1", ConversationID: "c1", SurveyOffered: true, SurveyRating: rating,
		TurnReplay: maurice.TurnReplay{Status: maurice.TurnSucceeded, MessageID: "m1", Content: "answer"}}
}

// Each API rating is stored as its value, for the caller, and the answered
// turn comes back with it.
func TestMauriceSubmitSurvey_StoresTheCallersRating(t *testing.T) {
	for api, stored := range map[model.MauriceSurveyRating]maurice.SurveyRating{
		model.MauriceSurveyRatingBad:       maurice.SurveyBad,
		model.MauriceSurveyRatingFine:      maurice.SurveyFine,
		model.MauriceSurveyRatingGood:      maurice.SurveyGood,
		model.MauriceSurveyRatingDismissed: maurice.SurveyDismissed,
	} {
		svc := &fakeSurveys{fakeTurns: fakeTurns{turn: succeededTurn(stored)}}
		got, err := (&Resolver{MauriceService: svc}).mauriceSubmitSurvey(userContext(), "t1", api)
		require.NoError(t, err, api)
		assert.Equal(t, []string{"user-1 t1 " + string(stored)}, svc.submits, api)
		assert.Equal(t, "user-1", svc.getUser)
		require.NotNil(t, got.SurveyRating, api)
		assert.Equal(t, api, *got.SurveyRating)
		assert.True(t, got.SurveyOffered)
	}
}

func TestMauriceSubmitSurvey_Refusals(t *testing.T) {
	for cause, code := range map[error]string{
		maurice.ErrTurnNotFound:          ErrorCodeTurnNotFound,
		maurice.ErrSurveyNotOffered:      ErrorCodeSurveyNotOffered,
		maurice.ErrSurveyAlreadyAnswered: ErrorCodeSurveyAlreadyAnswered,
		maurice.ErrInvalidSurveyRating:   ErrorCodeInvalidArgument,
	} {
		svc := &fakeSurveys{submitErr: fmt.Errorf("submit: %w", cause)}
		_, err := (&Resolver{MauriceService: svc}).mauriceSubmitSurvey(userContext(), "t1", model.MauriceSurveyRatingGood)
		var gqlErr *gqlerror.Error
		require.ErrorAs(t, err, &gqlErr, cause.Error())
		assert.Equal(t, code, gqlErr.Extensions["code"], cause.Error())
		assert.Equal(t, "submit: "+cause.Error(), gqlErr.Message)
	}

	svc := &fakeSurveys{submitErr: errors.New("pq: relation maurice_survey_responses does not exist")}
	_, err := (&Resolver{MauriceService: svc}).mauriceSubmitSurvey(userContext(), "t1", model.MauriceSurveyRatingGood)
	require.Equal(t, errMauriceInternal, err, "a storage fault keeps its text out of the answer")

	_, err = (&Resolver{MauriceService: svc}).mauriceSubmitSurvey(context.Background(), "t1", model.MauriceSurveyRatingGood)
	require.ErrorIs(t, err, appuser.ErrUnauthenticated)
	_, err = (&Resolver{}).mauriceSubmitSurvey(userContext(), "t1", model.MauriceSurveyRatingGood)
	require.ErrorIs(t, err, errMauriceNotConfigured)
}

// A turn reports whether it was offered a survey and its answer, null while
// unanswered.
func TestMauriceTurnModel_Survey(t *testing.T) {
	got := mauriceTurnModel(succeededTurn(""))
	assert.True(t, got.SurveyOffered)
	assert.Nil(t, got.SurveyRating)

	got = mauriceTurnModel(succeededTurn(maurice.SurveyFine))
	require.NotNil(t, got.SurveyRating)
	assert.Equal(t, model.MauriceSurveyRatingFine, *got.SurveyRating)

	assert.Nil(t, surveyRatingModel("great"), "a value with no API rating")
}

// A member instance serves the mutation; a rating outside the enum fails
// validation before the service is asked.
func TestRootFieldAllowlist_ServesSurveyAnswers(t *testing.T) {
	svc := &fakeSurveys{fakeTurns: fakeTurns{turn: succeededTurn(maurice.SurveyGood)}}
	server := memberServerWith(t, &countingStore{}, &Resolver{MauriceService: svc})

	resp := postGraphQL(t, server, memberCaller,
		`mutation { mauriceSubmitSurvey(turnId: "t1", rating: GOOD) { id surveyOffered surveyRating } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"mauriceSubmitSurvey":{"id":"t1","surveyOffered":true,"surveyRating":"GOOD"}}`, string(resp.Data))

	resp = postGraphQL(t, server, memberCaller,
		`mutation { mauriceSubmitSurvey(turnId: "t1", rating: GREAT) { id } }`, nil)
	require.Len(t, resp.Errors, 1)
	assert.Equal(t, "GRAPHQL_VALIDATION_FAILED", resp.Errors[0].Extensions["code"])
	assert.Equal(t, []string{"user-1 t1 good"}, svc.submits, "the invalid rating reached no service")
}
