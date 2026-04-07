package handlers

import (
	"time"

	taskdomain "example.com/taskservice/internal/domain/task"
)

type taskMutationDTO struct {
	Title       string               `json:"title"`
	Description string               `json:"description"`
	Status      taskdomain.Status    `json:"status"`
	ScheduledAt time.Time            `json:"scheduled_at"`
	Recurrence  *taskRecurrenceInput `json:"recurrence,omitempty"`
}

type taskDTO struct {
	ID           int64              `json:"id"`
	Title        string             `json:"title"`
	Description  string             `json:"description"`
	Status       taskdomain.Status  `json:"status"`
	ScheduledAt  time.Time          `json:"scheduled_at"`
	SourceTaskID *int64             `json:"source_task_id,omitempty"`
	Recurrence   *taskRecurrenceDTO `json:"recurrence,omitempty"`
	CreatedAt    time.Time          `json:"created_at"`
	UpdatedAt    time.Time          `json:"updated_at"`
	IsActive     *bool              `json:"is_active,omitempty"`
}

type taskRecurrenceInput struct {
	Type          taskdomain.RecurrenceType `json:"type"`
	IntervalDays  *int                      `json:"interval_days,omitempty"`
	DayOfMonth    *int                      `json:"day_of_month,omitempty"`
	SpecificDates []string                  `json:"specific_dates,omitempty"`
	Timezone      string                    `json:"timezone,omitempty"`
	EndDate       string                    `json:"end_date,omitempty"`
	IsActive      *bool                     `json:"is_active,omitempty"`
}

type taskRecurrenceDTO struct {
	Type          taskdomain.RecurrenceType `json:"type"`
	IntervalDays  *int                      `json:"interval_days,omitempty"`
	DayOfMonth    *int                      `json:"day_of_month,omitempty"`
	SpecificDates []string                  `json:"specific_dates,omitempty"`
	Timezone      string                    `json:"timezone"`
	EndDate       string                    `json:"end_date,omitempty"`
	IsActive      *bool                     `json:"is_active,omitempty"`
}

func newTaskDTO(task *taskdomain.Task) taskDTO {
	var recurrence *taskRecurrenceDTO
	if task.Recurrence != nil {
		recurrence = &taskRecurrenceDTO{
			Type:          task.Recurrence.Type,
			IntervalDays:  task.Recurrence.IntervalDays,
			DayOfMonth:    task.Recurrence.DayOfMonth,
			SpecificDates: formatSpecificDates(task.Recurrence.SpecificDates),
			Timezone:      task.Recurrence.Timezone,
			EndDate:       formatDate(task.Recurrence.EndDate),
			IsActive:      &task.Recurrence.IsActive,
		}
	}

	return taskDTO{
		ID:           task.ID,
		Title:        task.Title,
		Description:  task.Description,
		Status:       task.Status,
		ScheduledAt:  task.ScheduledAt,
		SourceTaskID: task.SourceTaskID,
		Recurrence:   recurrence,
		CreatedAt:    task.CreatedAt,
		UpdatedAt:    task.UpdatedAt,
	}
}

func formatSpecificDates(dates []time.Time) []string {
	if len(dates) == 0 {
		return nil
	}

	formatted := make([]string, 0, len(dates))
	for _, date := range dates {
		formatted = append(formatted, date.UTC().Format(time.DateOnly))
	}

	return formatted
}

func formatDate(date *time.Time) string {
	if date == nil {
		return ""
	}

	return date.UTC().Format(time.DateOnly)
}
