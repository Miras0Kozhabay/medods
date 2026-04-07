package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	taskdomain "example.com/taskservice/internal/domain/task"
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

func (r *Repository) List(ctx context.Context) ([]taskdomain.Task, error) {
	const query = listTasksQuery + `
		ORDER BY t.id DESC
	`

	rows, err := r.pool.Query(ctx, query)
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
		r.created_at,
		r.updated_at
	FROM tasks t
	LEFT JOIN task_recurrences r ON r.task_id = t.id
`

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
		recurrenceCreatedAt pgtype.Timestamptz
		recurrenceUpdatedAt pgtype.Timestamptz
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
		&recurrenceCreatedAt,
		&recurrenceUpdatedAt,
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
			task_id,
			type,
			interval_days,
			day_of_month,
			specific_dates,
			timezone,
			created_at,
			updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (task_id) DO UPDATE
		SET type = EXCLUDED.type,
			interval_days = EXCLUDED.interval_days,
			day_of_month = EXCLUDED.day_of_month,
			specific_dates = EXCLUDED.specific_dates,
			timezone = EXCLUDED.timezone,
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
		task.UpdatedAt,
		task.UpdatedAt,
	)

	if err := row.Scan(&task.Recurrence.ID, &task.Recurrence.CreatedAt, &task.Recurrence.UpdatedAt); err != nil {
		return err
	}

	task.Recurrence.TaskID = task.ID

	return nil
}
