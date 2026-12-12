package models

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type ScheduleType string

const (
	ScheduleOnce    ScheduleType = "ONCE"
	ScheduleDaily   ScheduleType = "DAILY"
	ScheduleWeekly  ScheduleType = "WEEKLY"
	ScheduleMonthly ScheduleType = "MONTHLY"
)

type ScheduleStatus string

const (
	ScheduleEnabled   ScheduleStatus = "ENABLED"
	SchedulePaused    ScheduleStatus = "PAUSED"
	ScheduleCompleted ScheduleStatus = "COMPLETED"
	ScheduleDeleted   ScheduleStatus = "DELETED"
)

// TestSchedule stores recurrence in the schedule's IANA timezone. StartAt is the
// first resolved instant; LocalTime preserves the intended wall-clock time.
type TestSchedule struct {
	ID              string         `json:"id"`
	UserID          string         `json:"user_id"`
	TestConfigID    string         `json:"test_config_id"`
	TestConfigName  string         `json:"test_config_name,omitempty"`
	Type            ScheduleType   `json:"schedule_type"`
	StartAt         time.Time      `json:"start_at"`
	LocalTime       string         `json:"local_time"`
	TimeZone        string         `json:"time_zone"`
	Weekdays        []int          `json:"weekdays,omitempty"`
	EndDate         *string        `json:"end_date,omitempty"`
	NextExecutionAt *time.Time     `json:"next_execution_at,omitempty"`
	LastExecutionAt *time.Time     `json:"last_execution_at,omitempty"`
	Status          ScheduleStatus `json:"status"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}

type TestScheduleInput struct {
	TestConfigID string       `json:"test_config_id"`
	Type         ScheduleType `json:"schedule_type"`
	StartAt      string       `json:"start_at"` // Local wall time: YYYY-MM-DDTHH:mm
	TimeZone     string       `json:"time_zone"`
	Weekdays     []int        `json:"weekdays,omitempty"` // ISO weekday: Monday=1 ... Sunday=7
	EndDate      *string      `json:"end_date,omitempty"` // Local date: YYYY-MM-DD, inclusive
}

type ScheduleExecution struct {
	ID                string    `json:"id"`
	ScheduleID        string    `json:"schedule_id"`
	JobID             *string   `json:"job_id,omitempty"`
	ScheduledFor      time.Time `json:"scheduled_for"`
	ActualExecutionAt time.Time `json:"actual_execution_at"`
	Status            string    `json:"status"`
	FailureReason     string    `json:"failure_reason,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
}

var ErrInvalidSchedule = errors.New("invalid schedule")

// NormalizeScheduleInput validates calendar data and resolves the first local
// wall-clock occurrence. Ambiguous fall-back times use their first occurrence;
// nonexistent spring-forward times shift to the first valid minute that day.
func NormalizeScheduleInput(in TestScheduleInput, userID string, now time.Time) (TestSchedule, error) {
	loc, err := time.LoadLocation(strings.TrimSpace(in.TimeZone))
	if err != nil {
		return TestSchedule{}, fmt.Errorf("%w: time_zone must be a valid IANA timezone", ErrInvalidSchedule)
	}
	in.TimeZone = strings.TrimSpace(in.TimeZone)
	switch in.Type {
	case ScheduleOnce, ScheduleDaily, ScheduleWeekly, ScheduleMonthly:
	default:
		return TestSchedule{}, fmt.Errorf("%w: schedule_type must be ONCE, DAILY, WEEKLY, or MONTHLY", ErrInvalidSchedule)
	}
	start, err := time.Parse("2006-01-02T15:04", in.StartAt)
	if err != nil {
		return TestSchedule{}, fmt.Errorf("%w: start_at must use YYYY-MM-DDTHH:mm local time", ErrInvalidSchedule)
	}
	clock := start.Format("15:04")
	first, err := resolveWallTime(start.Year(), start.Month(), start.Day(), start.Hour(), start.Minute(), loc)
	if err != nil {
		return TestSchedule{}, fmt.Errorf("%w: cannot resolve start_at in timezone", ErrInvalidSchedule)
	}
	if !first.After(now) {
		return TestSchedule{}, fmt.Errorf("%w: start_at must be in the future", ErrInvalidSchedule)
	}
	weekdays := append([]int(nil), in.Weekdays...)
	if in.Type == ScheduleWeekly {
		if len(weekdays) == 0 {
			weekdays = []int{int(first.In(loc).Weekday()+6)%7 + 1}
		}
		seen := map[int]bool{}
		for _, day := range weekdays {
			if day < 1 || day > 7 || seen[day] {
				return TestSchedule{}, fmt.Errorf("%w: weekdays must be unique ISO weekdays from 1 to 7", ErrInvalidSchedule)
			}
			seen[day] = true
		}
	} else if len(weekdays) > 0 {
		return TestSchedule{}, fmt.Errorf("%w: weekdays are only valid for WEEKLY schedules", ErrInvalidSchedule)
	}
	var endDate *string
	if in.EndDate != nil {
		parsed, parseErr := time.Parse("2006-01-02", *in.EndDate)
		if parseErr != nil {
			return TestSchedule{}, fmt.Errorf("%w: end_date must use YYYY-MM-DD", ErrInvalidSchedule)
		}
		startLocal := first.In(loc)
		if parsed.Before(time.Date(startLocal.Year(), startLocal.Month(), startLocal.Day(), 0, 0, 0, 0, time.UTC)) {
			return TestSchedule{}, fmt.Errorf("%w: end_date must not be before start_at", ErrInvalidSchedule)
		}
		end := parsed.Format("2006-01-02")
		endDate = &end
	}
	return TestSchedule{UserID: userID, TestConfigID: strings.TrimSpace(in.TestConfigID), Type: in.Type, StartAt: first.UTC(), LocalTime: clock, TimeZone: in.TimeZone, Weekdays: weekdays, EndDate: endDate, Status: ScheduleEnabled}, nil
}

// NextScheduleOccurrence returns the first recurrence strictly after after.
// Monthly dates beyond a month's length run on that month's final day.
func NextScheduleOccurrence(s TestSchedule, after time.Time) (*time.Time, error) {
	loc, err := time.LoadLocation(s.TimeZone)
	if err != nil {
		return nil, fmt.Errorf("invalid timezone: %w", err)
	}
	clockParts := strings.Split(s.LocalTime, ":")
	if len(clockParts) != 2 {
		return nil, ErrInvalidSchedule
	}
	hour, e1 := strconv.Atoi(clockParts[0])
	minute, e2 := strconv.Atoi(clockParts[1])
	if e1 != nil || e2 != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return nil, ErrInvalidSchedule
	}
	startLocal := s.StartAt.In(loc)
	afterLocal := after.In(loc)
	consider := func(y int, m time.Month, d int) (*time.Time, bool, error) {
		candidate, err := resolveWallTime(y, m, d, hour, minute, loc)
		if err != nil {
			return nil, false, err
		}
		if candidate.Before(s.StartAt) || !candidate.After(after) {
			return nil, false, nil
		}
		local := candidate.In(loc)
		if s.EndDate != nil && local.Format("2006-01-02") > *s.EndDate {
			return nil, true, nil
		}
		utc := candidate.UTC()
		return &utc, true, nil
	}
	switch s.Type {
	case ScheduleOnce:
		if s.StartAt.After(after) {
			local := s.StartAt.In(loc)
			if s.EndDate == nil || local.Format("2006-01-02") <= *s.EndDate {
				t := s.StartAt.UTC()
				return &t, nil
			}
		}
		return nil, nil
	case ScheduleDaily:
		base := afterLocal
		if base.Before(startLocal) {
			base = startLocal
		}
		for i := 0; i < 3; i++ {
			d := time.Date(base.Year(), base.Month(), base.Day()+i, 12, 0, 0, 0, loc)
			if v, ok, err := consider(d.Year(), d.Month(), d.Day()); err != nil {
				return nil, err
			} else if v != nil {
				return v, nil
			} else if ok {
				return nil, nil
			}
		}
	case ScheduleWeekly:
		allowed := map[int]bool{}
		for _, day := range s.Weekdays {
			allowed[day] = true
		}
		if len(allowed) == 0 {
			allowed[int(startLocal.Weekday()+6)%7+1] = true
		}
		base := afterLocal
		if base.Before(startLocal) {
			base = startLocal
		}
		for i := 0; i < 15; i++ {
			d := time.Date(base.Year(), base.Month(), base.Day()+i, 12, 0, 0, 0, loc)
			iso := int(d.Weekday()+6)%7 + 1
			if allowed[iso] {
				if v, ok, err := consider(d.Year(), d.Month(), d.Day()); err != nil {
					return nil, err
				} else if v != nil {
					return v, nil
				} else if ok {
					return nil, nil
				}
			}
		}
	case ScheduleMonthly:
		base := afterLocal
		if base.Before(startLocal) {
			base = startLocal
		}
		day := startLocal.Day()
		for i := 0; i < 3; i++ {
			monthDate := time.Date(base.Year(), base.Month()+time.Month(i), 1, 12, 0, 0, 0, loc)
			last := time.Date(monthDate.Year(), monthDate.Month()+1, 0, 12, 0, 0, 0, loc).Day()
			d := day
			if d > last {
				d = last
			}
			if v, ok, err := consider(monthDate.Year(), monthDate.Month(), d); err != nil {
				return nil, err
			} else if v != nil {
				return v, nil
			} else if ok {
				return nil, nil
			}
		}
	default:
		return nil, ErrInvalidSchedule
	}
	return nil, nil
}

func resolveWallTime(year int, month time.Month, day, hour, minute int, loc *time.Location) (time.Time, error) {
	naive := time.Date(year, month, day, hour, minute, 0, 0, time.UTC)
	target := hour*60 + minute
	var exact []time.Time
	var shifted time.Time
	shiftedMinute := 24*60 + 1
	for delta := -18 * time.Hour; delta <= 18*time.Hour; delta += time.Minute {
		instant := naive.Add(delta)
		local := instant.In(loc)
		if local.Year() != year || local.Month() != month || local.Day() != day || local.Second() != 0 {
			continue
		}
		localMinute := local.Hour()*60 + local.Minute()
		if localMinute == target {
			exact = append(exact, instant)
		} else if localMinute > target && localMinute < shiftedMinute {
			shiftedMinute = localMinute
			shifted = instant
		}
	}
	if len(exact) > 0 {
		best := exact[0]
		for _, candidate := range exact[1:] {
			if candidate.Before(best) {
				best = candidate
			}
		}
		return best, nil
	}
	if !shifted.IsZero() {
		return shifted, nil
	}
	return time.Time{}, ErrInvalidSchedule
}
