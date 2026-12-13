package main

import (
	"context"
	"database/sql"

	"github.com/710leo/tokendot/internal/insight"
	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/store"
)

// insightStore lets the model analysis use the store without the two
// packages importing each other. The row types mirror each other field for
// field, so the conversions are plain copies.
type insightStore struct{ s *store.Store }

func (a insightStore) Setting(ctx context.Context, key string) (string, bool, error) {
	return a.s.Setting(ctx, key)
}

func (a insightStore) Reader() *sql.DB { return a.s.Reader() }

func (a insightStore) Review(ctx context.Context, sessionID string) (insight.ReviewRow, bool, error) {
	r, ok, err := a.s.Review(ctx, sessionID)
	return insight.ReviewRow(r), ok, err
}

func (a insightStore) SaveReview(ctx context.Context, r insight.ReviewRow) error {
	return a.s.SaveReview(ctx, store.ReviewRow(r))
}

func (a insightStore) Reports(ctx context.Context) ([]insight.ReportMeta, error) {
	rows, err := a.s.Reports(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]insight.ReportMeta, len(rows))
	for i, r := range rows {
		out[i] = insight.ReportMeta(r)
	}
	return out, nil
}

func (a insightStore) Report(ctx context.Context, id string) (insight.ReportRow, bool, error) {
	r, ok, err := a.s.Report(ctx, id)
	return insight.ReportRow{ReportMeta: insight.ReportMeta(r.ReportMeta), Body: r.Body}, ok, err
}

func (a insightStore) SaveReport(ctx context.Context, r insight.ReportRow) error {
	return a.s.SaveReport(ctx, store.ReportRow{ReportMeta: store.ReportMeta(r.ReportMeta), Body: r.Body})
}

func (a insightStore) RecordRequests(ctx context.Context, session model.Session, requests []model.Request) error {
	return a.s.RecordRequests(ctx, session, requests)
}

// insightAPI adapts the engine to what the HTTP layer expects: the same
// methods, with the report list in the store's type.
type insightAPI struct{ *insight.Engine }

func (a insightAPI) Reports(ctx context.Context) ([]store.ReportMeta, error) {
	rows, err := a.Engine.Reports(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]store.ReportMeta, len(rows))
	for i, r := range rows {
		out[i] = store.ReportMeta(r)
	}
	return out, nil
}

func (a insightStore) SetSetting(ctx context.Context, key, value string) error {
	return a.s.SetSetting(ctx, key, value)
}

func (a insightStore) InsightCounts(ctx context.Context) (int, int, error) {
	return a.s.InsightCounts(ctx)
}

func (a insightStore) DeleteInsightData(ctx context.Context) error {
	return a.s.DeleteInsightData(ctx)
}
