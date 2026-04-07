package task

import "time"

type Status string
type RecurrenceType string

const (
	StatusNew        Status = "new"
	StatusInProgress Status = "in_progress"
	StatusDone       Status = "done"

	RecurrenceTypeDaily         RecurrenceType = "daily"
	RecurrenceTypeMonthly       RecurrenceType = "monthly"
	RecurrenceTypeSpecificDates RecurrenceType = "specific_dates"
	RecurrenceTypeOddDays       RecurrenceType = "odd_days"
	RecurrenceTypeEvenDays      RecurrenceType = "even_days"
)

type Task struct {
	ID           int64       `json:"id"`
	Title        string      `json:"title"`
	Description  string      `json:"description"`
	Status       Status      `json:"status"`
	ScheduledAt  time.Time   `json:"scheduled_at"`
	SourceTaskID *int64      `json:"source_task_id,omitempty"`
	Recurrence   *Recurrence `json:"recurrence,omitempty"`
	CreatedAt    time.Time   `json:"created_at"`
	UpdatedAt    time.Time   `json:"updated_at"`
}

type Recurrence struct {
	ID            int64          `json:"id"`
	TaskID        int64          `json:"task_id"`
	Type          RecurrenceType `json:"type"`
	IntervalDays  *int           `json:"interval_days,omitempty"`
	DayOfMonth    *int           `json:"day_of_month,omitempty"`
	SpecificDates []time.Time    `json:"specific_dates,omitempty"`
	Timezone      string         `json:"timezone"`
	EndDate       *time.Time     `json:"end_date,omitempty"`
	IsActive      bool           `json:"is_active"` // новый флаг
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
}

func (s Status) Valid() bool {
	switch s {
	case StatusNew, StatusInProgress, StatusDone:
		return true
	default:
		return false
	}
}

func (t RecurrenceType) Valid() bool {
	switch t {
	case RecurrenceTypeDaily, RecurrenceTypeMonthly, RecurrenceTypeSpecificDates, RecurrenceTypeOddDays, RecurrenceTypeEvenDays:
		return true
	default:
		return false
	}
}
