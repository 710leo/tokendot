package agy

import (
	"reflect"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

func TestParseLimits(t *testing.T) {
	now := time.Date(2026, 12, 1, 17, 0, 0, 0, time.UTC)
	b := []byte(`{"status":"SUCCESS","num_turns":0,"command":{"data":{"groups":[
		{"buckets":[
			{"id":"gemini-weekly","remaining_fraction":0.75,"reset_time":"2026-12-04T07:30:00.125Z"},
			{"id":"gemini-5h","remaining_fraction":0,"reset_time":"1970-01-01T00:00:00Z"}
		]},
		{"buckets":[
			{"id":"3p-weekly","remaining_fraction":0.5,"reset_time":"2026-12-04T07:30:00Z"},
			{"id":"gemini-weekly","remaining_fraction":0.1}
		]}
	]}}}`)
	got, err := parseLimits(b, now)
	want := []model.RateLimit{
		{Agent: model.AgentAgy, Name: "gemini-weekly", TS: now.UnixMilli(), WindowMinutes: 10080,
			UsedPercent: 25, ResetsAt: time.Date(2026, 12, 4, 7, 30, 0, 125_000_000, time.UTC).UnixMilli()},
		{Agent: model.AgentAgy, Name: "gemini-5h", TS: now.UnixMilli(), WindowMinutes: 300, UsedPercent: 100},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, %v; want %#v", got, err, want)
	}
}

func TestParseLimitsRejectsMissingReadings(t *testing.T) {
	for _, payload := range []string{
		`{"status":"ERROR","response":"login required"}`,
		`{"status":"SUCCESS","num_turns":1}`,
		`{"status":"SUCCESS","command":{"data":{"groups":[{"buckets":[
			{"id":"gemini-weekly","remaining_fraction":1,"disabled":true},
			{"id":"gemini-5h","remaining_fraction":-1}
		]}]}}}`,
		`{"status":"SUCCESS","command":{"data":{"groups":[{"buckets":[
			{"id":"gemini-weekly","reset_time":"2026-12-03T00:00:00Z"}
		]}]}}}`,
	} {
		if limits, err := parseLimits([]byte(payload), time.Now()); err == nil || len(limits) != 0 {
			t.Fatalf("got %#v, %v for %s", limits, err, payload)
		}
	}
}
