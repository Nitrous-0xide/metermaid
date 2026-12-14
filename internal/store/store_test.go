package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/nitrous/metermaid/internal/domain"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "metermaid.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestAccountLifecycleAndCaps(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)

	acct, err := st.CreateAccount(ctx, domain.VendorAnthropic, "claude-work", 25)
	if err != nil {
		t.Fatalf("CreateAccount() error = %v", err)
	}
	if acct.ID == 0 || acct.Key() != "anthropic/claude-work" || acct.SpendCap.DailyUSD != 25 {
		t.Fatalf("unexpected account: %+v", acct)
	}

	if _, err := st.CreateAccount(ctx, domain.VendorAnthropic, "claude-work", 10); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate CreateAccount() error = %v, want ErrConflict", err)
	}
	if _, err := st.CreateAccount(ctx, domain.VendorAnthropic, "  ", 0); err == nil {
		t.Fatal("CreateAccount() with empty label should fail")
	}
	if _, err := st.CreateAccount(ctx, domain.Vendor("copilot"), "x", 0); err == nil {
		t.Fatal("CreateAccount() with unsupported vendor should fail")
	}
	if _, err := st.CreateAccount(ctx, domain.VendorAnthropic, "bad-cap", -1); err == nil {
		t.Fatal("CreateAccount() with negative cap should fail")
	}

	if err := st.SetSpendCap(ctx, domain.VendorAnthropic, "claude-work", 40.5); err != nil {
		t.Fatalf("SetSpendCap() error = %v", err)
	}
	updated, err := st.GetAccount(ctx, domain.VendorAnthropic, "claude-work")
	if err != nil {
		t.Fatalf("GetAccount() error = %v", err)
	}
	if updated.SpendCap.DailyUSD != 40.5 {
		t.Fatalf("spend cap = %v, want 40.5", updated.SpendCap.DailyUSD)
	}
	if err := st.SetSpendCap(ctx, domain.VendorAnthropic, "missing", 5); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetSpendCap(missing) error = %v, want ErrNotFound", err)
	}
	if err := st.SetSpendCap(ctx, domain.VendorAnthropic, "claude-work", -5); err == nil {
		t.Fatal("SetSpendCap(negative) should fail")
	}

	upserted, err := st.UpsertAccount(ctx, domain.VendorOpenAI, "codex", 30)
	if err != nil {
		t.Fatalf("UpsertAccount() error = %v", err)
	}
	upserted, err = st.UpsertAccount(ctx, domain.VendorOpenAI, "codex", 35)
	if err != nil {
		t.Fatalf("UpsertAccount() update error = %v", err)
	}
	if upserted.SpendCap.DailyUSD != 35 || upserted.ID == 0 {
		t.Fatalf("unexpected upserted account: %+v", upserted)
	}

	list, err := st.ListAccounts(ctx)
	if err != nil {
		t.Fatalf("ListAccounts() error = %v", err)
	}
	if len(list) != 2 || list[0].Key() != "anthropic/claude-work" || list[1].Key() != "openai/codex" {
		t.Fatalf("unexpected account list: %+v", list)
	}
}

func TestSnapshotsLatestAndHistory(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	acct, err := st.CreateAccount(ctx, domain.VendorAnthropic, "claude-work", 25)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)
	t1 := now.Add(-2 * time.Hour)
	t2 := now

	w1 := []domain.QuotaWindow{
		{Name: "monthly", Used: 5000, Limit: 100000, StartsAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), ResetsAt: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), Unit: "tokens"},
		{Name: "5h", Used: 100, Limit: 1000, StartsAt: t1.Add(-1 * time.Hour), ResetsAt: t1.Add(4 * time.Hour), Unit: "tokens"},
	}
	if err := st.SaveSnapshot(ctx, acct.ID, t1, 3.25, w1); err != nil {
		t.Fatalf("SaveSnapshot(t1) error = %v", err)
	}

	w2 := []domain.QuotaWindow{
		{Name: "5h", Used: 600, Limit: 1000, StartsAt: t2.Add(-3 * time.Hour), ResetsAt: t2.Add(2 * time.Hour), Unit: "tokens"},
		{Name: "monthly", Used: 6000, Limit: 100000, StartsAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), ResetsAt: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), Unit: "tokens"},
	}
	if err := st.SaveSnapshot(ctx, acct.ID, t2, 7.10, w2); err != nil {
		t.Fatalf("SaveSnapshot(t2) error = %v", err)
	}

	got, err := st.GetAccount(ctx, domain.VendorAnthropic, "claude-work")
	if err != nil {
		t.Fatalf("GetAccount() error = %v", err)
	}
	if len(got.Windows) != 2 {
		t.Fatalf("windows len = %d, want 2", len(got.Windows))
	}
	if got.Windows[0].Name != "5h" || got.Windows[0].Used != 600 {
		t.Fatalf("latest 5h window = %+v, want used=600", got.Windows[0])
	}
	if got.Windows[1].Name != "monthly" || got.Windows[1].Used != 6000 {
		t.Fatalf("latest monthly window = %+v, want used=6000", got.Windows[1])
	}
	if got.SpendTodayUSD != 7.10 {
		t.Fatalf("SpendTodayUSD = %v, want 7.10", got.SpendTodayUSD)
	}

	hist, err := st.History(ctx, acct.ID, "5h")
	if err != nil {
		t.Fatalf("History() error = %v", err)
	}
	if len(hist) != 2 {
		t.Fatalf("history len = %d, want 2", len(hist))
	}
	if hist[0].Window.Used != 100 || hist[1].Window.Used != 600 {
		t.Fatalf("unexpected history usage: %+v", hist)
	}
	if hist[0].FetchedAt.Sub(t1) != 0 || hist[1].CostTodayUSD != 7.10 {
		t.Fatalf("unexpected history metadata: %+v", hist)
	}

	if err := st.SaveSnapshot(ctx, acct.ID, t2, 1, nil); err == nil {
		t.Fatal("SaveSnapshot() with no windows should fail")
	}
	if err := st.SaveSnapshot(ctx, acct.ID, t2, 1, []domain.QuotaWindow{{Name: "5h", Used: 1, Limit: 0, ResetsAt: t2}}); err == nil {
		t.Fatal("SaveSnapshot() with invalid window should fail")
	}
}

func TestDeleteAndResetCascade(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	a, _ := st.CreateAccount(ctx, domain.VendorAnthropic, "a", 0)
	b, _ := st.CreateAccount(ctx, domain.VendorOpenAI, "b", 0)
	now := time.Now().UTC().Add(time.Hour)
	win := []domain.QuotaWindow{{Name: "5h", Used: 1, Limit: 10, StartsAt: now.Add(-time.Hour), ResetsAt: now, Unit: "tokens"}}
	if err := st.SaveSnapshot(ctx, a.ID, now, 1, win); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSnapshot(ctx, b.ID, now, 1, win); err != nil {
		t.Fatal(err)
	}

	if err := st.DeleteAccount(ctx, domain.VendorAnthropic, "a"); err != nil {
		t.Fatalf("DeleteAccount() error = %v", err)
	}
	if err := st.DeleteAccount(ctx, domain.VendorAnthropic, "a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second DeleteAccount() error = %v, want ErrNotFound", err)
	}
	history, err := st.History(ctx, a.ID, "5h")
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 0 {
		t.Fatalf("snapshots not cascaded: %+v", history)
	}

	if err := st.Reset(ctx); err != nil {
		t.Fatalf("Reset() error = %v", err)
	}
	list, err := st.ListAccounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("accounts remain after Reset: %+v", list)
	}
}

func TestMemoryStore(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open(:memory:) error = %v", err)
	}
	defer st.Close()
	if _, err := st.CreateAccount(context.Background(), domain.VendorOpenAI, "mem", 0); err != nil {
		t.Fatalf("CreateAccount() error = %v", err)
	}
}
