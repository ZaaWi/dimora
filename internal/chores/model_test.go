package chores

import (
	"encoding/json"
	"testing"
	"time"
)

func TestNextDueMeasuresFromCompletionInDays(t *testing.T) {
	completed := time.Date(2026, 11, 22, 21, 30, 0, 0, time.UTC)
	for days, want := range map[int]time.Time{
		1:    time.Date(2026, 11, 23, 21, 30, 0, 0, time.UTC),
		7:    time.Date(2026, 11, 29, 21, 30, 0, 0, time.UTC),
		30:   time.Date(2026, 12, 22, 21, 30, 0, 0, time.UTC),
		3650: completed.Add(3650 * 24 * time.Hour),
	} {
		if got := NextDue(completed, days); !got.Equal(want) {
			t.Errorf("NextDue(%d days) = %s, want %s", days, got, want)
		}
	}
}

func TestResolveDueOnlyDefaultsIntervalChores(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	week, explicit := 7, now.Add(time.Hour)
	for _, test := range []struct {
		in   TaskInput
		want *time.Time
	}{
		{TaskInput{IntervalDays: &week}, ptr(now.AddDate(0, 0, 7))},
		{TaskInput{IntervalDays: &week, NextDueAt: &explicit}, &explicit},
		{TaskInput{}, nil},
	} {
		test.in.resolveDue(now)
		if (test.in.NextDueAt == nil) != (test.want == nil) || (test.want != nil && !test.in.NextDueAt.Equal(*test.want)) {
			t.Errorf("resolveDue(%+v) = %v, want %v", test.in, test.in.NextDueAt, test.want)
		}
	}
}

func ptr(t time.Time) *time.Time { return &t }

func TestQuantityAcceptsNumbersAndStrings(t *testing.T) {
	var in GroceryInput
	for body, want := range map[string]string{`{"name":"a","quantity":3}`: "3", `{"name":"a","quantity":"2 L"}`: "2 L", `{"name":"a"}`: "1"} {
		in = GroceryInput{}
		if err := json.Unmarshal([]byte(body), &in); err != nil || !in.validate() || string(in.Quantity) != want {
			t.Errorf("%s -> %q (%v), want %q", body, in.Quantity, err, want)
		}
	}
	if err := json.Unmarshal([]byte(`{"quantity":{"x":1}}`), &in); err == nil {
		t.Error("accepted an object quantity")
	}
}
