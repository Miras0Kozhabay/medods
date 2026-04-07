# Task Service

HTTP API for managing tasks for medical staff.

The project started as a CRUD service for tasks and was extended with scheduled execution and recurring task support.

## Overview

The service provides:

- task creation, retrieval, update, deletion, and listing
- PostgreSQL persistence
- clean architecture separation between transport, use case, and repository layers
- scheduled tasks via `scheduled_at`
- recurring task templates with lazy generation of concrete tasks

Implemented recurring task feature:

- daily recurrence: every `N` days
- monthly recurrence: on a specific day of month (`1..30`)
- specific dates recurrence: explicit list of dates
- odd days recurrence
- even days recurrence
- duplicate prevention at the database level
- unit tests for recurrence parsing and generation logic

## Requirements

- Go `1.23+`
- Docker and Docker Compose

## Run

Start the application and PostgreSQL:

```bash
docker compose up --build
```

The API will be available at:

```text
http://localhost:8080
```

If PostgreSQL was already started with an older schema, recreate the volume:

```bash
docker compose down -v
docker compose up --build
```

This is required because SQL files from `migrations/` are mounted into `docker-entrypoint-initdb.d` and are applied only when the PostgreSQL data volume is initialized.

## Swagger

Swagger UI:

```text
http://localhost:8080/swagger/
```

OpenAPI JSON:

```text
http://localhost:8080/swagger/openapi.json
```

## API

Base path:

```text
/api/v1
```

Main endpoints:

- `POST /api/v1/tasks`
- `GET /api/v1/tasks`
- `GET /api/v1/tasks/{id}`
- `PUT /api/v1/tasks/{id}`
- `DELETE /api/v1/tasks/{id}`

## Recurrence Feature

Each task has a required `scheduled_at` timestamp.

A task may optionally have recurrence settings stored in `task_recurrences`. Such a task acts as a recurring template.

Concrete recurring tasks are generated lazily:

1. `GET /api/v1/tasks` loads recurring template tasks.
2. For each template, the service evaluates occurrences from `now` to `now + 14 days` in the recurrence timezone.
3. Missing concrete tasks are inserted with:
   - `source_task_id` pointing to the template task
   - no recurrence attached
4. The full task list is returned.

Generated tasks:

- are normal tasks stored in the same `tasks` table
- do not generate further tasks
- are protected from duplication by database constraints

Supported recurrence types:

- `daily`
  - every `interval_days` days starting from template `scheduled_at`
- `monthly`
  - on `day_of_month` with the template time preserved
  - invalid dates are skipped, for example February 30
- `specific_dates`
  - explicit calendar dates combined with the template time
- `odd_days`
  - generated only on odd days of month
- `even_days`
  - generated only on even days of month

Validation rules:

- `scheduled_at` is required
- recurrence type must be valid
- `interval_days > 0`
- `day_of_month` must be between `1` and `30`
- `specific_dates` must be non-empty, deduplicated, sorted, and limited to 100 values
- `specific_dates` accepts `YYYY-MM-DD` and RFC3339 input
- timezone must be a valid IANA timezone name or defaults to `UTC`
- generated tasks cannot be updated with recurrence settings

## Architecture

The project follows a clean architecture style:

- `internal/transport/http`
  - HTTP handlers and DTOs
  - request decoding and response encoding only
- `internal/usecase/task`
  - business rules
  - validation
  - recurrence normalization
  - recurrence generation
- `internal/repository/postgres`
  - PostgreSQL persistence
  - task and recurrence loading/saving
- `internal/domain/task`
  - domain entities and enums

Why recurrence generation lives in the use case layer:

- it is business logic, not transport logic
- it requires validation and recurrence evaluation rules
- repository stays focused on persistence and duplicate-safe inserts

## Design Decisions

- Recurrence is stored in a separate `task_recurrences` table instead of JSON inside `tasks`.
  - This keeps the task row simple.
  - It allows SQL constraints and clearer persistence rules.
  - It keeps recurrence metadata explicit and easier to evolve.

- `scheduled_at` does not use `DEFAULT NOW()`.
  - Scheduling must always be explicit.
  - Silent defaults would create incorrect operational data.

- `specific_dates` is stored as `DATE[]`.
  - The recurrence type needs exact calendar dates, not full timestamps.
  - The actual execution time comes from the template task's `scheduled_at`.
  - Validation and normalization still happen in the service layer.

- Lazy generation is used instead of pre-generating a large backlog.
  - This keeps the implementation simple.
  - It avoids generating months of unused tasks.
  - It matches the test task requirement to avoid year-ahead generation.

- Duplicate prevention uses a database constraint plus conflict-safe insert logic.
  - Partial unique index on `(source_task_id, scheduled_at)`
  - `INSERT ... ON CONFLICT DO NOTHING`
  - This is safer than relying only on in-memory checks.

- `ON DELETE CASCADE` is used from template task to recurrence row and generated tasks.
  - If a template is removed, its recurrence metadata and generated children are removed as well.
  - This avoids orphaned generated tasks with no valid source.

- Generated tasks are created with `status = new`.
  - This treats each generated occurrence as fresh actionable work.
  - Alternative approach: inherit status from the template.

## Tradeoffs

`DATE[]` vs separate child table for specific dates:

- `DATE[]` was chosen because it is compact and sufficient for this task.
- A separate child table would improve queryability for very large date sets and could support per-date metadata.
- `DATE[]` keeps the schema smaller but pushes more normalization responsibility into the service layer.

Lazy generation vs background worker:

- Lazy generation is simpler to implement in a test task and requires no scheduler process.
- A background worker would be more scalable and predictable in production.
- Lazy generation shifts generation cost to read requests.

Performance considerations:

- Current implementation loads recurring templates before `GET /tasks` and evaluates them in memory.
- This is acceptable for a test task and small dataset.
- In production, templates should be filtered by time window and possibly partitioned by recurrence type or timezone to avoid scanning all recurring tasks.

## Production Considerations

- In a real system, recurring task generation should usually run in a background worker or cron-based scheduler instead of on a read path.
- The current lazy strategy is intentionally simple and bounded to the next 14 days.
- Concurrent `GET /tasks` requests may attempt duplicate generation at the same time.
- This is safe because duplicates are prevented by the database constraint, but it can still cause redundant insert attempts and extra database load.
- If the number of recurring templates grows significantly, the current `ListRecurringTemplates` scan will become a bottleneck.
- A natural optimization is to filter templates by relevance to the generation window before evaluating occurrences.
- Additional production improvements could include:
  - scheduler metrics
  - generation idempotency logs
  - tracing around generation time
  - pagination and filtering on task listing

## API Examples

Create a daily recurring task:

```http
POST /api/v1/tasks
Content-Type: application/json
```

```json
{
  "title": "Daily ward round",
  "description": "Visit all assigned patients",
  "status": "new",
  "scheduled_at": "2026-04-10T08:00:00Z",
  "recurrence": {
    "type": "daily",
    "interval_days": 2,
    "timezone": "UTC"
  }
}
```

Create a monthly recurring task:

```http
POST /api/v1/tasks
Content-Type: application/json
```

```json
{
  "title": "Monthly equipment audit",
  "description": "Audit emergency room equipment",
  "status": "new",
  "scheduled_at": "2026-04-15T09:30:00Z",
  "recurrence": {
    "type": "monthly",
    "day_of_month": 15,
    "timezone": "UTC"
  }
}
```

Create a task with specific dates:

```http
POST /api/v1/tasks
Content-Type: application/json
```

```json
{
  "title": "Vaccination campaign",
  "description": "Prepare vaccination room",
  "status": "new",
  "scheduled_at": "2026-04-10T07:00:00Z",
  "recurrence": {
    "type": "specific_dates",
    "specific_dates": [
      "2026-04-12",
      "2026-04-19",
      "2026-04-26"
    ],
    "timezone": "UTC"
  }
}
```

Create a task for odd days:

```http
POST /api/v1/tasks
Content-Type: application/json
```

```json
{
  "title": "Odd day inventory check",
  "description": "Check consumables stock",
  "status": "new",
  "scheduled_at": "2026-04-11T06:45:00Z",
  "recurrence": {
    "type": "odd_days",
    "timezone": "UTC"
  }
}
```

Create a task for even days:

```http
POST /api/v1/tasks
Content-Type: application/json
```

```json
{
  "title": "Even day fridge inspection",
  "description": "Verify medication fridge temperature log",
  "status": "new",
  "scheduled_at": "2026-04-12T06:45:00Z",
  "recurrence": {
    "type": "even_days",
    "timezone": "UTC"
  }
}
```

## Testing

Run unit tests:

```bash
go test ./...
```

Current tests cover:

- recurrence date parsing and normalization
- duplicate detection for `specific_dates`
- monthly recurrence handling for short months

## Limitations

- Recurrence generation currently happens only before `GET /api/v1/tasks`
- No background scheduler is included
- No pagination or filtering is implemented on task listing
- Template selection for generation is not yet optimized for large datasets
