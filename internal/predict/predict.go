// Package predict projects quota exhaustion and mid-task runout risk from a
// window's usage, elapsed time, and reset time.
package predict

import (
	"time"

	"github.com/nitrous/metermaid/internal/domain"
)

// Forecast is the burn-rate projection for one quota window.
type Forecast struct {
	Now                    time.Time
	Elapsed                time.Duration
	ResetIn                time.Duration
	Utilization            float64
	Remaining              float64
	BurnRatePerHour        float64
	ExhaustsAt             time.Time
	TimeToExhaustion       time.Duration
	ExhaustedAlready       bool
	WillExhaustBeforeReset bool
	ProjectedUsedAtReset   float64
}

// ForecastWindow predicts when a quota window will be exhausted if the current
// burn rate continues until the window resets.
//
// Burn rate is computed as used / elapsed_hours. Windows with no elapsed time
// or no usage have a zero burn rate and are never projected to exhaust.
func ForecastWindow(w domain.QuotaWindow, now time.Time) Forecast {
	now = now.UTC()
	f := Forecast{
		Now:         now,
		Utilization: w.Utilization(),
		Remaining:   w.Remaining(),
		ResetIn:     w.ResetsAt.Sub(now),
	}
	if !w.StartsAt.IsZero() {
		f.Elapsed = now.Sub(w.StartsAt)
		if f.Elapsed > 0 && w.Used > 0 {
			f.BurnRatePerHour = w.Used / f.Elapsed.Hours()
		}
	}

	// Project usage at reset assuming the current burn rate continues.
	if f.ResetIn > 0 {
		f.ProjectedUsedAtReset = w.Used + f.BurnRatePerHour*f.ResetIn.Hours()
	} else {
		f.ProjectedUsedAtReset = w.Used
	}

	if w.Limit > 0 && w.Used >= w.Limit {
		f.ExhaustedAlready = true
		f.ExhaustsAt = now
		f.WillExhaustBeforeReset = now.Before(w.ResetsAt)
		return f
	}

	if f.BurnRatePerHour <= 0 {
		return f
	}

	hoursToExhaustion := f.Remaining / f.BurnRatePerHour
	f.TimeToExhaustion = time.Duration(hoursToExhaustion * float64(time.Hour))
	f.ExhaustsAt = now.Add(f.TimeToExhaustion)
	f.WillExhaustBeforeReset = f.ExhaustsAt.Before(w.ResetsAt)
	return f
}

// TaskProjection describes whether an agent task of a given duration is
// expected to hit the quota limit (or a reset) before it finishes.
type TaskProjection struct {
	TaskDuration        time.Duration
	TaskEndsAt          time.Time
	Forecast            Forecast
	ProjectedUsedAtEnd  float64
	ExhaustsDuringTask  bool
	ResetBeforeTaskEnds bool
	RunOutMidTask       bool
}

// CheckTask warns when the current window is projected to run out before the
// task completes. An exhaustion projected after the window reset is ignored
// because the window replenishes at reset.
func CheckTask(w domain.QuotaWindow, now time.Time, taskDuration time.Duration) TaskProjection {
	now = now.UTC()
	f := ForecastWindow(w, now)
	tp := TaskProjection{
		TaskDuration:       taskDuration,
		TaskEndsAt:         now.Add(taskDuration),
		Forecast:           f,
		ProjectedUsedAtEnd: w.Used + f.BurnRatePerHour*taskDuration.Hours(),
	}
	if !w.ResetsAt.IsZero() {
		tp.ResetBeforeTaskEnds = w.ResetsAt.Before(tp.TaskEndsAt)
	}
	if taskDuration <= 0 {
		return tp
	}

	if f.ExhaustedAlready {
		tp.RunOutMidTask = true
		return tp
	}
	if f.WillExhaustBeforeReset && !f.ExhaustsAt.IsZero() && !f.ExhaustsAt.After(tp.TaskEndsAt) {
		tp.ExhaustsDuringTask = true
		tp.RunOutMidTask = true
	}
	return tp
}
