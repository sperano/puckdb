package mauricereport

import (
	"cmp"
	"slices"
	"time"
)

// SurveyRating is a stored maurice_survey_responses.rating.
type SurveyRating string

// The stored survey answers; a dismissal is an answer.
const (
	SurveyBad       SurveyRating = "bad"
	SurveyFine      SurveyRating = "fine"
	SurveyGood      SurveyRating = "good"
	SurveyDismissed SurveyRating = "dismissed"
)

// SurveyFilter selects the surveys offered on the turns of an instance's
// users. Instance is required; From and To are inclusive UTC days
// (YYYY-MM-DD) of the offer; UserID is one user of Instance (another
// instance's is ErrUserNotInInstance); IncludeDeleted also counts the
// surveys of conversations their owner deleted.
type SurveyFilter struct {
	Instance       string
	UserID         string
	From           string
	To             string
	IncludeDeleted bool
}

// SurveyCounts counts offered surveys by answer. An offer is counted under
// the UTC day it was made, whenever it was answered.
type SurveyCounts struct {
	Offered   int64
	Bad       int64
	Fine      int64
	Good      int64
	Dismissed int64
}

// Unanswered is the number of offers with no answer yet.
func (c SurveyCounts) Unanswered() int64 {
	return c.Offered - c.Bad - c.Fine - c.Good - c.Dismissed
}

// add counts n offers answered with rating (empty: unanswered).
func (c *SurveyCounts) add(rating SurveyRating, n int64) {
	c.Offered += n
	switch rating {
	case SurveyBad:
		c.Bad += n
	case SurveyFine:
		c.Fine += n
	case SurveyGood:
		c.Good += n
	case SurveyDismissed:
		c.Dismissed += n
	}
}

// SurveyDay is one UTC day's offers.
type SurveyDay struct {
	Day    time.Time
	Counts SurveyCounts
}

// SurveyModel is the offers on the answers of one model: the provider and
// model of the turn's last LLM call; nil when the turn recorded none.
type SurveyModel struct {
	Model  *Model
	Counts SurveyCounts
}

// SurveyDayModel is one UTC day's offers on one model's answers.
type SurveyDayModel struct {
	Day    time.Time
	Model  *Model
	Counts SurveyCounts
}

// Surveys is the survey report of a SurveyFilter: the totals, then the
// same offers per day (oldest first), per model (by provider then model,
// unknown last) and per day and model (by day, then model).
type Surveys struct {
	Total     SurveyCounts
	Days      []SurveyDay
	Models    []SurveyModel
	DayModels []SurveyDayModel
}

// surveyRow is one group of the survey query: offers of one day and model
// with one answer.
type surveyRow struct {
	day    time.Time
	model  *Model
	rating SurveyRating
	count  int64
}

// buildSurveys sums rows into the report.
func buildSurveys(rows []surveyRow) Surveys {
	out := Surveys{Days: []SurveyDay{}, Models: []SurveyModel{}, DayModels: []SurveyDayModel{}}
	for _, r := range rows {
		out.Total.add(r.rating, r.count)
		day := findOrAppend(&out.Days, func(d SurveyDay) bool { return d.Day.Equal(r.day) }, SurveyDay{Day: r.day})
		day.Counts.add(r.rating, r.count)
		model := findOrAppend(&out.Models, func(m SurveyModel) bool { return sameModel(m.Model, r.model) }, SurveyModel{Model: r.model})
		model.Counts.add(r.rating, r.count)
		both := findOrAppend(&out.DayModels, func(d SurveyDayModel) bool {
			return d.Day.Equal(r.day) && sameModel(d.Model, r.model)
		}, SurveyDayModel{Day: r.day, Model: r.model})
		both.Counts.add(r.rating, r.count)
	}
	slices.SortFunc(out.Days, func(a, b SurveyDay) int { return a.Day.Compare(b.Day) })
	slices.SortFunc(out.Models, func(a, b SurveyModel) int { return compareModels(a.Model, b.Model) })
	slices.SortFunc(out.DayModels, func(a, b SurveyDayModel) int {
		return cmp.Or(a.Day.Compare(b.Day), compareModels(a.Model, b.Model))
	})
	return out
}

// findOrAppend returns the element of *list matching match, appending zero
// when none does.
func findOrAppend[T any](list *[]T, match func(T) bool, zero T) *T {
	for i := range *list {
		if match((*list)[i]) {
			return &(*list)[i]
		}
	}
	*list = append(*list, zero)
	return &(*list)[len(*list)-1]
}

func sameModel(a, b *Model) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// compareModels orders by provider then model, unknown (nil) last.
func compareModels(a, b *Model) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	return cmp.Or(cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.Model, b.Model))
}
