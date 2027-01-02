package mauricereport

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestSurveyCountsUnanswered(t *testing.T) {
	c := SurveyCounts{Offered: 7, Bad: 1, Fine: 2, Good: 1, Dismissed: 1}
	assert.Equal(t, int64(2), c.Unanswered())
}

// The groups are summed per day, per model and per day and model; models
// sort by provider then model with the unknown model last.
func TestBuildSurveys(t *testing.T) {
	day1 := time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC)
	day2 := day1.AddDate(0, 0, 1)
	sonnet := &Model{Provider: providerAnthropic, Model: modelSonnet}
	qwen := &Model{Provider: providerOllama, Model: modelQwen}
	got := buildSurveys([]surveyRow{
		{day: day2, model: nil, rating: "", count: 1},
		{day: day2, model: qwen, rating: SurveyFine, count: 2},
		{day: day1, model: &Model{Provider: providerAnthropic, Model: modelSonnet}, rating: SurveyDismissed, count: 1},
		{day: day2, model: sonnet, rating: SurveyGood, count: 3},
		{day: day2, model: sonnet, rating: SurveyBad, count: 1},
	})
	assert.Equal(t, Surveys{
		Total: SurveyCounts{Offered: 8, Bad: 1, Fine: 2, Good: 3, Dismissed: 1},
		Days: []SurveyDay{
			{Day: day1, Counts: SurveyCounts{Offered: 1, Dismissed: 1}},
			{Day: day2, Counts: SurveyCounts{Offered: 7, Bad: 1, Fine: 2, Good: 3}},
		},
		Models: []SurveyModel{
			{Model: sonnet, Counts: SurveyCounts{Offered: 5, Bad: 1, Good: 3, Dismissed: 1}},
			{Model: qwen, Counts: SurveyCounts{Offered: 2, Fine: 2}},
			{Model: nil, Counts: SurveyCounts{Offered: 1}},
		},
		DayModels: []SurveyDayModel{
			{Day: day1, Model: sonnet, Counts: SurveyCounts{Offered: 1, Dismissed: 1}},
			{Day: day2, Model: sonnet, Counts: SurveyCounts{Offered: 4, Bad: 1, Good: 3}},
			{Day: day2, Model: qwen, Counts: SurveyCounts{Offered: 2, Fine: 2}},
			{Day: day2, Model: nil, Counts: SurveyCounts{Offered: 1}},
		},
	}, got)
	assert.Equal(t, Surveys{Days: []SurveyDay{}, Models: []SurveyModel{}, DayModels: []SurveyDayModel{}}, buildSurveys(nil))
}
