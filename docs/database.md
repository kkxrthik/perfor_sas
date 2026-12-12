# Database schema notes

PostgreSQL migrations are embedded from `backend/migrations` and applied by `go run ./cmd/migrate` from `backend/`.

Migration 11 (`create_test_schedules`) adds `test_schedules` with an owner and saved configuration foreign key, recurrence type, start instant, intended wall-clock time, IANA timezone, ISO weekdays, optional local end date, claimed lease, next and previous execution times, and lifecycle status. The partial due index serves enabled schedules, while the user index supports owned list views.

`test_schedule_executions` records the intended instant, actual attempt time, generated `test_jobs` identifier when queueing succeeds, status, and a safe failure reason. A unique `(schedule_id, scheduled_for)` constraint prevents duplicate history entries. Scheduler claims use `FOR UPDATE SKIP LOCKED` and a PostgreSQL advisory lock so multiple server instances coordinate. The down migration drops execution history before schedules.

Migration 12 (`create_test_templates`) stores versioned template defaults in `test_templates`. Platform records have no owner; private records require an owner. User templates optionally point to their source saved configuration, but store only sanitized JSON defaults. The migration seeds eight platform templates without URLs or credentials.

Migration 13 (`create_distributed_test_workers`) adds child execution rows referencing `test_jobs` with `ON DELETE CASCADE`. A unique `(parent_job_id, worker_index)` key prevents duplicate worker creation; a partial unique Kubernetes Job name index prevents collisions. Parent configuration stores worker count, strategy, allocation and the coordinated UTC start instant. Parent plus children are inserted in one transaction. See [distributed load generation](distributed-load-generation.md) for recovery and aggregation behavior.
