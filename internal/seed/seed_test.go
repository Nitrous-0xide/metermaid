package seed

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nitrous/metermaid/internal/store"
)

func TestDemo(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)
	accounts, err := Demo(ctx, st, now, false)
	if err != nil {
		t.Fatalf("Demo() error = %v", err)
	}
	if len(accounts) != 4 {
		t.Fatalf("seeded %d accounts, want 4", len(accounts))
	}
	byKey := make(map[string]struct {
		windows int
		spend   float64
		cap     float64
	})
	for _, a := range accounts {
		byKey[a.Key()] = struct {
			windows int
			spend   float64
			cap     float64
		}{len(a.Windows), a.SpendTodayUSD, a.SpendCap.DailyUSD}
	}
	if got := byKey["anthropic/claude-work"]; got.windows != 2 || got.spend != 6.35 || got.cap != 25 {
		t.Errorf("anthropic/claude-work = %+v", got)
	}
	if got := byKey["openai/codex-team"]; got.windows != 2 || got.spend != 31.50 || got.cap != 30 {
		t.Errorf("openai/codex-team = %+v", got)
	}
	if _, ok := byKey["openai/playground"]; !ok {
		t.Errorf("missing openai/playground in %v", byKey)
	}

	// A second seed without reset must refuse to overwrite.
	if _, err := Demo(ctx, st, now, false); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("second Demo() error = %v, want ErrNotEmpty", err)
	}
	// With reset it replaces the data and stays at four accounts.
	again, err := Demo(ctx, st, now, true)
	if err != nil {
		t.Fatalf("Demo(reset) error = %v", err)
	}
	if len(again) != 4 {
		t.Fatalf("reseeded %d accounts, want 4", len(again))
	}
}
