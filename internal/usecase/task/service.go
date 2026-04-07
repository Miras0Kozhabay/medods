package task

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	taskdomain "example.com/taskservice/internal/domain/task"
)

const maxSpecificDates = 100

type Service struct {
	repo Repository
	now  func() time.Time
}

func NewService(repo Repository) *Service {
	return &Service{
		repo: repo,
		now:  func() time.Time { return time.Now().UTC() },
	}
}

func (s *Service) Create(ctx context.Context, input CreateInput) (*taskdomain.Task, error) {
	normalized, err := validateCreateInput(input)
	if err != nil {
		return nil, err
	}

	recurrence, err := normalizeRecurrence(normalized.Recurrence, normalized.ScheduledAt)
	if err != nil {
		return nil, err
	}

	model := &taskdomain.Task{
		Title:       normalized.Title,
		Description: normalized.Description,
		Status:      normalized.Status,
		ScheduledAt: normalized.ScheduledAt,
		Recurrence:  recurrence,
	}
	now := s.now()
	model.CreatedAt = now
	model.UpdatedAt = now

	created, err := s.repo.Create(ctx, model)
	if err != nil {
		return nil, err
	}

	return created, nil
}

func (s *Service) GetByID(ctx context.Context, id int64) (*taskdomain.Task, error) {
	if id <= 0 {
		return nil, fmt.Errorf("%w: id must be positive", ErrInvalidInput)
	}

	return s.repo.GetByID(ctx, id)
}

func (s *Service) Update(ctx context.Context, id int64, input UpdateInput) (*taskdomain.Task, error) {
	if id <= 0 {
		return nil, fmt.Errorf("%w: id must be positive", ErrInvalidInput)
	}

	current, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if current.SourceTaskID != nil && input.Recurrence != nil {
		return nil, fmt.Errorf("%w: generated tasks cannot have recurrence", ErrInvalidInput)
	}

	normalized, err := validateUpdateInput(input)
	if err != nil {
		return nil, err
	}

	recurrence, err := normalizeRecurrence(normalized.Recurrence, normalized.ScheduledAt)
	if err != nil {
		return nil, err
	}

	model := &taskdomain.Task{
		ID:          id,
		Title:       normalized.Title,
		Description: normalized.Description,
		Status:      normalized.Status,
		ScheduledAt: normalized.ScheduledAt,
		Recurrence:  recurrence,
		UpdatedAt:   s.now(),
	}

	var deleteFutureGeneratedAfter *time.Time
	if current.SourceTaskID == nil && (current.Recurrence != nil || recurrence != nil) {
		// Если recurrence меняется (включая паузу)
		deleteFutureGeneratedAfter = &model.UpdatedAt

		// Дополнительно: если явно ставим IsActive = false — тоже удаляем будущие задачи
		if recurrence != nil && !recurrence.IsActive {
			deleteFutureGeneratedAfter = &model.UpdatedAt
		}
	}

	// var deleteFutureGeneratedAfter *time.Time

	if current.SourceTaskID == nil && (current.Recurrence != nil || recurrence != nil) {
		deleteFutureGeneratedAfter = &model.UpdatedAt
	}

	updated, err := s.repo.Update(ctx, model, deleteFutureGeneratedAfter)
	if err != nil {
		return nil, err
	}

	return updated, nil
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	if id <= 0 {
		return fmt.Errorf("%w: id must be positive", ErrInvalidInput)
	}

	return s.repo.Delete(ctx, id)
}

func (s *Service) List(ctx context.Context, filter ListFilter) ([]taskdomain.Task, error) {
	normalizedFilter, err := validateListFilter(filter)
	if err != nil {
		return nil, err
	}

	if err := s.generateRecurringTasks(ctx); err != nil {
		return nil, err
	}

	return s.repo.List(ctx, normalizedFilter)
}

func (s *Service) generateRecurringTasks(ctx context.Context) error {
	templates, err := s.repo.ListRecurringTemplates(ctx)
	if err != nil {
		return err
	}

	now := s.now()
	generated := make([]taskdomain.Task, 0)
	for _, template := range templates {
		if template.SourceTaskID != nil || template.Recurrence == nil {
			continue
		}

		if !template.Recurrence.IsActive {
			continue
		}

		occurrences, err := generateOccurrences(template, now, now.Add(generationHorizon))
		if err != nil {
			return err
		}

		for _, occurrence := range occurrences {
			if occurrence.Equal(template.ScheduledAt.UTC()) {
				continue
			}

			sourceTaskID := template.ID
			generated = append(generated, taskdomain.Task{
				Title:        template.Title,
				Description:  template.Description,
				Status:       taskdomain.StatusNew,
				ScheduledAt:  occurrence.UTC(),
				SourceTaskID: &sourceTaskID,
				CreatedAt:    now,
				UpdatedAt:    now,
			})
		}
	}

	if len(generated) == 0 {
		return nil
	}

	return s.repo.CreateGeneratedTasks(ctx, generated)
}

func validateCreateInput(input CreateInput) (CreateInput, error) {
	input.Title = strings.TrimSpace(input.Title)
	input.Description = strings.TrimSpace(input.Description)

	if input.Title == "" {
		return CreateInput{}, fmt.Errorf("%w: title is required", ErrInvalidInput)
	}

	if input.Status == "" {
		input.Status = taskdomain.StatusNew
	}

	if !input.Status.Valid() {
		return CreateInput{}, fmt.Errorf("%w: invalid status", ErrInvalidInput)
	}

	if input.ScheduledAt.IsZero() {
		return CreateInput{}, fmt.Errorf("%w: scheduled_at is required", ErrInvalidInput)
	}

	input.ScheduledAt = input.ScheduledAt.UTC()

	if _, err := normalizeRecurrence(input.Recurrence, input.ScheduledAt); err != nil {
		return CreateInput{}, err
	}

	return input, nil
}

func validateUpdateInput(input UpdateInput) (UpdateInput, error) {
	input.Title = strings.TrimSpace(input.Title)
	input.Description = strings.TrimSpace(input.Description)

	if input.Title == "" {
		return UpdateInput{}, fmt.Errorf("%w: title is required", ErrInvalidInput)
	}

	if !input.Status.Valid() {
		return UpdateInput{}, fmt.Errorf("%w: invalid status", ErrInvalidInput)
	}

	if input.ScheduledAt.IsZero() {
		return UpdateInput{}, fmt.Errorf("%w: scheduled_at is required", ErrInvalidInput)
	}

	input.ScheduledAt = input.ScheduledAt.UTC()

	if _, err := normalizeRecurrence(input.Recurrence, input.ScheduledAt); err != nil {
		return UpdateInput{}, err
	}

	return input, nil
}

func normalizeRecurrence(input *RecurrenceInput, scheduledAt time.Time) (*taskdomain.Recurrence, error) {
	if input == nil {
		return nil, nil
	}

	if !input.Type.Valid() {
		return nil, fmt.Errorf("%w: invalid recurrence type", ErrInvalidInput)
	}

	timezone := strings.TrimSpace(input.Timezone)
	if timezone == "" {
		timezone = "UTC"
	}

	location, err := time.LoadLocation(timezone)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid timezone", ErrInvalidInput)
	}

	recurrence := &taskdomain.Recurrence{
		Type:     input.Type,
		Timezone: location.String(),
		IsActive: true,
	}

	if input.IsActive != nil {
		recurrence.IsActive = *input.IsActive
	}

	if strings.TrimSpace(input.EndDate) != "" {
		endDate, err := parseSpecificDate(input.EndDate, location)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid end_date value %q", ErrInvalidInput, input.EndDate)
		}

		templateDate := scheduledAt.In(location)
		templateDay := time.Date(templateDate.Year(), templateDate.Month(), templateDate.Day(), 0, 0, 0, 0, location)
		endDay := time.Date(endDate.Year(), endDate.Month(), endDate.Day(), 0, 0, 0, 0, location)
		if endDay.Before(templateDay) {
			return nil, fmt.Errorf("%w: end_date must not be earlier than scheduled_at date", ErrInvalidInput)
		}

		endDateUTC := time.Date(endDate.Year(), endDate.Month(), endDate.Day(), 0, 0, 0, 0, time.UTC)
		recurrence.EndDate = &endDateUTC
	}

	switch input.Type {
	case taskdomain.RecurrenceTypeDaily:
		if input.IntervalDays == nil {
			return nil, fmt.Errorf("%w: interval_days is required for daily recurrence", ErrInvalidInput)
		}
		if *input.IntervalDays < 1 {
			return nil, fmt.Errorf("%w: interval_days must be greater than zero", ErrInvalidInput)
		}
		if input.DayOfMonth != nil || len(input.SpecificDates) > 0 {
			return nil, fmt.Errorf("%w: conflicting recurrence fields for daily recurrence", ErrInvalidInput)
		}

		intervalDays := *input.IntervalDays
		recurrence.IntervalDays = &intervalDays
	case taskdomain.RecurrenceTypeMonthly:
		if input.DayOfMonth == nil {
			return nil, fmt.Errorf("%w: day_of_month is required for monthly recurrence", ErrInvalidInput)
		}
		if *input.DayOfMonth < 1 || *input.DayOfMonth > 30 {
			return nil, fmt.Errorf("%w: day_of_month must be between 1 and 30", ErrInvalidInput)
		}
		if input.IntervalDays != nil || len(input.SpecificDates) > 0 {
			return nil, fmt.Errorf("%w: conflicting recurrence fields for monthly recurrence", ErrInvalidInput)
		}

		dayOfMonth := *input.DayOfMonth
		recurrence.DayOfMonth = &dayOfMonth
	case taskdomain.RecurrenceTypeSpecificDates:
		if input.IntervalDays != nil || input.DayOfMonth != nil {
			return nil, fmt.Errorf("%w: conflicting recurrence fields for specific_dates recurrence", ErrInvalidInput)
		}
		if len(input.SpecificDates) == 0 {
			return nil, fmt.Errorf("%w: specific_dates must not be empty", ErrInvalidInput)
		}

		specificDates, err := normalizeSpecificDates(input.SpecificDates, location)
		if err != nil {
			return nil, err
		}

		recurrence.SpecificDates = specificDates
	case taskdomain.RecurrenceTypeOddDays, taskdomain.RecurrenceTypeEvenDays:
		if input.IntervalDays != nil || input.DayOfMonth != nil || len(input.SpecificDates) > 0 {
			return nil, fmt.Errorf("%w: conflicting recurrence fields for %s recurrence", ErrInvalidInput, input.Type)
		}
	default:
		return nil, fmt.Errorf("%w: invalid recurrence type", ErrInvalidInput)
	}

	return recurrence, nil
}

func validateListFilter(filter ListFilter) (ListFilter, error) {
	if filter.Kind == "" {
		filter.Kind = ListKindAll
	}

	switch filter.Kind {
	case ListKindAll, ListKindTemplates, ListKindGenerated:
	default:
		return ListFilter{}, fmt.Errorf("%w: invalid list kind", ErrInvalidInput)
	}

	if filter.Status != nil && !filter.Status.Valid() {
		return ListFilter{}, fmt.Errorf("%w: invalid status filter", ErrInvalidInput)
	}

	if filter.Limit < 0 || filter.Offset < 0 {
		return ListFilter{}, fmt.Errorf("%w: limit and offset must be non-negative", ErrInvalidInput)
	}

	if filter.Limit == 0 {
		filter.Limit = 100
	}

	if filter.Limit > 500 {
		return ListFilter{}, fmt.Errorf("%w: limit must not be greater than 500", ErrInvalidInput)
	}

	if filter.DateFrom != nil {
		value := filter.DateFrom.UTC()
		filter.DateFrom = &value
	}

	if filter.DateTo != nil {
		value := filter.DateTo.UTC()
		filter.DateTo = &value
	}

	if filter.DateFrom != nil && filter.DateTo != nil && filter.DateFrom.After(*filter.DateTo) {
		return ListFilter{}, fmt.Errorf("%w: date_from must be before or equal to date_to", ErrInvalidInput)
	}

	return filter, nil
}

func normalizeSpecificDates(rawDates []string, location *time.Location) ([]time.Time, error) {
	if len(rawDates) > maxSpecificDates {
		return nil, fmt.Errorf("%w: specific_dates must not contain more than %d values", ErrInvalidInput, maxSpecificDates)
	}

	seen := make(map[string]struct{}, len(rawDates))
	dates := make([]time.Time, 0, len(rawDates))

	for _, rawDate := range rawDates {
		trimmed := strings.TrimSpace(rawDate)
		if trimmed == "" {
			return nil, fmt.Errorf("%w: specific_dates contains an empty value", ErrInvalidInput)
		}

		parsed, err := parseSpecificDate(trimmed, location)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid specific_dates value %q", ErrInvalidInput, trimmed)
		}

		key := parsed.Format(time.DateOnly)
		if _, exists := seen[key]; exists {
			return nil, fmt.Errorf("%w: duplicate specific_dates value %q", ErrInvalidInput, trimmed)
		}

		seen[key] = struct{}{}
		dates = append(dates, time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 0, 0, 0, 0, time.UTC))
	}

	slices.SortFunc(dates, func(left, right time.Time) int {
		return left.Compare(right)
	})

	return dates, nil
}

func parseSpecificDate(value string, location *time.Location) (time.Time, error) {
	if parsed, err := time.ParseInLocation(time.DateOnly, value, location); err == nil {
		return parsed, nil
	}

	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, err
	}

	local := parsed.In(location)

	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location), nil
}
