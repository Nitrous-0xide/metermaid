package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nitrous/metermaid/internal/domain"
)

func runCLI(t *testing.T, env map[string]string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	lookup := func(key string) string { return env[key] }
	code := Run(context.Background(), args, &stdout, &stderr, lookup)
	return code, stdout.String(), stderr.String()
}

func TestAddCapStatusFlow(t *testing.T) {
	db := filepath.Join(t.TempDir(), "metermaid.db")
	env := map[string]string{}

	code, out, errOut := runCLI(t, env, "--db", db, "add", "anthropic", "work")
	if code != 0 || !strings.Contains(out, "Added anthropic/work") {
		t.Fatalf("add = %d, out=%q, err=%q", code, out, errOut)
	}
	code, _, errOut = runCLI(t, env, "--db", db, "add", "anthropic", "work")
	if code != 1 || !strings.Contains(errOut, "already exists") {
		t.Fatalf("duplicate add = %d, err=%q", code, errOut)
	}
	code, out, errOut = runCLI(t, env, "--db", db, "add", "openai", "codex", "--cap", "12.5")
	if code != 0 || !strings.Contains(out, "daily cap $12.50") {
		t.Fatalf("add with cap = %d, out=%q, err=%q", code, out, errOut)
	}
	code, _, errOut = runCLI(t, env, "--db", db, "add", "copilot", "x")
	if code != 2 || !strings.Contains(errOut, "unsupported vendor") {
		t.Fatalf("add unsupported vendor = %d, err=%q", code, errOut)
	}

	code, out, errOut = runCLI(t, env, "--db", db, "cap", "anthropic", "work", "25")
	if code != 0 || !strings.Contains(out, "$25.00/day") {
		t.Fatalf("cap = %d, out=%q, err=%q", code, out, errOut)
	}
	code, _, errOut = runCLI(t, env, "--db", db, "cap", "anthropic", "work", "-5")
	if code != 2 || !strings.Contains(errOut, "non-negative") {
		t.Fatalf("negative cap = %d, err=%q", code, errOut)
	}
	code, _, errOut = runCLI(t, env, "--db", db, "cap", "openai", "missing", "3")
	if code != 1 || !strings.Contains(errOut, "not found") {
		t.Fatalf("cap missing account = %d, err=%q", code, errOut)
	}

	code, out, errOut = runCLI(t, env, "--db", db, "status")
	if code != 0 {
		t.Fatalf("status = %d, err=%q", code, errOut)
	}
	for _, want := range []string{"ACCOUNT", "CAP/DAY", "anthropic/work", "openai/codex", "(no data)", "$0.00/$12.50", "no quota snapshot yet"} {
		if !strings.Contains(out, want) {
			t.Errorf("status output missing %q:\n%s", want, out)
		}
	}

	code, out, _ = runCLI(t, env, "--db", db, "cap", "openai", "codex", "0")
	if code != 0 || !strings.Contains(out, "Cleared") {
		t.Fatalf("clear cap = %d, out=%q", code, out)
	}
}

func TestSeedAndStatus(t *testing.T) {
	db := filepath.Join(t.TempDir(), "metermaid.db")
	env := map[string]string{}

	code, out, errOut := runCLI(t, env, "--db", db, "seed")
	if code != 0 || !strings.Contains(out, "Seeded 4 demo accounts") {
		t.Fatalf("seed = %d, out=%q, err=%q", code, out, errOut)
	}
	code, _, errOut = runCLI(t, env, "--db", db, "seed")
	if code != 1 || !strings.Contains(errOut, "--reset") {
		t.Fatalf("second seed = %d, err=%q", code, errOut)
	}
	code, _, errOut = runCLI(t, env, "--db", db, "seed", "--reset")
	if code != 0 {
		t.Fatalf("seed --reset = %d, err=%q", code, errOut)
	}

	code, out, errOut = runCLI(t, env, "--db", db, "status", "--task-minutes", "30")
	if code != 0 {
		t.Fatalf("status = %d, err=%q", code, errOut)
	}
	for _, want := range []string{
		"MeterMaid status -",
		"(task horizon: 30m)",
		"ACCOUNT", "WINDOW", "USED", "LIMIT", "UTIL", "BURN/HR", "RESETS IN", "PROJECTION", "CAP/DAY",
		"anthropic/claude-work", "anthropic/claude-personal", "openai/codex-team", "openai/playground",
		"BEFORE RESET", "$31.50/$30.00 !",
		"CAP   openai/codex-team spent $31.50 today, exceeding $30.00/day cap",
		"BURN  anthropic/claude-work 5h",
		"BURN  openai/codex-team 5h",
		"TASK  openai/codex-team 5h will run out",
		"Headroom now:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("seeded status missing %q:\n%s", want, out)
		}
	}
}

func TestStatusEmpty(t *testing.T) {
	db := filepath.Join(t.TempDir(), "metermaid.db")
	code, out, errOut := runCLI(t, map[string]string{}, "--db", db, "status")
	if code != 0 || !strings.Contains(out, "No accounts configured yet.") {
		t.Fatalf("status empty = %d, out=%q, err=%q", code, out, errOut)
	}
}

func TestRenderStatusDeterministic(t *testing.T) {
	now := time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)
	accounts := []domain.ProviderAccount{{
		Vendor:        domain.VendorAnthropic,
		Label:         "main",
		SpendCap:      domain.SpendCap{DailyUSD: 5},
		SpendTodayUSD: 2,
		Windows: []domain.QuotaWindow{
			{
				Name: "5h", Used: 750, Limit: 1000,
				StartsAt: now.Add(-3 * time.Hour), ResetsAt: now.Add(2 * time.Hour), Unit: "tokens",
			},
			{
				Name: "monthly", Used: 100, Limit: 1000,
				StartsAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
				ResetsAt: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
				Unit:     "tokens",
			},
		},
	}}

	var out bytes.Buffer
	if err := renderStatus(&out, accounts, now, 2*time.Hour); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"MeterMaid status - 2026-12-14 16:00 UTC (task horizon: 2h)",
		"anthropic/main",
		"75%",
		"250/hr",
		"in 1h (BEFORE RESET)",
		"$2.00/$5.00",
		"TASK  anthropic/main 5h will run out ~1h into a 2h task",
		"Headroom now: anthropic/main",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("renderStatus() missing %q:\n%s", want, text)
		}
	}
}

func TestRefresh(t *testing.T) {
	db := filepath.Join(t.TempDir(), "metermaid.db")
	payload := `{
		"windows": {
			"five_hour": {"used_tokens": 640000, "limit_tokens": 1000000, "starts_at": "2026-12-14T15:00:00Z", "resets_at": "2026-12-14T20:00:00Z"},
			"monthly": {"used_tokens": 6250000, "limit_tokens": 12000000, "resets_at": "2027-01-01T00:00:00Z"}
		},
		"spend_usd_today": 6.35
	}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("x-api-key"); got != "fake-token-for-tests" {
			t.Errorf("x-api-key = %q", got)
		}
		if r.URL.Path != "/v1/usage" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(payload))
	}))
	defer server.Close()

	env := map[string]string{}
	code, out, _ := runCLI(t, env, "--db", db, "add", "anthropic", "work")
	if code != 0 || !strings.Contains(out, "Added anthropic/work") {
		t.Fatalf("add failed: %d %q", code, out)
	}

	// No endpoint configured: refresh fails cleanly without touching credentials.
	code, _, errOut := runCLI(t, env, "--db", db, "refresh")
	if code != 1 || !strings.Contains(errOut, "METERMAID_ANTHROPIC_ENDPOINT is not set") {
		t.Fatalf("refresh without endpoint = %d, err=%q", code, errOut)
	}

	env["METERMAID_ANTHROPIC_ENDPOINT"] = server.URL
	env["METERMAID_ANTHROPIC_TOKEN"] = "fake-token-for-tests"
	code, out, errOut = runCLI(t, env, "--db", db, "refresh")
	if code != 0 || !strings.Contains(out, "Refreshed anthropic/work") || !strings.Contains(out, "$6.35 today") {
		t.Fatalf("refresh = %d, out=%q, err=%q", code, out, errOut)
	}
	code, out, errOut = runCLI(t, env, "--db", db, "status")
	if code != 0 || !strings.Contains(out, "anthropic/work") || !strings.Contains(out, "$6.35 (none)") {
		t.Fatalf("status after refresh = %d, out=%q, err=%q", code, out, errOut)
	}

	data, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "fake-token-for-tests") {
		t.Fatal("injected token must never be persisted to SQLite")
	}
}

func TestGlobalFlagsAndHelp(t *testing.T) {
	db := filepath.Join(t.TempDir(), "metermaid.db")
	env := map[string]string{}

	code, out, _ := runCLI(t, env, "--db", db, "version")
	if code != 0 || !strings.Contains(out, Version) {
		t.Fatalf("version = %d, out=%q", code, out)
	}
	code, out, _ = runCLI(t, env, "--version")
	if code != 0 || !strings.Contains(out, "metermaid "+Version) {
		t.Fatalf("--version = %d, out=%q", code, out)
	}
	code, out, _ = runCLI(t, env, "help")
	if code != 0 || !strings.Contains(out, "add <vendor> <label>") {
		t.Fatalf("help = %d, out=%q", code, out)
	}
	code, _, errOut := runCLI(t, env, "--db")
	if code != 2 || !strings.Contains(errOut, "--db requires a path") {
		t.Fatalf("missing --db path = %d, err=%q", code, errOut)
	}
	code, _, errOut = runCLI(t, env, "bogus")
	if code != 2 || !strings.Contains(errOut, "unknown command") {
		t.Fatalf("bogus command = %d, err=%q", code, errOut)
	}
	code, _, _ = runCLI(t, env)
	if code != 2 {
		t.Fatalf("no args = %d, want 2", code)
	}

	// METERMAID_DB is used when --db is omitted.
	env["METERMAID_DB"] = db
	code, out, _ = runCLI(t, env, "status")
	if code != 0 || !strings.Contains(out, "No accounts configured") {
		t.Fatalf("METERMAID_DB status = %d, out=%q", code, out)
	}
	code, out, _ = runCLI(t, map[string]string{"XDG_DATA_HOME": t.TempDir()}, "status")
	// Should not fail; creates the XDG database in the temp directory.
	if code != 0 || !strings.Contains(out, "No accounts configured") {
		t.Fatalf("XDG status = %d, out=%q", code, out)
	}
}

func TestFormatHelpers(t *testing.T) {
	durations := []struct {
		in   time.Duration
		want string
	}{
		{in: -time.Second, want: "0m"},
		{in: 30 * time.Second, want: "<1m"},
		{in: 5 * time.Minute, want: "5m"},
		{in: 90 * time.Minute, want: "1h 30m"},
		{in: 2 * time.Hour, want: "2h"},
		{in: 26 * time.Hour, want: "1d 2h"},
		{in: 48 * time.Hour, want: "2d"},
	}
	for _, tt := range durations {
		if got := humanDuration(tt.in); got != tt.want {
			t.Errorf("humanDuration(%v) = %q, want %q", tt.in, got, tt.want)
		}
	}
	quantities := []struct {
		v    float64
		unit string
		want string
	}{
		{v: 640000, unit: "tokens", want: "640.0k"},
		{v: 1000000, unit: "tokens", want: "1.00M"},
		{v: 1200000000, unit: "tokens", want: "1.20B"},
		{v: 42, unit: "tokens", want: "42"},
		{v: 6.35, unit: "usd", want: "$6.35"},
		{v: 42, unit: "requests", want: "42"},
	}
	for _, tt := range quantities {
		if got := formatQuantity(tt.v, tt.unit); got != tt.want {
			t.Errorf("formatQuantity(%v, %q) = %q, want %q", tt.v, tt.unit, got, tt.want)
		}
	}
	if got := formatBurn(0, "tokens"); got != "-" {
		t.Errorf("formatBurn(0) = %q", got)
	}
	if got := formatBurn(320000, "tokens"); got != "320.0k/hr" {
		t.Errorf("formatBurn(320000) = %q", got)
	}
	if got := formatResetIn(-time.Second); got != "now" {
		t.Errorf("formatResetIn(-1s) = %q", got)
	}
}
