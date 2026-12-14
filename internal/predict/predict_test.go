package predict

import (
	"math"
	"testing"
	"time"

	"github.com/nitrous/metermaid/internal/domain"
)

func approx(a, b float64) bool {
	if a == b {
		return true
	}
	scale := math.Max(1, math.Max(math.Abs(a), math.Abs(b)))
	return math.Abs(a-b) <= 1e-9*scale
}

func TestForecastWindow(t *testing.T) {
	now := time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)

	tests := []struct {
		name                 string
		window               domain.QuotaWindow
		wantBurn             float64
		wantRemaining        float64
		wantTTE              time.Duration
		wantExhaustedAlready bool
		wantWillExhaust      bool
		wantProjectedAtReset float64
		wantExhaustsAt       time.Time
	}{
		{
			name: "exhausts before reset",
			window: domain.QuotaWindow{
				Name: "5h", Used: 750, Limit: 1000,
				StartsAt: now.Add(-3 * time.Hour), ResetsAt: now.Add(2 * time.Hour),
			},
			wantBurn:             250,
			wantRemaining:        250,
			wantTTE:              time.Hour,
			wantWillExhaust:      true,
			wantProjectedAtReset: 1250,
			wantExhaustsAt:       now.Add(time.Hour),
		},
		{
			name: "safe until reset",
			window: domain.QuotaWindow{
				Name: "5h", Used: 100, Limit: 1000,
				StartsAt: now.Add(-2 * time.Hour), ResetsAt: now.Add(3 * time.Hour),
			},
			wantBurn:             50,
			wantRemaining:        900,
			wantTTE:              18 * time.Hour,
			wantWillExhaust:      false,
			wantProjectedAtReset: 250,
			wantExhaustsAt:       now.Add(18 * time.Hour),
		},
		{
			name: "exhaustion after reset is not a risk",
			window: domain.QuotaWindow{
				Name: "5h", Used: 300, Limit: 1000,
				StartsAt: now.Add(-3 * time.Hour), ResetsAt: now.Add(time.Hour),
			},
			wantBurn:             100,
			wantRemaining:        700,
			wantTTE:              7 * time.Hour,
			wantWillExhaust:      false,
			wantProjectedAtReset: 400,
			wantExhaustsAt:       now.Add(7 * time.Hour),
		},
		{
			name: "already exhausted at limit",
			window: domain.QuotaWindow{
				Name: "5h", Used: 1000, Limit: 1000,
				StartsAt: now.Add(-time.Hour), ResetsAt: now.Add(time.Hour),
			},
			wantBurn:             1000,
			wantRemaining:        0,
			wantExhaustedAlready: true,
			wantWillExhaust:      true,
			wantProjectedAtReset: 2000,
			wantExhaustsAt:       now,
		},
		{
			name: "over limit clamps remaining to zero",
			window: domain.QuotaWindow{
				Name: "monthly", Used: 1200, Limit: 1000,
				StartsAt: now.Add(-10 * 24 * time.Hour), ResetsAt: now.Add(10 * 24 * time.Hour),
			},
			wantBurn:             5,
			wantRemaining:        0,
			wantExhaustedAlready: true,
			wantWillExhaust:      true,
			wantProjectedAtReset: 2400,
			wantExhaustsAt:       now,
		},
		{
			name: "zero elapsed has no burn rate",
			window: domain.QuotaWindow{
				Name: "5h", Used: 100, Limit: 1000,
				StartsAt: now, ResetsAt: now.Add(5 * time.Hour),
			},
			wantBurn:             0,
			wantRemaining:        900,
			wantProjectedAtReset: 100,
		},
		{
			name: "zero usage has no burn rate",
			window: domain.QuotaWindow{
				Name: "5h", Used: 0, Limit: 1000,
				StartsAt: now.Add(-time.Hour), ResetsAt: now.Add(4 * time.Hour),
			},
			wantBurn:             0,
			wantRemaining:        1000,
			wantProjectedAtReset: 0,
		},
		{
			name: "missing start time has no burn rate",
			window: domain.QuotaWindow{
				Name: "monthly", Used: 500, Limit: 1000,
				ResetsAt: now.Add(24 * time.Hour),
			},
			wantBurn:             0,
			wantRemaining:        500,
			wantProjectedAtReset: 500,
		},
		{
			name: "reset already passed does not project growth",
			window: domain.QuotaWindow{
				Name: "5h", Used: 500, Limit: 1000,
				StartsAt: now.Add(-6 * time.Hour), ResetsAt: now.Add(-time.Hour),
			},
			wantBurn:             500.0 / 6.0,
			wantRemaining:        500,
			wantTTE:              6 * time.Hour,
			wantWillExhaust:      false,
			wantProjectedAtReset: 500,
			wantExhaustsAt:       now.Add(6 * time.Hour),
		},
		{
			name: "fractional elapsed hours",
			window: domain.QuotaWindow{
				Name: "5h", Used: 250, Limit: 1000,
				StartsAt: now.Add(-30 * time.Minute), ResetsAt: now.Add(90 * time.Minute),
			},
			wantBurn:             500,
			wantRemaining:        750,
			wantTTE:              90 * time.Minute,
			wantWillExhaust:      false,
			wantProjectedAtReset: 1000,
			wantExhaustsAt:       now.Add(90 * time.Minute),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ForecastWindow(tt.window, now)
			if !approx(got.BurnRatePerHour, tt.wantBurn) {
				t.Errorf("BurnRatePerHour = %v, want %v", got.BurnRatePerHour, tt.wantBurn)
			}
			if !approx(got.Remaining, tt.wantRemaining) {
				t.Errorf("Remaining = %v, want %v", got.Remaining, tt.wantRemaining)
			}
			if got.TimeToExhaustion != tt.wantTTE {
				t.Errorf("TimeToExhaustion = %v, want %v", got.TimeToExhaustion, tt.wantTTE)
			}
			if got.ExhaustedAlready != tt.wantExhaustedAlready {
				t.Errorf("ExhaustedAlready = %v, want %v", got.ExhaustedAlready, tt.wantExhaustedAlready)
			}
			if got.WillExhaustBeforeReset != tt.wantWillExhaust {
				t.Errorf("WillExhaustBeforeReset = %v, want %v", got.WillExhaustBeforeReset, tt.wantWillExhaust)
			}
			if !approx(got.ProjectedUsedAtReset, tt.wantProjectedAtReset) {
				t.Errorf("ProjectedUsedAtReset = %v, want %v", got.ProjectedUsedAtReset, tt.wantProjectedAtReset)
			}
			if !got.ExhaustsAt.Equal(tt.wantExhaustsAt) {
				t.Errorf("ExhaustsAt = %v, want %v", got.ExhaustsAt, tt.wantExhaustsAt)
			}
		})
	}
}

func TestCheckTask(t *testing.T) {
	now := time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)

	exhaustsInOneHour := domain.QuotaWindow{
		Name: "5h", Used: 750, Limit: 1000,
		StartsAt: now.Add(-3 * time.Hour), ResetsAt: now.Add(2 * time.Hour),
	}
	exhaustsAfterReset := domain.QuotaWindow{
		Name: "5h", Used: 300, Limit: 1000,
		StartsAt: now.Add(-3 * time.Hour), ResetsAt: now.Add(time.Hour),
	}
	alreadyExhausted := domain.QuotaWindow{
		Name: "5h", Used: 1000, Limit: 1000,
		StartsAt: now.Add(-time.Hour), ResetsAt: now.Add(time.Hour),
	}

	tests := []struct {
		name            string
		window          domain.QuotaWindow
		task            time.Duration
		wantRunOut      bool
		wantExhaustsIn  bool
		wantResetBefore bool
		wantProjected   float64
	}{
		{
			name:          "task finishes before exhaustion",
			window:        exhaustsInOneHour,
			task:          30 * time.Minute,
			wantRunOut:    false,
			wantProjected: 875,
		},
		{
			name:           "task runs past exhaustion",
			window:         exhaustsInOneHour,
			task:           2 * time.Hour,
			wantRunOut:     true,
			wantExhaustsIn: true,
			wantProjected:  1250,
		},
		{
			name:           "task ends exactly at exhaustion",
			window:         exhaustsInOneHour,
			task:           time.Hour,
			wantRunOut:     true,
			wantExhaustsIn: true,
			wantProjected:  1000,
		},
		{
			name:            "window resets before exhaustion",
			window:          exhaustsAfterReset,
			task:            2 * time.Hour,
			wantRunOut:      false,
			wantResetBefore: true,
			wantProjected:   500,
		},
		{
			name:          "already exhausted",
			window:        alreadyExhausted,
			task:          30 * time.Minute,
			wantRunOut:    true,
			wantProjected: 1500,
		},
		{
			name:          "zero duration task is never mid-task",
			window:        alreadyExhausted,
			task:          0,
			wantRunOut:    false,
			wantProjected: 1000,
		},
		{
			name:            "long task spans reset before exhaustion",
			window:          exhaustsInOneHour,
			task:            10 * time.Hour,
			wantRunOut:      true,
			wantExhaustsIn:  true,
			wantResetBefore: true,
			wantProjected:   3250,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CheckTask(tt.window, now, tt.task)
			if got.RunOutMidTask != tt.wantRunOut {
				t.Errorf("RunOutMidTask = %v, want %v", got.RunOutMidTask, tt.wantRunOut)
			}
			if got.ExhaustsDuringTask != tt.wantExhaustsIn {
				t.Errorf("ExhaustsDuringTask = %v, want %v", got.ExhaustsDuringTask, tt.wantExhaustsIn)
			}
			if got.ResetBeforeTaskEnds != tt.wantResetBefore {
				t.Errorf("ResetBeforeTaskEnds = %v, want %v", got.ResetBeforeTaskEnds, tt.wantResetBefore)
			}
			if !approx(got.ProjectedUsedAtEnd, tt.wantProjected) {
				t.Errorf("ProjectedUsedAtEnd = %v, want %v", got.ProjectedUsedAtEnd, tt.wantProjected)
			}
			if !got.TaskEndsAt.Equal(now.Add(tt.task)) {
				t.Errorf("TaskEndsAt = %v, want %v", got.TaskEndsAt, now.Add(tt.task))
			}
		})
	}
}
