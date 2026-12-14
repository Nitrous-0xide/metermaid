// Package cli implements MeterMaid's command-line interface.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nitrous/metermaid/internal/domain"
	"github.com/nitrous/metermaid/internal/fetcher"
	"github.com/nitrous/metermaid/internal/predict"
	"github.com/nitrous/metermaid/internal/seed"
	"github.com/nitrous/metermaid/internal/store"
)

// Version is the MeterMaid CLI version.
const Version = "0.1.0"

// Env looks up an environment variable. Tests inject a fake implementation.
type Env func(string) string

const usageText = `MeterMaid ` + Version + ` - local AI subscription quota and spend-cap daemon

Usage:
  metermaid [--db PATH] <command> [args]

Commands:
  status [--task-minutes N]        Show quota windows, burn rate, reset countdowns, caps
  add <vendor> <label> [--cap N]   Add an account (vendors: anthropic, openai)
  cap <vendor> <label> <usd/day>   Set a daily spend cap (0 clears it)
  seed [--reset]                   Load deterministic demo accounts and snapshots
  refresh                          Fetch usage using injected METERMAID_<VENDOR>_* env
  version                          Print the version
  help                             Show this help

Global options:
  --db PATH   SQLite database (default: $METERMAID_DB or ~/.local/share/metermaid/metermaid.db)

Refresh environment (never stored in SQLite):
  METERMAID_<VENDOR>_ENDPOINT   Usage endpoint base URL (e.g. https://api.anthropic.com)
  METERMAID_<VENDOR>_TOKEN      Optional bearer/API token sent only in memory
`

// Run executes one CLI command and returns a process exit code.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer, env Env) int {
	if env == nil {
		env = os.Getenv
	}

	dbPath := ""
	for len(args) > 0 {
		arg := args[0]
		switch {
		case arg == "--db":
			if len(args) < 2 {
				return usageError(stderr, "--db requires a path")
			}
			dbPath = args[1]
			args = args[2:]
		case strings.HasPrefix(arg, "--db="):
			dbPath = strings.TrimPrefix(arg, "--db=")
			if dbPath == "" {
				return usageError(stderr, "--db requires a path")
			}
			args = args[1:]
		case arg == "--help" || arg == "-h":
			fmt.Fprint(stdout, usageText)
			return 0
		case arg == "--version" || arg == "-V":
			fmt.Fprintf(stdout, "metermaid %s\n", Version)
			return 0
		case strings.HasPrefix(arg, "-"):
			return usageError(stderr, "unknown global option %q", arg)
		default:
			goto command
		}
	}

command:
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return 2
	}
	if dbPath == "" {
		dbPath = defaultDBPath(env)
	}
	command := args[0]
	cmdArgs := args[1:]

	switch command {
	case "help":
		fmt.Fprint(stdout, usageText)
		return 0
	case "version":
		fmt.Fprintf(stdout, "metermaid %s\n", Version)
		return 0
	case "status":
		return runStatus(ctx, dbPath, cmdArgs, stdout, stderr)
	case "add":
		return runAdd(ctx, dbPath, cmdArgs, stdout, stderr)
	case "cap":
		return runCap(ctx, dbPath, cmdArgs, stdout, stderr)
	case "seed":
		return runSeed(ctx, dbPath, cmdArgs, stdout, stderr)
	case "refresh":
		return runRefresh(ctx, dbPath, cmdArgs, stdout, stderr, env)
	default:
		return usageError(stderr, "unknown command %q (run `metermaid help`)", command)
	}
}

func defaultDBPath(env Env) string {
	if v := strings.TrimSpace(env("METERMAID_DB")); v != "" {
		return v
	}
	if xdg := strings.TrimSpace(env("XDG_DATA_HOME")); xdg != "" {
		return filepath.Join(xdg, "metermaid", "metermaid.db")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".local", "share", "metermaid", "metermaid.db")
	}
	return "metermaid.db"
}

func usageError(stderr io.Writer, format string, args ...any) int {
	fmt.Fprintf(stderr, "metermaid: "+format+"\n", args...)
	return 2
}

func runtimeError(stderr io.Writer, format string, args ...any) int {
	fmt.Fprintf(stderr, "metermaid: "+format+"\n", args...)
	return 1
}

func runStatus(ctx context.Context, dbPath string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	taskMinutes := fs.Float64("task-minutes", 0, "length of agent task to check for mid-task quota runout")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: metermaid status [--task-minutes N]")
			return 0
		}
		return usageError(stderr, "status: %v", err)
	}
	if fs.NArg() > 0 {
		return usageError(stderr, "status: unexpected argument %q", fs.Arg(0))
	}
	if math.IsNaN(*taskMinutes) || math.IsInf(*taskMinutes, 0) || *taskMinutes < 0 || *taskMinutes > 525600 {
		return usageError(stderr, "status: --task-minutes must be between 0 and 525600")
	}

	st, err := store.Open(dbPath)
	if err != nil {
		return runtimeError(stderr, "open database: %v", err)
	}
	defer st.Close()

	accounts, err := st.ListAccounts(ctx)
	if err != nil {
		return runtimeError(stderr, "load accounts: %v", err)
	}
	if len(accounts) == 0 {
		fmt.Fprintln(stdout, "No accounts configured yet.")
		fmt.Fprintln(stdout, "Add one with:  metermaid add anthropic my-claude")
		fmt.Fprintln(stdout, "Or seed demo:  metermaid seed")
		return 0
	}

	taskDuration := time.Duration(*taskMinutes * float64(time.Minute))
	if err := renderStatus(stdout, accounts, time.Now().UTC(), taskDuration); err != nil {
		return runtimeError(stderr, "render status: %v", err)
	}
	return 0
}

func runAdd(ctx context.Context, dbPath string, args []string, stdout, stderr io.Writer) int {
	capUSD := 0.0
	var positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--cap":
			if i+1 >= len(args) {
				return usageError(stderr, "add: --cap requires a USD/day value")
			}
			i++
			v, err := parseCapValue(args[i])
			if err != nil {
				return usageError(stderr, "add: %v", err)
			}
			capUSD = v
		case strings.HasPrefix(arg, "--cap="):
			v, err := parseCapValue(strings.TrimPrefix(arg, "--cap="))
			if err != nil {
				return usageError(stderr, "add: %v", err)
			}
			capUSD = v
		case arg == "--help" || arg == "-h":
			fmt.Fprintln(stdout, "Usage: metermaid add <vendor> <label> [--cap USD/day]")
			return 0
		case strings.HasPrefix(arg, "-"):
			return usageError(stderr, "add: unknown option %q", arg)
		default:
			positional = append(positional, arg)
		}
	}
	if len(positional) != 2 {
		return usageError(stderr, "usage: metermaid add <vendor> <label> [--cap USD/day]")
	}
	vendor, err := domain.ParseVendor(positional[0])
	if err != nil {
		return usageError(stderr, "add: %v", err)
	}
	label := strings.TrimSpace(positional[1])
	if label == "" {
		return usageError(stderr, "add: account label is required")
	}

	st, err := store.Open(dbPath)
	if err != nil {
		return runtimeError(stderr, "open database: %v", err)
	}
	defer st.Close()

	acct, err := st.CreateAccount(ctx, vendor, label, capUSD)
	if errors.Is(err, store.ErrConflict) {
		return runtimeError(stderr, "account %s/%s already exists", vendor, label)
	}
	if err != nil {
		return runtimeError(stderr, "add account: %v", err)
	}
	if acct.SpendCap.Enabled() {
		fmt.Fprintf(stdout, "Added %s (daily cap $%.2f)\n", acct.Key(), acct.SpendCap.DailyUSD)
	} else {
		fmt.Fprintf(stdout, "Added %s\n", acct.Key())
	}
	return 0
}

func parseCapValue(raw string) (float64, error) {
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil {
		return 0, fmt.Errorf("invalid USD/day value %q", raw)
	}
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, fmt.Errorf("USD/day value must be a non-negative number")
	}
	if v > 1e9 {
		return 0, fmt.Errorf("USD/day value is unreasonably large")
	}
	return v, nil
}

func runCap(ctx context.Context, dbPath string, args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(stdout, "Usage: metermaid cap <vendor> <label> <usd/day>")
		return 0
	}
	if len(args) != 3 {
		return usageError(stderr, "usage: metermaid cap <vendor> <label> <usd/day>")
	}
	vendor, err := domain.ParseVendor(args[0])
	if err != nil {
		return usageError(stderr, "cap: %v", err)
	}
	label := strings.TrimSpace(args[1])
	if label == "" {
		return usageError(stderr, "cap: account label is required")
	}
	capUSD, err := parseCapValue(args[2])
	if err != nil {
		return usageError(stderr, "cap: %v", err)
	}

	st, err := store.Open(dbPath)
	if err != nil {
		return runtimeError(stderr, "open database: %v", err)
	}
	defer st.Close()

	if err := st.SetSpendCap(ctx, vendor, label, capUSD); errors.Is(err, store.ErrNotFound) {
		return runtimeError(stderr, "account %s/%s not found (add it first with `metermaid add %s %s`)", vendor, label, vendor, label)
	} else if err != nil {
		return runtimeError(stderr, "set spend cap: %v", err)
	}
	if capUSD == 0 {
		fmt.Fprintf(stdout, "Cleared daily spend cap for %s/%s\n", vendor, label)
	} else {
		fmt.Fprintf(stdout, "Set daily spend cap for %s/%s to $%.2f/day\n", vendor, label, capUSD)
	}
	return 0
}

func runSeed(ctx context.Context, dbPath string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	reset := fs.Bool("reset", false, "remove existing accounts before seeding")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: metermaid seed [--reset]")
			return 0
		}
		return usageError(stderr, "seed: %v", err)
	}
	if fs.NArg() > 0 {
		return usageError(stderr, "seed: unexpected argument %q", fs.Arg(0))
	}

	st, err := store.Open(dbPath)
	if err != nil {
		return runtimeError(stderr, "open database: %v", err)
	}
	defer st.Close()

	accounts, err := seed.Demo(ctx, st, time.Now().UTC(), *reset)
	if errors.Is(err, seed.ErrNotEmpty) {
		return runtimeError(stderr, "%v", err)
	}
	if err != nil {
		return runtimeError(stderr, "seed demo data: %v", err)
	}

	windowCount := 0
	for _, acct := range accounts {
		windowCount += len(acct.Windows)
	}
	fmt.Fprintf(stdout, "Seeded %d demo accounts (%d quota windows) into %s\n", len(accounts), windowCount, dbPath)
	for _, acct := range accounts {
		fmt.Fprintf(stdout, "  %-24s cap $%.2f/day, $%.2f spent today\n", acct.Key(), acct.SpendCap.DailyUSD, acct.SpendTodayUSD)
	}
	fmt.Fprintln(stdout, "Run `metermaid status` to view them.")
	return 0
}

func runRefresh(ctx context.Context, dbPath string, args []string, stdout, stderr io.Writer, env Env) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(stdout, "Usage: metermaid refresh")
		return 0
	}
	if len(args) > 0 {
		return usageError(stderr, "refresh: unexpected argument %q", args[0])
	}

	st, err := store.Open(dbPath)
	if err != nil {
		return runtimeError(stderr, "open database: %v", err)
	}
	defer st.Close()

	accounts, err := st.ListAccounts(ctx)
	if err != nil {
		return runtimeError(stderr, "load accounts: %v", err)
	}
	if len(accounts) == 0 {
		fmt.Fprintln(stdout, "No accounts to refresh.")
		return 0
	}

	failures := 0
	for _, acct := range accounts {
		prefix := strings.ReplaceAll(strings.ToUpper(string(acct.Vendor)), "-", "_")
		endpointVar := "METERMAID_" + prefix + "_ENDPOINT"
		tokenVar := "METERMAID_" + prefix + "_TOKEN"
		endpoint := strings.TrimSpace(env(endpointVar))
		if endpoint == "" {
			fmt.Fprintf(stderr, "metermaid: refresh %s: %s is not set\n", acct.Key(), endpointVar)
			failures++
			continue
		}
		f, err := fetcher.ForVendor(acct.Vendor)
		if err != nil {
			fmt.Fprintf(stderr, "metermaid: refresh %s: %v\n", acct.Key(), err)
			failures++
			continue
		}
		res, err := f.Fetch(ctx, fetcher.Config{BaseURL: endpoint, APIKey: env(tokenVar)})
		if err != nil {
			fmt.Fprintf(stderr, "metermaid: refresh %s: %v\n", acct.Key(), err)
			failures++
			continue
		}
		if err := st.SaveSnapshot(ctx, acct.ID, res.FetchedAt, res.SpendTodayUSD, res.Windows); err != nil {
			fmt.Fprintf(stderr, "metermaid: refresh %s: save snapshot: %v\n", acct.Key(), err)
			failures++
			continue
		}
		summary := fmt.Sprintf("%d windows", len(res.Windows))
		for _, w := range res.Windows {
			if w.Name == "5h" {
				summary = fmt.Sprintf("5h %s/%s %s", formatQuantity(w.Used, w.Unit), formatQuantity(w.Limit, w.Unit), w.Unit)
				break
			}
		}
		fmt.Fprintf(stdout, "Refreshed %s: %s, $%.2f today\n", acct.Key(), summary, res.SpendTodayUSD)
	}
	if failures > 0 {
		return 1
	}
	return 0
}

func renderStatus(w io.Writer, accounts []domain.ProviderAccount, now time.Time, taskDuration time.Duration) error {
	now = now.UTC()
	var b strings.Builder
	fmt.Fprintf(&b, "MeterMaid status - %s", now.Format("2006-01-02 15:04 UTC"))
	if taskDuration > 0 {
		fmt.Fprintf(&b, " (task horizon: %s)", humanDuration(taskDuration))
	}
	b.WriteString("\n\n")

	rows := [][]string{{
		"ACCOUNT", "WINDOW", "USED", "LIMIT", "UTIL", "BURN/HR", "RESETS IN", "PROJECTION", "CAP/DAY",
	}}

	var capWarnings []string
	var burnWarnings []string
	var taskWarnings []string

	for _, acct := range accounts {
		capCell := formatCapCell(acct)
		if acct.SpendCap.Exceeded(acct.SpendTodayUSD) {
			over := acct.SpendTodayUSD - acct.SpendCap.DailyUSD
			if over > 0.0000001 {
				capWarnings = append(capWarnings, fmt.Sprintf(
					"CAP   %s spent $%.2f today, exceeding $%.2f/day cap by $%.2f",
					acct.Key(), acct.SpendTodayUSD, acct.SpendCap.DailyUSD, over,
				))
			} else {
				capWarnings = append(capWarnings, fmt.Sprintf(
					"CAP   %s reached its $%.2f/day cap ($%.2f spent today)",
					acct.Key(), acct.SpendCap.DailyUSD, acct.SpendTodayUSD,
				))
			}
		}

		if len(acct.Windows) == 0 {
			rows = append(rows, []string{
				acct.Key(), "(no data)", "-", "-", "-", "-", "-", "no quota snapshot yet", capCell,
			})
			continue
		}

		for _, win := range acct.Windows {
			forecast := predict.ForecastWindow(win, now)
			task := predict.CheckTask(win, now, taskDuration)

			rows = append(rows, []string{
				acct.Key(),
				formatWindowLabel(win),
				formatQuantity(win.Used, win.Unit),
				formatQuantity(win.Limit, win.Unit),
				fmt.Sprintf("%.0f%%", forecast.Utilization*100),
				formatBurn(forecast.BurnRatePerHour, win.Unit),
				formatResetIn(forecast.ResetIn),
				formatProjection(forecast),
				capCell,
			})

			if forecast.ExhaustedAlready {
				burnWarnings = append(burnWarnings, fmt.Sprintf(
					"BURN  %s %s is exhausted at %s/%s used (resets in %s)",
					acct.Key(), win.Name,
					formatQuantity(win.Used, win.Unit), formatQuantity(win.Limit, win.Unit),
					formatResetIn(forecast.ResetIn),
				))
			} else if forecast.WillExhaustBeforeReset {
				burnWarnings = append(burnWarnings, fmt.Sprintf(
					"BURN  %s %s projects exhaustion in %s (at %s), before reset in %s",
					acct.Key(), win.Name,
					humanDuration(forecast.TimeToExhaustion),
					forecast.ExhaustsAt.Format("2006-01-02 15:04 UTC"),
					formatResetIn(forecast.ResetIn),
				))
			}

			if taskDuration > 0 && task.RunOutMidTask {
				if forecast.ExhaustedAlready {
					taskWarnings = append(taskWarnings, fmt.Sprintf(
						"TASK  %s %s is already exhausted; a %s task cannot complete",
						acct.Key(), win.Name, humanDuration(taskDuration),
					))
				} else {
					into := forecast.ExhaustsAt.Sub(now)
					if into < 0 {
						into = 0
					}
					taskWarnings = append(taskWarnings, fmt.Sprintf(
						"TASK  %s %s will run out ~%s into a %s task (resets in %s)",
						acct.Key(), win.Name, humanDuration(into), humanDuration(taskDuration),
						formatResetIn(forecast.ResetIn),
					))
				}
			}
		}
	}

	writeTable(&b, rows)

	allWarnings := append(append(capWarnings, burnWarnings...), taskWarnings...)
	if len(allWarnings) > 0 {
		b.WriteString("\nWarnings:\n")
		for _, warning := range allWarnings {
			fmt.Fprintf(&b, "  - %s\n", warning)
		}
	} else if taskDuration > 0 {
		fmt.Fprintf(&b, "\nWarnings: none (no cap hits or mid-task runouts for a %s task)\n", humanDuration(taskDuration))
	} else {
		b.WriteString("\nWarnings: none\n")
	}

	if line, ok := bestHeadroomLine(accounts); ok {
		fmt.Fprintf(&b, "%s\n", line)
	} else if len(accounts) > 0 {
		fmt.Fprintf(&b, "%s\n", headroomUnavailableLine(accounts))
	}

	_, err := io.WriteString(w, b.String())
	return err
}

func writeTable(w io.Writer, rows [][]string) {
	if len(rows) == 0 {
		return
	}
	cols := len(rows[0])
	widths := make([]int, cols)
	for _, row := range rows {
		for i := 0; i < cols && i < len(row); i++ {
			if n := utf8.RuneCountInString(row[i]); n > widths[i] {
				widths[i] = n
			}
		}
	}
	for ri, row := range rows {
		var line strings.Builder
		for i := 0; i < cols; i++ {
			cell := ""
			if i < len(row) {
				cell = row[i]
			}
			if i > 0 {
				line.WriteString("  ")
			}
			line.WriteString(cell)
			if i < cols-1 {
				padding := widths[i] - utf8.RuneCountInString(cell)
				if padding > 0 {
					line.WriteString(strings.Repeat(" ", padding))
				}
			}
		}
		fmt.Fprintln(w, strings.TrimRight(line.String(), " "))
		if ri == 0 {
			var sep strings.Builder
			for i, width := range widths {
				if i > 0 {
					sep.WriteString("  ")
				}
				sep.WriteString(strings.Repeat("-", width))
			}
			fmt.Fprintln(w, sep.String())
		}
	}
}

func formatCapCell(acct domain.ProviderAccount) string {
	if acct.SpendCap.Enabled() {
		cell := fmt.Sprintf("$%.2f/$%.2f", acct.SpendTodayUSD, acct.SpendCap.DailyUSD)
		if acct.SpendCap.Exceeded(acct.SpendTodayUSD) {
			cell += " !"
		}
		return cell
	}
	if acct.SpendTodayUSD > 0 {
		return fmt.Sprintf("$%.2f (none)", acct.SpendTodayUSD)
	}
	return "-"
}

func formatWindowLabel(win domain.QuotaWindow) string {
	if win.Unit == "" || win.Unit == "tokens" || win.Unit == "usd" {
		return win.Name
	}
	return fmt.Sprintf("%s (%s)", win.Name, win.Unit)
}

func formatQuantity(v float64, unit string) string {
	switch unit {
	case "usd":
		return fmt.Sprintf("$%.2f", v)
	case "", "tokens":
		return compactNumber(v)
	default:
		if v == math.Trunc(v) {
			return fmt.Sprintf("%.0f", v)
		}
		return fmt.Sprintf("%.1f", v)
	}
}

func compactNumber(v float64) string {
	abs := math.Abs(v)
	switch {
	case abs >= 1e9:
		return fmt.Sprintf("%.2fB", v/1e9)
	case abs >= 1e6:
		return fmt.Sprintf("%.2fM", v/1e6)
	case abs >= 1e3:
		return fmt.Sprintf("%.1fk", v/1e3)
	case v == math.Trunc(v):
		return fmt.Sprintf("%.0f", v)
	default:
		return fmt.Sprintf("%.1f", v)
	}
}

func formatBurn(rate float64, unit string) string {
	if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
		return "-"
	}
	switch unit {
	case "usd":
		return fmt.Sprintf("$%.2f/hr", rate)
	case "", "tokens":
		return compactNumber(rate) + "/hr"
	default:
		return fmt.Sprintf("%.0f %s/hr", rate, unit)
	}
}

func formatResetIn(d time.Duration) string {
	if d <= 0 {
		return "now"
	}
	return humanDuration(d)
}

func humanDuration(d time.Duration) string {
	if d <= 0 {
		return "0m"
	}
	if d < time.Minute {
		return "<1m"
	}
	days := int(d / (24 * time.Hour))
	d -= time.Duration(days) * 24 * time.Hour
	hours := int(d / time.Hour)
	d -= time.Duration(hours) * time.Hour
	minutes := int(d / time.Minute)
	switch {
	case days > 0 && hours > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case days > 0:
		return fmt.Sprintf("%dd", days)
	case hours > 0 && minutes > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	case hours > 0:
		return fmt.Sprintf("%dh", hours)
	default:
		return fmt.Sprintf("%dm", minutes)
	}
}

func formatProjection(f predict.Forecast) string {
	if f.ExhaustedAlready {
		return "EXHAUSTED"
	}
	if f.BurnRatePerHour <= 0 || f.ExhaustsAt.IsZero() {
		return "-"
	}
	if f.WillExhaustBeforeReset {
		return fmt.Sprintf("in %s (BEFORE RESET)", humanDuration(f.TimeToExhaustion))
	}
	return fmt.Sprintf("after reset (in %s)", humanDuration(f.TimeToExhaustion))
}

func headroomUnavailableLine(accounts []domain.ProviderAccount) string {
	hasWindows := false
	allCapExceeded := len(accounts) > 0
	for _, acct := range accounts {
		if len(acct.Windows) > 0 {
			hasWindows = true
		}
		if !acct.SpendCap.Exceeded(acct.SpendTodayUSD) {
			allCapExceeded = false
		}
	}
	if allCapExceeded {
		return "Headroom now: none (all accounts have reached their daily spend cap)"
	}
	if !hasWindows {
		return "Headroom now: unavailable (no quota snapshots yet; run `metermaid refresh` or seed demo data)"
	}
	return "Headroom now: unavailable"
}

func bestHeadroomLine(accounts []domain.ProviderAccount) (string, bool) {
	type pick struct {
		account  domain.ProviderAccount
		fraction float64
		detail   string
	}
	var best *pick
	for _, acct := range accounts {
		if len(acct.Windows) == 0 || acct.SpendCap.Exceeded(acct.SpendTodayUSD) {
			continue
		}
		minFraction := 2.0
		detail := ""
		for _, win := range acct.Windows {
			fraction := 1 - win.Utilization()
			if fraction < 0 {
				fraction = 0
			}
			if fraction > 1 {
				fraction = 1
			}
			if fraction < minFraction {
				minFraction = fraction
				detail = fmt.Sprintf("%s window %.0f%% left", win.Name, fraction*100)
			}
		}
		if acct.SpendCap.Enabled() {
			capFraction := acct.SpendCap.Headroom(acct.SpendTodayUSD)
			if capFraction < minFraction {
				minFraction = capFraction
				detail = fmt.Sprintf("daily cap $%.2f left", acct.SpendCap.Remaining(acct.SpendTodayUSD))
			}
		}
		if best == nil || minFraction > best.fraction {
			best = &pick{account: acct, fraction: minFraction, detail: detail}
		}
	}
	if best == nil {
		return "", false
	}
	line := fmt.Sprintf("Headroom now: %s has the most headroom (%s", best.account.Key(), best.detail)
	if best.account.SpendCap.Enabled() {
		line += fmt.Sprintf("; $%.2f/$%.2f daily cap used", best.account.SpendTodayUSD, best.account.SpendCap.DailyUSD)
	}
	line += ")"
	return line, true
}
