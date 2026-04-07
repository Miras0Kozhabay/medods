package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	taskdomain "example.com/taskservice/internal/domain/task"
	taskusecase "example.com/taskservice/internal/usecase/task"
)

type Repository struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) Create(ctx context.Context, task *taskdomain.Task) (*taskdomain.Task, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	const query = `
		INSERT INTO tasks (title, description, status, scheduled_at, source_task_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id
	`

	if err := tx.QueryRow(
		ctx,
		query,
		task.Title,
		task.Description,
		task.Status,
		task.ScheduledAt,
		task.SourceTaskID,
		task.CreatedAt,
		task.UpdatedAt,
	).Scan(&task.ID); err != nil {
		return nil, err
	}

	if err := upsertRecurrence(ctx, tx, task); err != nil {
		return nil, err
	}

	created, err := getTaskByID(ctx, tx, task.ID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return created, nil
}

func (r *Repository) CreateGeneratedTasks(ctx context.Context, tasks []taskdomain.Task) error {
	if len(tasks) == 0 {
		return nil
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	const query = `
		INSERT INTO tasks (title, description, status, scheduled_at, source_task_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (source_task_id, scheduled_at) WHERE source_task_id IS NOT NULL DO NOTHING
	`

	batch := &pgx.Batch{}
	for i := range tasks {
		task := tasks[i]
		batch.Queue(query, task.Title, task.Description, task.Status, task.ScheduledAt, task.SourceTaskID, task.CreatedAt, task.UpdatedAt)
	}

	results := tx.SendBatch(ctx, batch)
	defer results.Close()

	for range tasks {
		if _, err := results.Exec(); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}

	return nil
}

func (r *Repository) GetByID(ctx context.Context, id int64) (*taskdomain.Task, error) {
	found, err := getTaskByID(ctx, r.pool, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, taskdomain.ErrNotFound
		}

		return nil, err
	}

	return found, nil
}

func (r *Repository) Update(ctx context.Context, task *taskdomain.Task, deleteFutureGeneratedAfter *time.Time) (*taskdomain.Task, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	const query = `
		UPDATE tasks
		SET title = $1,
			description = $2,
			status = $3,
			scheduled_at = $4,
			updated_at = $5
		WHERE id = $6
		RETURNING id
	`

	var updatedID int64
	err = tx.QueryRow(ctx, query, task.Title, task.Description, task.Status, task.ScheduledAt, task.UpdatedAt, task.ID).Scan(&updatedID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, taskdomain.ErrNotFound
		}

		return nil, err
	}

	if err := upsertRecurrence(ctx, tx, task); err != nil {
		return nil, err
	}

	if deleteFutureGeneratedAfter != nil {
		const deleteFutureGeneratedQuery = `
			DELETE FROM tasks
			WHERE source_task_id = $1
				AND scheduled_at > $2
		`

		if _, err := tx.Exec(ctx, deleteFutureGeneratedQuery, task.ID, *deleteFutureGeneratedAfter); err != nil {
			return nil, err
		}
	}

	updated, err := getTaskByID(ctx, tx, updatedID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return updated, nil
}

func (r *Repository) Delete(ctx context.Context, id int64) error {
	const query = `DELETE FROM tasks WHERE id = $1`

	result, err := r.pool.Exec(ctx, query, id)
	if err != nil {
		return err
	}

	if result.RowsAffected() == 0 {
		return taskdomain.ErrNotFound
	}

	return nil
}

func (r *Repository) List(ctx context.Context, filter taskusecase.ListFilter) ([]taskdomain.Task, error) {
	query, args := buildListQuery(filter)

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return collectTasks(rows)
}

func (r *Repository) ListRecurringTemplates(ctx context.Context) ([]taskdomain.Task, error) {
	const query = listTasksQuery + `
		WHERE t.source_task_id IS NULL
			AND r.id IS NOT NULL
			AND r.is_active = true
		ORDER BY t.id DESC
	`

	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return collectTasks(rows)
}

const listTasksQuery = `
	SELECT
		t.id,
		t.title,
		t.description,
		t.status,
		t.scheduled_at,
		t.source_task_id,
		t.created_at,
		t.updated_at,
		r.id,
		r.task_id,
		r.type,
		r.interval_days,
		r.day_of_month,
		COALESCE(r.specific_dates, '{}'::date[]),
		r.timezone,
		r.end_date,
		r.created_at,
		r.updated_at
	FROM tasks t
	LEFT JOIN task_recurrences r ON r.task_id = t.id
`

func buildListQuery(filter taskusecase.ListFilter) (string, []any) {
	var (
		builder strings.Builder
		args    []any
	)

	builder.WriteString(listTasksQuery)
	builder.WriteString("\nWHERE 1=1")

	if filter.Status != nil {
		args = append(args, *filter.Status)
		builder.WriteString(fmt.Sprintf("\n  AND t.status = $%d", len(args)))
	}

	if filter.DateFrom != nil {
		args = append(args, *filter.DateFrom)
		builder.WriteString(fmt.Sprintf("\n  AND t.scheduled_at >= $%d", len(args)))
	}

	if filter.DateTo != nil {
		args = append(args, *filter.DateTo)
		builder.WriteString(fmt.Sprintf("\n  AND t.scheduled_at <= $%d", len(args)))
	}

	switch filter.Kind {
	case taskusecase.ListKindTemplates:
		builder.WriteString("\n  AND t.source_task_id IS NULL")
	case taskusecase.ListKindGenerated:
		builder.WriteString("\n  AND t.source_task_id IS NOT NULL")
	}

	builder.WriteString("\nORDER BY t.scheduled_at ASC, t.id DESC")

	if filter.Limit > 0 {
		args = append(args, filter.Limit)
		builder.WriteString(fmt.Sprintf("\nLIMIT $%d", len(args)))
	}

	if filter.Offset > 0 {
		args = append(args, filter.Offset)
		builder.WriteString(fmt.Sprintf("\nOFFSET $%d", len(args)))
	}

	return builder.String(), args
}

type queryRower interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func getTaskByID(ctx context.Context, db queryRower, id int64) (*taskdomain.Task, error) {
	const query = `
	` + listTasksQuery + `
		WHERE t.id = $1
	`

	return scanTask(db.QueryRow(ctx, query, id))
}

type taskScanner interface {
	Scan(dest ...any) error
}

func collectTasks(rows pgx.Rows) ([]taskdomain.Task, error) {
	tasks := make([]taskdomain.Task, 0)
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, err
		}

		tasks = append(tasks, *task)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return tasks, nil
}

func scanTask(scanner taskScanner) (*taskdomain.Task, error) {
	var (
		task                taskdomain.Task
		status              string
		recurrenceID        pgtype.Int8
		recurrenceTaskID    pgtype.Int8
		recurrenceType      pgtype.Text
		intervalDays        pgtype.Int4
		dayOfMonth          pgtype.Int4
		specificDates       []time.Time
		timezone            pgtype.Text
		endDate             pgtype.Date
		recurrenceCreatedAt pgtype.Timestamptz
		recurrenceUpdatedAt pgtype.Timestamptz
		isActive            pgtype.Bool
	)

	if err := scanner.Scan(
		&task.ID,
		&task.Title,
		&task.Description,
		&status,
		&task.ScheduledAt,
		&task.SourceTaskID,
		&task.CreatedAt,
		&task.UpdatedAt,
		&recurrenceID,
		&recurrenceTaskID,
		&recurrenceType,
		&intervalDays,
		&dayOfMonth,
		&specificDates,
		&timezone,
		&endDate,
		&recurrenceCreatedAt,
		&recurrenceUpdatedAt,
		&isActive,
	); err != nil {
		return nil, err
	}

	task.Status = taskdomain.Status(status)
	if recurrenceID.Valid {
		recurrence := &taskdomain.Recurrence{
			ID:            recurrenceID.Int64,
			TaskID:        recurrenceTaskID.Int64,
			Type:          taskdomain.RecurrenceType(recurrenceType.String),
			SpecificDates: specificDates,
			Timezone:      timezone.String,
			CreatedAt:     recurrenceCreatedAt.Time,
			UpdatedAt:     recurrenceUpdatedAt.Time,
			IsActive:      isActive.Bool, // новый
		}

		if endDate.Valid {
			value := time.Date(endDate.Time.Year(), endDate.Time.Month(), endDate.Time.Day(), 0, 0, 0, 0, time.UTC)
			recurrence.EndDate = &value
		}

		if intervalDays.Valid {
			value := int(intervalDays.Int32)
			recurrence.IntervalDays = &value
		}

		if dayOfMonth.Valid {
			value := int(dayOfMonth.Int32)
			recurrence.DayOfMonth = &value
		}

		task.Recurrence = recurrence
	}

	return &task, nil
}

func upsertRecurrence(ctx context.Context, tx pgx.Tx, task *taskdomain.Task) error {
	if task.Recurrence == nil {
		_, err := tx.Exec(ctx, `DELETE FROM task_recurrences WHERE task_id = $1`, task.ID)
		return err
	}

	const query = `
		INSERT INTO task_recurrences (
			task_id, type, interval_days, day_of_month, specific_dates, 
    		timezone, end_date, is_active, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (task_id) DO UPDATE
		SET type = EXCLUDED.type,
			interval_days = EXCLUDED.interval_days,
    		day_of_month = EXCLUDED.day_of_month,
    		specific_dates = EXCLUDED.specific_dates,
    		timezone = EXCLUDED.timezone,
    		end_date = EXCLUDED.end_date,
    		is_active = EXCLUDED.is_active,
    		updated_at = EXCLUDED.updated_at
		RETURNING id, created_at, updated_at
	`

	row := tx.QueryRow(
		ctx,
		query,
		task.ID,
		task.Recurrence.Type,
		task.Recurrence.IntervalDays,
		task.Recurrence.DayOfMonth,
		task.Recurrence.SpecificDates,
		task.Recurrence.Timezone,
		task.Recurrence.EndDate,
		task.Recurrence.IsActive,
		task.UpdatedAt,
		task.UpdatedAt,
	)

	if err := row.Scan(&task.Recurrence.ID, &task.Recurrence.CreatedAt, &task.Recurrence.UpdatedAt); err != nil {
		return err
	}

	task.Recurrence.TaskID = task.ID

	return nil
}
