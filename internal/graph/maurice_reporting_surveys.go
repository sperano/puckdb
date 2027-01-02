package graph

import (
	"context"
	"time"

	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/mauricereport"
)

func (r *Resolver) mauriceReportingSurveys(ctx context.Context, filter model.MauriceReportingSurveyFilter) (*model.MauriceReportingSurveys, error) {
	if r.MauriceReporting == nil {
		return nil, errMauriceReportingNotConfigured
	}
	result, err := r.MauriceReporting.Surveys(ctx, mauricereport.SurveyFilter{
		Instance: filter.Instance, UserID: derefString(filter.UserID),
		From: derefString(filter.From), To: derefString(filter.To), IncludeDeleted: derefBool(filter.IncludeDeleted),
	})
	if err != nil {
		return nil, clientReportingError("mauriceReportingSurveys", err)
	}
	out := &model.MauriceReportingSurveys{
		Total:     reportingSurveyCounts(result.Total),
		Days:      make([]*model.MauriceReportingSurveyDay, len(result.Days)),
		Models:    make([]*model.MauriceReportingSurveyModel, len(result.Models)),
		DayModels: make([]*model.MauriceReportingSurveyDayModel, len(result.DayModels)),
	}
	for i, d := range result.Days {
		out.Days[i] = &model.MauriceReportingSurveyDay{Day: reportingDay(d.Day), Counts: reportingSurveyCounts(d.Counts)}
	}
	for i, m := range result.Models {
		provider, name := reportingModelNames(m.Model)
		out.Models[i] = &model.MauriceReportingSurveyModel{Provider: provider, Model: name, Counts: reportingSurveyCounts(m.Counts)}
	}
	for i, d := range result.DayModels {
		provider, name := reportingModelNames(d.Model)
		out.DayModels[i] = &model.MauriceReportingSurveyDayModel{
			Day: reportingDay(d.Day), Provider: provider, Model: name, Counts: reportingSurveyCounts(d.Counts),
		}
	}
	return out, nil
}

func reportingSurveyCounts(c mauricereport.SurveyCounts) *model.MauriceReportingSurveyCounts {
	return &model.MauriceReportingSurveyCounts{
		Offered: c.Offered, Bad: c.Bad, Fine: c.Fine, Good: c.Good, Dismissed: c.Dismissed, Unanswered: c.Unanswered(),
	}
}

// reportingDay is a UTC day as YYYY-MM-DD.
func reportingDay(day time.Time) string { return day.UTC().Format(time.DateOnly) }

// reportingModelNames splits an optional model; nil gives two nulls.
func reportingModelNames(m *mauricereport.Model) (provider, name *string) {
	if m == nil {
		return nil, nil
	}
	return &m.Provider, &m.Model
}
