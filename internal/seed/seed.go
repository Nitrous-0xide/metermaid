// Package seed populates the local store with deterministic demo accounts and
// quota snapshots for trying the CLI without real credentials.
package seed

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nitrous/metermaid/internal/domain"
	"github.com/nitrous/metermaid/internal/store"
)

// ErrNotEmpty is returned when seeding without reset on a non-empty database.
var ErrNotEmpty = errors.New("database already contains accounts; rerun with --reset to replace them")

type demoAccount struct {
	vendor        domain.Vendor
	label         string
	capUSD        float64
	spendTodayUSD float64
	fiveHourUsed  float64
	fiveHourLimit float64
	fiveHourStart time.Duration // relative to now
	fiveHourReset time.Duration // relative to now
	monthlyUsed   float64
	monthlyLimit  float64
}

// Demo populates the store with demo accounts and snapshots anchored to now.
// If reset is true, existing accounts and snapshots are removed first.
func Demo(ctx context.Context, st *store.Store, now time.Time, reset bool) ([]domain.ProviderAccount, error) {
	now = now.UTC()
	if reset {
		if err := st.Reset(ctx); err != nil {
			return nil, err
		}
	} else {
		existing, err := st.ListAccounts(ctx)
		if err != nil {
			return nil, err
		}
		if len(existing) > 0 {
			return nil, ErrNotEmpty
		}
	}

	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	monthReset := monthStart.AddDate(0, 1, 0)

	demos := []demoAccount{
		{
			vendor: domain.VendorAnthropic, label: "claude-work", capUSD: 25.00, spendTodayUSD: 6.35,
			fiveHourUsed: 640000, fiveHourLimit: 1000000,
			fiveHourStart: -2 * time.Hour, fiveHourReset: 3 * time.Hour,
			monthlyUsed: 6400000, monthlyLimit: 12000000,
		},
		{
			vendor: domain.VendorAnthropic, label: "claude-personal", capUSD: 10.00, spendTodayUSD: 1.90,
			fiveHourUsed: 120000, fiveHourLimit: 1000000,
			fiveHourStart: -1 * time.Hour, fiveHourReset: 4 * time.Hour,
			monthlyUsed: 1200000, monthlyLimit: 6000000,
		},
		{
			vendor: domain.VendorOpenAI, label: "codex-team", capUSD: 30.00, spendTodayUSD: 31.50,
			fiveHourUsed: 760000, fiveHourLimit: 800000,
			fiveHourStart: -4 * time.Hour, fiveHourReset: 1 * time.Hour,
			monthlyUsed: 4100000, monthlyLimit: 10000000,
		},
		{
			vendor: domain.VendorOpenAI, label: "playground", capUSD: 5.00, spendTodayUSD: 0.80,
			fiveHourUsed: 100000, fiveHourLimit: 500000,
			fiveHourStart: -2 * time.Hour, fiveHourReset: 3 * time.Hour,
			monthlyUsed: 2000000, monthlyLimit: 8000000,
		},
	}

	accounts := make([]domain.ProviderAccount, 0, len(demos))
	for _, d := range demos {
		acct, err := st.UpsertAccount(ctx, d.vendor, d.label, d.capUSD)
		if err != nil {
			return nil, fmt.Errorf("seed account %s/%s: %w", d.vendor, d.label, err)
		}
		windows := []domain.QuotaWindow{
			{
				Name:     "5h",
				Used:     d.fiveHourUsed,
				Limit:    d.fiveHourLimit,
				StartsAt: now.Add(d.fiveHourStart),
				ResetsAt: now.Add(d.fiveHourReset),
				Unit:     "tokens",
			},
			{
				Name:     "monthly",
				Used:     d.monthlyUsed,
				Limit:    d.monthlyLimit,
				StartsAt: monthStart,
				ResetsAt: monthReset,
				Unit:     "tokens",
			},
		}
		if err := st.SaveSnapshot(ctx, acct.ID, now, d.spendTodayUSD, windows); err != nil {
			return nil, fmt.Errorf("seed snapshot %s/%s: %w", d.vendor, d.label, err)
		}
		accounts = append(accounts, acct)
	}
	return st.ListAccounts(ctx)
}
