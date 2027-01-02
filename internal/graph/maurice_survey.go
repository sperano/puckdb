package graph

import (
	"context"
	"errors"

	"github.com/rs/zerolog/log"

	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/maurice"
)

// The extensions.code values of a refused mauriceSubmitSurvey.
const (
	ErrorCodeTurnNotFound          = "TURN_NOT_FOUND"
	ErrorCodeSurveyNotOffered      = "SURVEY_NOT_OFFERED"
	ErrorCodeSurveyAlreadyAnswered = "SURVEY_ALREADY_ANSWERED"
)

// surveyRatings maps the API's ratings to the stored ones, both ways.
var surveyRatings = map[model.MauriceSurveyRating]maurice.SurveyRating{
	model.MauriceSurveyRatingBad:       maurice.SurveyBad,
	model.MauriceSurveyRatingFine:      maurice.SurveyFine,
	model.MauriceSurveyRatingGood:      maurice.SurveyGood,
	model.MauriceSurveyRatingDismissed: maurice.SurveyDismissed,
}

// surveyErrorCodes are the survey refusals a client can act on, by code.
var surveyErrorCodes = []struct {
	err  error
	code string
}{
	{maurice.ErrTurnNotFound, ErrorCodeTurnNotFound},
	{maurice.ErrSurveyNotOffered, ErrorCodeSurveyNotOffered},
	{maurice.ErrSurveyAlreadyAnswered, ErrorCodeSurveyAlreadyAnswered},
	{maurice.ErrInvalidSurveyRating, ErrorCodeInvalidArgument},
}

func (r *Resolver) mauriceSubmitSurvey(ctx context.Context, turnID string, rating model.MauriceSurveyRating) (*model.MauriceTurn, error) {
	svc, userID, err := r.scopedMaurice(ctx)
	if err != nil {
		return nil, err
	}
	stored, ok := surveyRatings[rating]
	if !ok {
		// gqlgen validates the enum first; this guards a value added to the
		// schema without a mapping.
		stored = maurice.SurveyRating(rating)
	}
	if err := svc.SubmitSurvey(ctx, userID, turnID, stored); err != nil {
		return nil, clientSurveyError("mauriceSubmitSurvey", err)
	}
	turn, err := svc.GetTurn(ctx, userID, turnID)
	if err != nil {
		return nil, clientSurveyError("mauriceSubmitSurvey", err)
	}
	return mauriceTurnModel(turn), nil
}

// clientSurveyError gives a survey refusal its extensions.code and otherwise
// behaves as clientTurnError.
func clientSurveyError(op string, err error) error {
	for _, known := range surveyErrorCodes {
		if errors.Is(err, known.err) {
			return &gqlerror.Error{Message: err.Error(), Extensions: map[string]any{"code": known.code}}
		}
	}
	return clientTurnError(op, err)
}

// surveyRatingModel is the API's rating of a stored one; nil when unanswered,
// and for a value with no API rating (the table's CHECK allows none), which
// is logged.
func surveyRatingModel(rating maurice.SurveyRating) *model.MauriceSurveyRating {
	if rating == "" {
		return nil
	}
	for api, stored := range surveyRatings {
		if stored == rating {
			return &api
		}
	}
	log.Error().Str("rating", string(rating)).Msg("maurice survey rating has no API value")
	return nil
}
