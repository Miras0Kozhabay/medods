package task

import (
	"testing"
	"time"

	taskdomain "example.com/taskservice/internal/domain/task"
)

func TestNormalizeSpecificDates_SupportsDateAndRFC3339(t *testing.T) {
	t.Parallel()

	location := time.FixedZone("UTC+02", 2*60*60)
	dates, err := normalizeSpecificDates([]string{
		"2026-04-10",
		"2026-04-11T01:30:00Z",
	}, location)
	if err != nil {
		t.Fatalf("normalizeSpecificDates returned error: %v", err)
	}

	if len(dates) != 2 {
		t.Fatalf("expected 2 dates, got %d", len(dates))
	}

	if got := dates[0].Format(time.DateOnly); got != "2026-04-10" {
		t.Fatalf("unexpected first date: %s", got)
	}

	if got := dates[1].Format(time.DateOnly); got != "2026-04-11" {
		t.Fatalf("unexpected second date: %s", got)
	}
}

func TestNormalizeSpecificDates_DeduplicatesAcrossFormats(t *testing.T) {
	t.Parallel()

	location := time.UTC
	_, err := normalizeSpecificDates([]string{
		"2026-04-10",
		"2026-04-10T12:00:00Z",
	}, location)
	if err == nil {
		t.Fatal("expected duplicate specific_dates error, got nil")
	}
}

func TestGenerateOccurrences_MonthlySkipsInvalidDays(t *testing.T) {
	t.Parallel()

	dayOfMonth := 30
	template := taskdomain.Task{
		ID:          1,
		Title:       "Monthly check",
		ScheduledAt: time.Date(2026, time.January, 30, 9, 0, 0, 0, time.UTC),
		Recurrence: &taskdomain.Recurrence{
			Type:       taskdomain.RecurrenceTypeMonthly,
			DayOfMonth: &dayOfMonth,
			Timezone:   "UTC",
		},
	}

	from := time.Date(2026, time.February, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, time.March, 31, 23, 59, 59, 0, time.UTC)

	occurrences, err := generateOccurrences(template, from, to)
	if err != nil {
		t.Fatalf("generateOccurrences returned error: %v", err)
	}

	if len(occurrences) != 1 {
		t.Fatalf("expected 1 occurrence, got %d", len(occurrences))
	}

	if got := occurrences[0].Format(time.RFC3339); got != "2026-03-30T09:00:00Z" {
		t.Fatalf("unexpected occurrence: %s", got)
	}
}

func TestGenerateOccurrences_DailyUsesIntervalFromTemplateDate(t *testing.T) {
	t.Parallel()

	intervalDays := 2
	template := taskdomain.Task{
		ID:          2,
		Title:       "Rounds",
		ScheduledAt: time.Date(2026, time.April, 10, 8, 0, 0, 0, time.UTC),
		Recurrence: &taskdomain.Recurrence{
			Type:         taskdomain.RecurrenceTypeDaily,
			IntervalDays: &intervalDays,
			Timezone:     "UTC",
		},
	}

	from := time.Date(2026, time.April, 11, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, time.April, 16, 23, 59, 59, 0, time.UTC)

	occurrences, err := generateOccurrences(template, from, to)
	if err != nil {
		t.Fatalf("generateOccurrences returned error: %v", err)
	}

	if len(occurrences) != 3 {
		t.Fatalf("expected 3 occurrences, got %d", len(occurrences))
	}

	want := []string{
		"2026-04-12T08:00:00Z",
		"2026-04-14T08:00:00Z",
		"2026-04-16T08:00:00Z",
	}

	for i, occurrence := range occurrences {
		if got := occurrence.Format(time.RFC3339); got != want[i] {
			t.Fatalf("unexpected occurrence %d: got %s want %s", i, got, want[i])
		}
	}
}

func TestDaysBetweenLocalDates_IgnoresDSTDurationDifferences(t *testing.T) {
	t.Parallel()

	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation returned error: %v", err)
	}

	start := time.Date(2026, time.March, 7, 0, 0, 0, 0, location)
	end := time.Date(2026, time.March, 9, 0, 0, 0, 0, location)

	if got := daysBetweenLocalDates(start, end); got != 2 {
		t.Fatalf("unexpected day diff: got %d want %d", got, 2)
	}
}

func TestGenerateOccurrences_OddDays(t *testing.T) {
	t.Parallel()

	template := taskdomain.Task{
		ID:          3,
		Title:       "Odd day check",
		ScheduledAt: time.Date(2026, time.April, 1, 6, 30, 0, 0, time.UTC),
		Recurrence: &taskdomain.Recurrence{
			Type:     taskdomain.RecurrenceTypeOddDays,
			Timezone: "UTC",
		},
	}

	from := time.Date(2026, time.April, 2, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, time.April, 6, 23, 59, 59, 0, time.UTC)

	occurrences, err := generateOccurrences(template, from, to)
	if err != nil {
		t.Fatalf("generateOccurrences returned error: %v", err)
	}

	want := []string{
		"2026-04-03T06:30:00Z",
		"2026-04-05T06:30:00Z",
	}

	if len(occurrences) != len(want) {
		t.Fatalf("expected %d occurrences, got %d", len(want), len(occurrences))
	}

	for i, occurrence := range occurrences {
		if got := occurrence.Format(time.RFC3339); got != want[i] {
			t.Fatalf("unexpected occurrence %d: got %s want %s", i, got, want[i])
		}
	}
}

func TestGenerateOccurrences_SpecificDatesRespectsTimezoneBoundary(t *testing.T) {
	t.Parallel()

	location, err := time.LoadLocation("Asia/Almaty")
	if err != nil {
		t.Fatalf("LoadLocation returned error: %v", err)
	}

	template := taskdomain.Task{
		ID:          4,
		Title:       "Boundary task",
		ScheduledAt: time.Date(2026, time.April, 10, 0, 30, 0, 0, location).UTC(),
		Recurrence: &taskdomain.Recurrence{
			Type:          taskdomain.RecurrenceTypeSpecificDates,
			SpecificDates: []time.Time{time.Date(2026, time.April, 11, 0, 0, 0, 0, time.UTC)},
			Timezone:      "Asia/Almaty",
		},
	}

	from := time.Date(2026, time.April, 10, 18, 0, 0, 0, time.UTC)
	to := time.Date(2026, time.April, 11, 23, 59, 59, 0, time.UTC)

	occurrences, err := generateOccurrences(template, from, to)
	if err != nil {
		t.Fatalf("generateOccurrences returned error: %v", err)
	}

	if len(occurrences) != 1 {
		t.Fatalf("expected 1 occurrence, got %d", len(occurrences))
	}

	want := time.Date(2026, time.April, 11, 0, 30, 0, 0, location).UTC().Format(time.RFC3339)
	if got := occurrences[0].Format(time.RFC3339); got != want {
		t.Fatalf("unexpected occurrence: got %s want %s", got, want)
	}
}

func TestGenerateOccurrences_RespectsEndDate(t *testing.T) {
	t.Parallel()

	intervalDays := 1
	endDate := time.Date(2026, time.April, 12, 0, 0, 0, 0, time.UTC)
	template := taskdomain.Task{
		ID:          5,
		Title:       "Daily limited",
		ScheduledAt: time.Date(2026, time.April, 10, 8, 0, 0, 0, time.UTC),
		Recurrence: &taskdomain.Recurrence{
			Type:         taskdomain.RecurrenceTypeDaily,
			IntervalDays: &intervalDays,
			Timezone:     "UTC",
			EndDate:      &endDate,
		},
	}

	from := time.Date(2026, time.April, 10, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, time.April, 15, 23, 59, 59, 0, time.UTC)

	occurrences, err := generateOccurrences(template, from, to)
	if err != nil {
		t.Fatalf("generateOccurrences returned error: %v", err)
	}

	want := []string{
		"2026-04-10T08:00:00Z",
		"2026-04-11T08:00:00Z",
		"2026-04-12T08:00:00Z",
	}

	if len(occurrences) != len(want) {
		t.Fatalf("expected %d occurrences, got %d", len(want), len(occurrences))
	}

	for i, occurrence := range occurrences {
		if got := occurrence.Format(time.RFC3339); got != want[i] {
			t.Fatalf("unexpected occurrence %d: got %s want %s", i, got, want[i])
		}
	}
}
