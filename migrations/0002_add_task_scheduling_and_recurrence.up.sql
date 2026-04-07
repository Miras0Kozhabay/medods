ALTER TABLE tasks
ADD COLUMN IF NOT EXISTS scheduled_at TIMESTAMPTZ NOT NULL,
ADD COLUMN IF NOT EXISTS source_task_id BIGINT NULL REFERENCES tasks (id) ON DELETE CASCADE;

CREATE INDEX IF NOT EXISTS idx_tasks_scheduled_at ON tasks (scheduled_at);
CREATE INDEX IF NOT EXISTS idx_tasks_source_task_id ON tasks (source_task_id);

CREATE UNIQUE INDEX IF NOT EXISTS idx_tasks_source_task_id_scheduled_at_unique
ON tasks (source_task_id, scheduled_at)
WHERE source_task_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS task_recurrences (
	id BIGSERIAL PRIMARY KEY,
	task_id BIGINT NOT NULL UNIQUE REFERENCES tasks (id) ON DELETE CASCADE,
	type TEXT NOT NULL,
	interval_days INT NULL,
	day_of_month INT NULL,
	specific_dates DATE[] NOT NULL DEFAULT '{}',
	timezone TEXT NOT NULL DEFAULT 'UTC',
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	CONSTRAINT chk_task_recurrences_type CHECK (type IN ('daily', 'monthly', 'specific_dates', 'odd_days', 'even_days')),
	CONSTRAINT chk_task_recurrences_interval_days CHECK (interval_days IS NULL OR interval_days > 0),
	CONSTRAINT chk_task_recurrences_day_of_month CHECK (day_of_month IS NULL OR day_of_month BETWEEN 1 AND 30)
);

ALTER TABLE task_recurrences
ADD COLUMN IF NOT EXISTS is_active BOOLEAN NOT NULL DEFAULT true;

-- Индекс для быстрых фильтров
CREATE INDEX IF NOT EXISTS idx_task_recurrences_active ON task_recurrences (is_active);

CREATE INDEX IF NOT EXISTS idx_task_recurrences_type ON task_recurrences (type);
