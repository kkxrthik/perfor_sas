# Scheduled performance tests

Create a saved test configuration first. Open **Scheduled Tests**, select that configuration, a frequency, local start date/time, and an IANA timezone. The form sends timestamps as local wall time so recurrence stays aligned with the selected timezone. A weekly schedule currently uses the start weekday; recurring monthly schedules use the start day and clamp to the final day of shorter months.

The API endpoints are `POST/GET /api/schedules`, `GET/PUT/DELETE /api/schedules/{id}`, `POST /api/schedules/{id}/pause`, `POST /api/schedules/{id}/resume`, and `GET /api/schedules/{id}/history`. Requests use the normal PerTaaS bearer token and `tests:run` or `tests:read` scope. Every operation checks ownership, including the saved configuration reference. Active and paused schedules count toward the default limit of 20 per user.

For a shell example, see [`create-daily-schedule.sh`](examples/scheduled-tests/create-daily-schedule.sh). Set `PERTAAS_TOKEN` from a secret manager; do not put credentials in command history or commit them.

Example request:

```json
{
  "test_config_id": "<owned-config-uuid>",
  "schedule_type": "DAILY",
  "start_at": "2027-01-12T09:00",
  "time_zone": "Asia/Kolkata"
}
```

The Go service checks PostgreSQL every five seconds. Scheduler instances share a PostgreSQL advisory lock and due rows are locked with `FOR UPDATE SKIP LOCKED`; execution history has a unique `(schedule_id, scheduled_for)` constraint. Jobs use the existing validated test-job queue and worker. Secrets are decrypted only in memory, revalidated, and encrypted again in the job snapshot. The scheduler stores generic enqueue failure text so secret values or database errors are not copied into user-visible history.

Prometheus exposes `pertaas_scheduled_test_attempts_total{result="queued|failed"}` with no user or schedule identifiers.

When the service is offline, a repeated schedule runs once after recovery and skips additional missed intervals. The next occurrence is calculated after the current time. A one-time schedule is marked completed after its attempt. Daylight-saving gaps move to the first valid local minute; ambiguous fall-back times select the earlier instant. Monthly recurrence clamps dates such as the 31st to the month's last day.

Run backend tests with `cd backend && go test ./...`; PostgreSQL-backed behavior requires a migrated PostgreSQL instance. The schema is migration 11 (`create_test_schedules`).
