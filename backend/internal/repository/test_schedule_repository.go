package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
)

var ErrTestScheduleNotFound = errors.New("test schedule not found")
var ErrScheduleLimitExceeded = errors.New("active schedule limit exceeded")

type TestScheduleRepository interface {
	Create(context.Context, models.TestSchedule) (models.TestSchedule, error)
	ListByUser(context.Context, string) ([]models.TestSchedule, error)
	GetByOwner(context.Context, string, string) (models.TestSchedule, error)
	Update(context.Context, models.TestSchedule) (models.TestSchedule, error)
	SetStatus(context.Context, string, string, models.ScheduleStatus) error
	Delete(context.Context, string, string) error
	History(context.Context, string, string) ([]models.ScheduleExecution, error)
}

type PostgresTestScheduleRepository struct{ db *sql.DB }

func NewPostgresTestScheduleRepository(db *sql.DB) *PostgresTestScheduleRepository {
	return &PostgresTestScheduleRepository{db: db}
}

const scheduleColumns = `id,user_id,test_config_id,schedule_type,start_at,local_time::text,time_zone,weekdays,end_date,next_execution_at,last_execution_at,status,created_at,updated_at`

func scanSchedule(row interface{ Scan(...any) error }) (models.TestSchedule, error) {
	var s models.TestSchedule
	var typ, status string
	var weekdays []byte
	var end sql.NullTime
	var next, last sql.NullTime
	err := row.Scan(&s.ID, &s.UserID, &s.TestConfigID, &typ, &s.StartAt, &s.LocalTime, &s.TimeZone, &weekdays, &end, &next, &last, &status, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrTestScheduleNotFound
	}
	if err != nil {
		return s, err
	}
	s.Type = models.ScheduleType(typ)
	s.Status = models.ScheduleStatus(status)
	var values []int
	_ = json.Unmarshal(weekdays, &values)
	if len(values) == 0 && len(weekdays) > 2 {
		for _, part := range strings.Split(strings.Trim(string(weekdays), "{}"), ",") {
			var n int
			if _, e := fmt.Sscanf(part, "%d", &n); e == nil {
				values = append(values, n)
			}
		}
	}
	s.Weekdays = values
	if end.Valid {
		v := end.Time.Format("2006-01-02")
		s.EndDate = &v
	}
	if next.Valid {
		s.NextExecutionAt = &next.Time
	}
	if last.Valid {
		s.LastExecutionAt = &last.Time
	}
	return s, nil
}
func (r *PostgresTestScheduleRepository) Create(ctx context.Context, s models.TestSchedule) (models.TestSchedule, error) {
	s.ID = uuid.NewString()
	tx, e := r.db.BeginTx(ctx, nil)
	if e != nil {
		return models.TestSchedule{}, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('schedule:' || $1))`, s.UserID); e != nil {
		return models.TestSchedule{}, e
	}
	var count int
	if e = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM test_schedules WHERE user_id=$1 AND status IN ('ENABLED','PAUSED')`, s.UserID).Scan(&count); e != nil {
		return models.TestSchedule{}, e
	}
	if count >= 20 {
		return models.TestSchedule{}, ErrScheduleLimitExceeded
	}
	q := `INSERT INTO test_schedules(id,user_id,test_config_id,schedule_type,start_at,local_time,time_zone,weekdays,end_date,next_execution_at,status) VALUES($1,$2,$3,$4,$5,$6::time,$7,$8::smallint[],$9,$5,$10) RETURNING ` + scheduleColumns
	// Encode ISO weekdays as PostgreSQL's smallint array literal.
	arr := "{"
	for i, d := range s.Weekdays {
		if i > 0 {
			arr += ","
		}
		arr += fmt.Sprint(d)
	}
	arr += "}"
	created, e := scanSchedule(tx.QueryRowContext(ctx, q, s.ID, s.UserID, s.TestConfigID, string(s.Type), s.StartAt, s.LocalTime, s.TimeZone, arr, s.EndDate, string(s.Status)))
	if e != nil {
		return created, e
	}
	if e = tx.Commit(); e != nil {
		return models.TestSchedule{}, e
	}
	return created, nil
}
func (r *PostgresTestScheduleRepository) ListByUser(ctx context.Context, user string) ([]models.TestSchedule, error) {
	rows, e := r.db.QueryContext(ctx, `SELECT `+scheduleColumns+` FROM test_schedules WHERE user_id=$1 AND status<>'DELETED' ORDER BY created_at DESC`, user)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []models.TestSchedule{}
	for rows.Next() {
		s, e := scanSchedule(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
func (r *PostgresTestScheduleRepository) GetByOwner(ctx context.Context, id, user string) (models.TestSchedule, error) {
	return scanSchedule(r.db.QueryRowContext(ctx, `SELECT `+scheduleColumns+` FROM test_schedules WHERE id=$1 AND user_id=$2 AND status<>'DELETED'`, id, user))
}
func (r *PostgresTestScheduleRepository) Update(ctx context.Context, s models.TestSchedule) (models.TestSchedule, error) {
	arr := "{"
	for i, d := range s.Weekdays {
		if i > 0 {
			arr += ","
		}
		arr += fmt.Sprint(d)
	}
	arr += "}"
	q := `UPDATE test_schedules SET test_config_id=$3,schedule_type=$4,start_at=$5,local_time=$6::time,time_zone=$7,weekdays=$8::smallint[],end_date=$9,next_execution_at=$5,status='ENABLED',updated_at=NOW() WHERE id=$1 AND user_id=$2 AND status<>'DELETED' RETURNING ` + scheduleColumns
	return scanSchedule(r.db.QueryRowContext(ctx, q, s.ID, s.UserID, s.TestConfigID, string(s.Type), s.StartAt, s.LocalTime, s.TimeZone, arr, s.EndDate))
}
func (r *PostgresTestScheduleRepository) SetStatus(ctx context.Context, id, user string, status models.ScheduleStatus) error {
	res, e := r.db.ExecContext(ctx, `UPDATE test_schedules SET status=$3,updated_at=NOW() WHERE id=$1 AND user_id=$2 AND status<>'DELETED'`, id, user, string(status))
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrTestScheduleNotFound
	}
	return nil
}
func (r *PostgresTestScheduleRepository) Delete(ctx context.Context, id, user string) error {
	return r.SetStatus(ctx, id, user, models.ScheduleDeleted)
}
func (r *PostgresTestScheduleRepository) History(ctx context.Context, id, user string) ([]models.ScheduleExecution, error) {
	rows, e := r.db.QueryContext(ctx, `SELECT e.id,e.schedule_id,e.job_id,e.scheduled_for,e.actual_execution_at,COALESCE(j.status,e.status),e.failure_reason,e.created_at FROM test_schedule_executions e JOIN test_schedules s ON s.id=e.schedule_id LEFT JOIN test_jobs j ON j.id=e.job_id WHERE e.schedule_id=$1 AND s.user_id=$2 ORDER BY e.scheduled_for DESC LIMIT 100`, id, user)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []models.ScheduleExecution{}
	for rows.Next() {
		var x models.ScheduleExecution
		var job sql.NullString
		if e := rows.Scan(&x.ID, &x.ScheduleID, &job, &x.ScheduledFor, &x.ActualExecutionAt, &x.Status, &x.FailureReason, &x.CreatedAt); e != nil {
			return nil, e
		}
		if job.Valid {
			x.JobID = &job.String
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// ClaimDue takes a short global advisory lock and leases due rows. The lease lets a second
// scheduler process recover work after a crash without allowing concurrent duplicate claims.
func (r *PostgresTestScheduleRepository) ClaimDue(ctx context.Context, limit int) ([]models.TestSchedule, error) {
	tx, e := r.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(74829104)`); e != nil {
		return nil, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT `+scheduleColumns+` FROM test_schedules WHERE status='ENABLED' AND next_execution_at<=NOW() AND (claimed_until IS NULL OR claimed_until<NOW()) ORDER BY next_execution_at,id FOR UPDATE SKIP LOCKED LIMIT $1`, limit)
	if e != nil {
		return nil, e
	}
	items := []models.TestSchedule{}
	for rows.Next() {
		s, x := scanSchedule(rows)
		if x != nil {
			rows.Close()
			return nil, x
		}
		items = append(items, s)
	}
	if e = rows.Err(); e != nil {
		rows.Close()
		return nil, e
	}
	rows.Close()
	for _, s := range items {
		if _, e = tx.ExecContext(ctx, `UPDATE test_schedules SET claimed_until=NOW()+INTERVAL '5 minutes',updated_at=NOW() WHERE id=$1`, s.ID); e != nil {
			return nil, e
		}
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	return items, nil
}

func (r *PostgresTestScheduleRepository) CompleteDue(ctx context.Context, s models.TestSchedule, jobID, status, reason string) error {
	tx, e := r.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(74829104)`); e != nil {
		return e
	}
	var exists bool
	if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM test_schedule_executions WHERE schedule_id=$1 AND scheduled_for=$2)`, s.ID, s.NextExecutionAt).Scan(&exists); e != nil {
		return e
	}
	if exists {
		return tx.Commit()
	}
	var job any
	if jobID != "" {
		job = jobID
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO test_schedule_executions(id,schedule_id,job_id,scheduled_for,actual_execution_at,status,failure_reason) VALUES($1,$2,$3,$4,NOW(),$5,$6)`, uuid.NewString(), s.ID, job, s.NextExecutionAt, status, reason); e != nil {
		return e
	}
	next, e := models.NextScheduleOccurrence(s, time.Now())
	if e != nil {
		return e
	}
	newStatus := s.Status
	if next == nil {
		newStatus = models.ScheduleCompleted
	}
	_, e = tx.ExecContext(ctx, `UPDATE test_schedules SET last_execution_at=$2,next_execution_at=$3,status=$4,claimed_until=NULL,updated_at=NOW() WHERE id=$1 AND status='ENABLED'`, s.ID, s.NextExecutionAt, next, string(newStatus))
	if e != nil {
		return e
	}
	return tx.Commit()
}
