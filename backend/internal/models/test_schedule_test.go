package models

import (
	"testing"
	"time"
)

func TestNextScheduleOccurrenceDailyAcrossDST(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip(err)
	}
	start := time.Date(2027, 3, 13, 9, 0, 0, 0, loc)
	s := TestSchedule{Type: ScheduleDaily, StartAt: start, LocalTime: "09:00", TimeZone: loc.String()}
	next, err := NextScheduleOccurrence(s, start)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2027, 3, 14, 9, 0, 0, 0, loc)
	if next == nil || !next.Equal(want) {
		t.Fatalf("next=%v want %v", next, want)
	}
}

func TestNextScheduleOccurrenceMonthlyClampsDay(t *testing.T) {
	loc := time.UTC
	start := time.Date(2027, 1, 31, 9, 0, 0, 0, loc)
	s := TestSchedule{Type: ScheduleMonthly, StartAt: start, LocalTime: "09:00", TimeZone: "UTC"}
	next, err := NextScheduleOccurrence(s, start)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2027, 2, 28, 9, 0, 0, 0, loc)
	if next == nil || !next.Equal(want) {
		t.Fatalf("next=%v want %v", next, want)
	}
}

func TestNormalizeScheduleRejectsInvalidWeekdaysAndPastStart(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	_, err := NormalizeScheduleInput(TestScheduleInput{Type: ScheduleWeekly, StartAt: "2027-01-02T09:00", TimeZone: "UTC", Weekdays: []int{1, 1}}, "user", now)
	if err == nil {
		t.Fatal("expected duplicate weekdays to be rejected")
	}
	_, err = NormalizeScheduleInput(TestScheduleInput{Type: ScheduleOnce, StartAt: "2026-12-31T09:00", TimeZone: "UTC"}, "user", now)
	if err == nil {
		t.Fatal("expected past start to be rejected")
	}
}

func TestNormalizeScheduleMovesSpringDSTGapForward(t *testing.T) {
	now := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	s, err := NormalizeScheduleInput(TestScheduleInput{Type: ScheduleOnce, StartAt: "2027-03-14T02:30", TimeZone: "America/New_York"}, "user", now)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2027, 3, 14, 3, 0, 0, 0, func() *time.Location { l, _ := time.LoadLocation("America/New_York"); return l }())
	if !s.StartAt.Equal(want) {
		t.Fatalf("resolved start=%s want %s", s.StartAt, want)
	}
}
