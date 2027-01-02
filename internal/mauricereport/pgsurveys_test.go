package mauricereport

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/fixtures/mauricefixtures"
)

// surveyWorld is the fixture of the survey report tests, on instanceFull
// unless named:
//
//   - eric: conv A, a turn with a qwen then a sonnet round (the answer is
//     sonnet's), offered at t0 and rated good a day later, and a turn
//     offered none; conv B, a sonnet turn offered the day before t0,
//     dismissed; conv C, a turn with no LLM call, offered at t0+1h,
//     unanswered; conv D (deleted), a sonnet turn offered at t0, rated bad.
//   - bob: conv E, a qwen turn offered at t0+2h, rated fine.
//   - eric on instanceCrapettes: a sonnet turn offered at t0, rated good,
//     never counted on instanceFull.
type surveyWorld struct {
	eric, bob, publicEric string
}

// surveyTurn seeds a succeeded turn of a new conversation of user with one
// round per model (in order, a second apart) and returns the conversation
// and turn IDs.
func surveyTurn(seed *mauricefixtures.Seeder, user string, deleted bool, models ...string) (conv, turn string) {
	c := mauricefixtures.Conversation{UserID: user, CreatedAt: t0}
	if deleted {
		at := t0.Add(time.Hour)
		c.DeletedAt = &at
	}
	conv = seed.Conversation(c)
	turn = seed.Turn(mauricefixtures.Turn{ConversationID: conv, UserID: user, Status: mauricefixtures.StatusSucceeded, StartedAt: t0})
	for i, model := range models {
		provider := providerAnthropic
		if model == modelQwen {
			provider = providerOllama
		}
		seed.Call(mauricefixtures.Call{ConversationID: conv, TurnID: turn, Round: i, Provider: provider, Model: model,
			StartedAt: t0.Add(time.Duration(i) * time.Second)})
	}
	return conv, turn
}

func seedSurveyWorld(seed *mauricefixtures.Seeder) surveyWorld {
	w := surveyWorld{
		eric:       seed.User(mauricefixtures.User{Instance: instanceFull, Username: "eric", FirstSeenAt: t0}),
		bob:        seed.User(mauricefixtures.User{Instance: instanceFull, Username: "bob", FirstSeenAt: t0}),
		publicEric: seed.User(mauricefixtures.User{Instance: instanceCrapettes, Username: "eric", FirstSeenAt: t0}),
	}
	convA, turn := surveyTurn(seed, w.eric, false, modelQwen, modelSonnet)
	seed.Survey(mauricefixtures.Survey{TurnID: turn, OfferedAt: t0, Rating: string(SurveyGood), AnsweredAt: t0.Add(24 * time.Hour)})
	seed.Turn(mauricefixtures.Turn{ConversationID: convA, UserID: w.eric, Number: 1, Status: mauricefixtures.StatusSucceeded, StartedAt: t0})
	_, turn = surveyTurn(seed, w.eric, false, modelSonnet)
	seed.Survey(mauricefixtures.Survey{TurnID: turn, OfferedAt: bobTurnStart, Rating: string(SurveyDismissed), AnsweredAt: t0})
	_, turn = surveyTurn(seed, w.eric, false)
	seed.Survey(mauricefixtures.Survey{TurnID: turn, OfferedAt: t0.Add(time.Hour)})
	_, turn = surveyTurn(seed, w.eric, true, modelSonnet)
	seed.Survey(mauricefixtures.Survey{TurnID: turn, OfferedAt: t0, Rating: string(SurveyBad), AnsweredAt: t0})
	_, turn = surveyTurn(seed, w.bob, false, modelQwen)
	seed.Survey(mauricefixtures.Survey{TurnID: turn, OfferedAt: t0.Add(2 * time.Hour), Rating: string(SurveyFine), AnsweredAt: t0})
	_, turn = surveyTurn(seed, w.publicEric, false, modelSonnet)
	seed.Survey(mauricefixtures.Survey{TurnID: turn, OfferedAt: t0, Rating: string(SurveyGood), AnsweredAt: t0})
	return w
}

func TestSurveysCountPerDayAndModel(t *testing.T) {
	store, seed := openStore(t)
	seedSurveyWorld(seed)
	day0 := time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC)
	day1 := day0.AddDate(0, 0, 1)
	sonnet := &Model{Provider: providerAnthropic, Model: modelSonnet}
	qwen := &Model{Provider: providerOllama, Model: modelQwen}

	got, err := store.Surveys(context.Background(), SurveyFilter{Instance: instanceFull})
	require.NoError(t, err)
	assert.Equal(t, Surveys{
		Total: SurveyCounts{Offered: 4, Fine: 1, Good: 1, Dismissed: 1},
		Days: []SurveyDay{
			{Day: day0, Counts: SurveyCounts{Offered: 1, Dismissed: 1}},
			{Day: day1, Counts: SurveyCounts{Offered: 3, Fine: 1, Good: 1}},
		},
		Models: []SurveyModel{
			{Model: sonnet, Counts: SurveyCounts{Offered: 2, Good: 1, Dismissed: 1}},
			{Model: qwen, Counts: SurveyCounts{Offered: 1, Fine: 1}},
			{Model: nil, Counts: SurveyCounts{Offered: 1}},
		},
		DayModels: []SurveyDayModel{
			{Day: day0, Model: sonnet, Counts: SurveyCounts{Offered: 1, Dismissed: 1}},
			{Day: day1, Model: sonnet, Counts: SurveyCounts{Offered: 1, Good: 1}},
			{Day: day1, Model: qwen, Counts: SurveyCounts{Offered: 1, Fine: 1}},
			{Day: day1, Model: nil, Counts: SurveyCounts{Offered: 1}},
		},
	}, got)
	assert.Equal(t, int64(1), got.Total.Unanswered())
}

func TestSurveysFilters(t *testing.T) {
	store, seed := openStore(t)
	w := seedSurveyWorld(seed)
	ctx := context.Background()
	total := func(f SurveyFilter) SurveyCounts {
		t.Helper()
		f.Instance = instanceFull
		got, err := store.Surveys(ctx, f)
		require.NoError(t, err)
		return got.Total
	}
	assert.Equal(t, SurveyCounts{Offered: 5, Bad: 1, Fine: 1, Good: 1, Dismissed: 1}, total(SurveyFilter{IncludeDeleted: true}))
	assert.Equal(t, SurveyCounts{Offered: 1, Fine: 1}, total(SurveyFilter{UserID: w.bob}))
	assert.Equal(t, SurveyCounts{Offered: 3, Fine: 1, Good: 1}, total(SurveyFilter{From: "2026-11-10", To: "2026-11-10"}),
		"the day of the offer, not of the answer, selects it")
	assert.Equal(t, SurveyCounts{Offered: 1, Dismissed: 1}, total(SurveyFilter{To: "2026-11-09"}))

	got, err := store.Surveys(ctx, SurveyFilter{Instance: instanceCrapettes})
	require.NoError(t, err)
	assert.Equal(t, SurveyCounts{Offered: 1, Good: 1}, got.Total)

	_, err = store.Surveys(ctx, SurveyFilter{Instance: instanceFull, UserID: w.publicEric})
	require.ErrorIs(t, err, ErrUserNotInInstance)
	_, err = store.Surveys(ctx, SurveyFilter{Instance: instanceFull, From: "2026-11-31"})
	require.ErrorIs(t, err, ErrInvalidArgument)
	_, err = store.Surveys(ctx, SurveyFilter{})
	require.ErrorIs(t, err, ErrInvalidArgument)
}
