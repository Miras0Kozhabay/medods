package task

import (
	"fmt"
	"time"

	taskdomain "example.com/taskservice/internal/domain/task"
)

const generationHorizon = 14 * 24 * time.Hour

func generateOccurrences(template taskdomain.Task, fromUTC, toUTC time.Time) ([]time.Time, error) {
	if template.Recurrence == nil {
		return nil, nil
	}

	location, err := time.LoadLocation(template.Recurrence.Timezone)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid recurrence timezone", ErrInvalidInput)
	}

	fromLocal := normalizeToTimezone(fromUTC, location)
	toLocal := normalizeToTimezone(toUTC, location)
	templateLocal := normalizeToTimezone(template.ScheduledAt, location)
	if template.Recurrence.EndDate != nil {
		endDateLocal := time.Date(
			template.Recurrence.EndDate.Year(),
			template.Recurrence.EndDate.Month(),
			template.Recurrence.EndDate.Day(),
			0, 0, 0, 0,
			location,
		)
		endOfDayLocal := time.Date(endDateLocal.Year(), endDateLocal.Month(), endDateLocal.Day(), 23, 59, 59, int(time.Second-time.Nanosecond), location)
		if toLocal.After(endOfDayLocal) {
			toLocal = endOfDayLocal
		}
		if fromLocal.After(toLocal) {
			return nil, nil
		}
	}

	switch template.Recurrence.Type {
	case taskdomain.RecurrenceTypeDaily:
		return generateDailyOccurrences(template, templateLocal, fromLocal, toLocal), nil
	case taskdomain.RecurrenceTypeMonthly:
		return generateMonthlyOccurrences(template, templateLocal, fromLocal, toLocal), nil
	case taskdomain.RecurrenceTypeSpecificDates:
		return generateSpecificDateOccurrences(template, templateLocal, fromLocal, toLocal, location), nil
	case taskdomain.RecurrenceTypeOddDays, taskdomain.RecurrenceTypeEvenDays:
		return generateParityOccurrences(template, templateLocal, fromLocal, toLocal), nil
	default:
		return nil, fmt.Errorf("%w: unsupported recurrence type", ErrInvalidInput)
	}
}

func normalizeToTimezone(ts time.Time, location *time.Location) time.Time {
	return ts.In(location)
}

func mergeDateWithTime(date time.Time, timeOfDay time.Time, location *time.Location) time.Time {
	local := time.Date(
		date.Year(),
		date.Month(),
		date.Day(),
		timeOfDay.Hour(),
		timeOfDay.Minute(),
		timeOfDay.Second(),
		timeOfDay.Nanosecond(),
		location,
	)

	return local.UTC()
}

func shouldGenerate(date time.Time, recurrence *taskdomain.Recurrence) bool {
	if recurrence == nil {
		return false
	}

	switch recurrence.Type {
	case taskdomain.RecurrenceTypeOddDays:
		return date.Day()%2 == 1
	case taskdomain.RecurrenceTypeEvenDays:
		return date.Day()%2 == 0
	default:
		return true
	}
}

func generateDailyOccurrences(template taskdomain.Task, templateLocal, fromLocal, toLocal time.Time) []time.Time {
	if template.Recurrence == nil || template.Recurrence.IntervalDays == nil {
		return nil
	}

	interval := *template.Recurrence.IntervalDays
	current := startOfDay(templateLocal)
	fromDay := startOfDay(fromLocal)
	if current.Before(fromDay) {
		daysDiff := daysBetweenLocalDates(current, fromDay)
		steps := daysDiff / interval
		current = current.AddDate(0, 0, steps*interval)
		for current.Before(fromDay) {
			current = current.AddDate(0, 0, interval)
		}
	}

	occurrences := make([]time.Time, 0)
	for !current.After(toLocal) {
		occurrence := mergeDateWithTime(current, templateLocal, current.Location())
		if !occurrence.Before(fromUTCEquivalent(fromLocal)) && !occurrence.After(toUTCEquivalent(toLocal)) {
			occurrences = append(occurrences, occurrence)
		}

		current = current.AddDate(0, 0, interval)
	}

	return occurrences
}

func generateMonthlyOccurrences(template taskdomain.Task, templateLocal, fromLocal, toLocal time.Time) []time.Time {
	if template.Recurrence == nil || template.Recurrence.DayOfMonth == nil {
		return nil
	}

	occurrences := make([]time.Time, 0)
	current := time.Date(fromLocal.Year(), fromLocal.Month(), 1, 0, 0, 0, 0, fromLocal.Location())
	limit := time.Date(toLocal.Year(), toLocal.Month(), 1, 0, 0, 0, 0, toLocal.Location())

	for !current.After(limit) {
		candidateDate, ok := monthlyDate(current.Year(), current.Month(), *template.Recurrence.DayOfMonth, current.Location())
		if ok {
			occurrence := mergeDateWithTime(candidateDate, templateLocal, current.Location())
			if !occurrence.Before(template.ScheduledAt.UTC()) && !occurrence.Before(fromUTCEquivalent(fromLocal)) && !occurrence.After(toUTCEquivalent(toLocal)) {
				occurrences = append(occurrences, occurrence)
			}
		}

		current = current.AddDate(0, 1, 0)
	}

	return occurrences
}

func generateSpecificDateOccurrences(template taskdomain.Task, templateLocal, fromLocal, toLocal time.Time, location *time.Location) []time.Time {
	if template.Recurrence == nil {
		return nil
	}

	occurrences := make([]time.Time, 0, len(template.Recurrence.SpecificDates))
	for _, date := range template.Recurrence.SpecificDates {
		localDate := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, location)
		occurrence := mergeDateWithTime(localDate, templateLocal, location)
		if occurrence.Before(template.ScheduledAt.UTC()) || occurrence.Before(fromUTCEquivalent(fromLocal)) || occurrence.After(toUTCEquivalent(toLocal)) {
			continue
		}

		occurrences = append(occurrences, occurrence)
	}

	return occurrences
}

func generateParityOccurrences(template taskdomain.Task, templateLocal, fromLocal, toLocal time.Time) []time.Time {
	if template.Recurrence == nil {
		return nil
	}

	occurrences := make([]time.Time, 0)
	for current := startOfDay(fromLocal); !current.After(toLocal); current = current.AddDate(0, 0, 1) {
		if !shouldGenerate(current, template.Recurrence) {
			continue
		}

		occurrence := mergeDateWithTime(current, templateLocal, current.Location())
		if occurrence.Before(template.ScheduledAt.UTC()) || occurrence.Before(fromUTCEquivalent(fromLocal)) || occurrence.After(toUTCEquivalent(toLocal)) {
			continue
		}

		occurrences = append(occurrences, occurrence)
	}

	return occurrences
}

func monthlyDate(year int, month time.Month, day int, location *time.Location) (time.Time, bool) {
	candidate := time.Date(year, month, day, 0, 0, 0, 0, location)
	if candidate.Month() != month || candidate.Day() != day {
		return time.Time{}, false
	}

	return candidate, true
}

func startOfDay(ts time.Time) time.Time {
	return time.Date(ts.Year(), ts.Month(), ts.Day(), 0, 0, 0, 0, ts.Location())
}

func fromUTCEquivalent(ts time.Time) time.Time {
	return ts.UTC()
}

func toUTCEquivalent(ts time.Time) time.Time {
	return ts.UTC()
}

func daysBetweenLocalDates(start, end time.Time) int {
	return civilDays(end.Year(), end.Month(), end.Day()) - civilDays(start.Year(), start.Month(), start.Day())
}

func civilDays(year int, month time.Month, day int) int {
	y := year
	m := int(month)
	if m <= 2 {
		y--
	}

	era := floorDiv(y, 400)
	yoe := y - era*400
	monthPrime := m
	if monthPrime > 2 {
		monthPrime -= 3
	} else {
		monthPrime += 9
	}

	doy := (153*monthPrime+2)/5 + day - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy

	return era*146097 + doe
}

func floorDiv(a, b int) int {
	if a >= 0 {
		return a / b
	}

	return -((-a + b - 1) / b)
}
