# MeterMaid

> "Plaid for AI agent budgets. One local daemon that watches every AI subscription you have —
> Claude, ChatGPT, Copilot, GLM, Kimi — shows real-time quota windows, burn rate, and reset countdowns,
> enforces hard spend caps, and tells you which plan has headroom right now. Open source, self-hosted,
> single binary — we host nothing, you run everything on your own machine,
> your credentials never leave your machine."

MeterMaid is a local, single-binary Go daemon/CLI backed by SQLite. It tracks quota windows for your
AI subscriptions, stores every snapshot over time, forecasts exhaustion from your current burn rate,
warns when an agent task is likely to run out mid-flight, and flags daily spend-cap breaches.

## Screenshot

> **Screenshot placeholder:** run `metermaid seed && metermaid status --task-minutes 30` and drop the
> capture here as `docs/screenshot.png` (replace this block and uncomment the image below).

<!--
![MeterMaid status output](docs/screenshot.png)
-->

```text
MeterMaid status - 2026-12-14 15:30 UTC (task horizon: 30m)

ACCOUNT                    WINDOW   USED    LIMIT   UTIL  BURN/HR    RESETS IN  PROJECTION                 CAP/DAY
-------------------------  -------  ------  ------  ----  ---------  ---------  -------------------------  ---------------
anthropic/claude-personal  5h       120.0k  1.00M   12%   120.0k/hr  3h 59m     after reset (in 7h 20m)    $1.90/$10.00
anthropic/claude-personal  monthly  1.20M   6.00M   20%   3.7k/hr    17d 8h     after reset (in 54d 14h)   $1.90/$10.00
anthropic/claude-work      5h       640.0k  1.00M   64%   320.0k/hr  2h 59m     in 1h 7m (BEFORE RESET)    $6.35/$25.00
anthropic/claude-work      monthly  6.40M   12.00M  53%   19.5k/hr   17d 8h     in 11d 22h (BEFORE RESET)  $6.35/$25.00
openai/codex-team          5h       760.0k  800.0k  95%   190.0k/hr  59m        in 12m (BEFORE RESET)      $31.50/$30.00 !
openai/codex-team          monthly  4.10M   10.00M  41%   12.5k/hr   17d 8h     after reset (in 19d 15h)   $31.50/$30.00 !
openai/playground          5h       100.0k  500.0k  20%   50.0k/hr   2h 59m     after reset (in 8h)        $0.80/$5.00
openai/playground          monthly  2.00M   8.00M   25%   6.1k/hr    17d 8h     after reset (in 40d 22h)   $0.80/$5.00

Warnings:
  - CAP   openai/codex-team spent $31.50 today, exceeding $30.00/day cap by $1.50
  - BURN  anthropic/claude-work 5h projects exhaustion in 1h 7m (at 2026-12-14 16:38 UTC), before reset in 2h 59m
  - BURN  openai/codex-team 5h projects exhaustion in 12m (at 2026-12-14 15:43 UTC), before reset in 59m
  - TASK  openai/codex-team 5h will run out ~12m into a 30m task (resets in 59m)
Headroom now: anthropic/claude-personal has the most headroom (monthly window 80% left; $1.90/$10.00 daily cap used)
```

## Quickstart

Requires **Go 1.22+** (no CGO, no external services).

```bash
# Build a single local binary
go build -o metermaid ./cmd/metermaid

# Seed deterministic demo accounts (anthropic + openai, 5h + monthly windows)
./metermaid seed

# See quotas, burn rate, reset countdowns, projections, caps, and headroom
./metermaid status

# Check whether an agent task of 30 minutes would run out of quota mid-task
./metermaid status --task-minutes 30

# Add your own accounts and set daily USD caps
./metermaid add anthropic my-claude
./metermaid cap anthropic my-claude 25

# Optional: pull live usage from a compatible endpoint (credentials stay in memory)
METERMAID_ANTHROPIC_ENDPOINT=https://api.anthropic.com \
METERMAID_ANTHROPIC_TOKEN=... \
./metermaid refresh
```

By default the database lives at `~/.local/share/metermaid/metermaid.db` (or
`$XDG_DATA_HOME/metermaid/metermaid.db`). Override it with `--db PATH` or `METERMAID_DB`.
`seed --reset` replaces existing accounts/snapshots with the demo set.

## CLI

| Command | Description |
| --- | --- |
| `metermaid status [--task-minutes N]` | Table of all accounts, windows, usage, utilization, burn rate, reset countdown, exhaustion projection, spend cap, warnings, and the account with the most headroom today. |
| `metermaid add <vendor> <label> [--cap USD/day]` | Add an account. Vendors: `anthropic`, `openai`. |
| `metermaid cap <vendor> <label> <usd/day>` | Set a daily USD spend cap (`0` clears it). |
| `metermaid seed [--reset]` | Load four demo accounts with two quota windows each. |
| `metermaid refresh` | Fetch usage for each account using `METERMAID_<VENDOR>_ENDPOINT` / `METERMAID_<VENDOR>_TOKEN` and store new snapshots. |
| `metermaid version` / `metermaid help` | Version and usage text. |

Global option: `--db PATH`. Environment: `METERMAID_DB`, `XDG_DATA_HOME`.

### `status` output

Each window shows `USED / LIMIT` (tokens compacted to `k`/`M`/`B`), utilization, burn rate per hour,
time until reset, and a projection:

- `in 1h 7m (BEFORE RESET)` — projected to exhaust before the window resets.
- `after reset (in 7h 20m)` — current burn would exhaust the window only after it replenishes, or not
  at all before reset.
- `EXHAUSTED` — usage has reached the limit.
- `CAP/DAY` shows `$spent/$cap`, with `!` and a `CAP` warning once the cap is reached.

## How it works

### Domain model

- `ProviderAccount {vendor, label, windows[], spend_cap, spend_today_usd}`.
- `QuotaWindow {name, used, limit, starts_at, resets_at, unit}` — canonical `5h` and `monthly` windows.
- `SpendCap {daily_usd}` — zero means no cap; `Exceeded`/`Remaining`/`Headroom` helpers.

Code: [`internal/domain`](internal/domain).

### Quota fetchers

`fetcher.Fetcher` exposes `Vendor()` and `Fetch(ctx, Config)`. `Config` carries an injected `BaseURL`,
`APIKey`, and `HTTPClient` — fetchers never read environment variables or credential stores, and the
store never persists tokens.

| Vendor | Request | Response shape |
| --- | --- | --- |
| Anthropic | `GET {BaseURL}/v1/usage` with `x-api-key` (if provided) and `anthropic-version: 2023-06-01` | `{"windows": {"five_hour": {"used_tokens", "limit_tokens", "starts_at?", "resets_at"}, "monthly": {...}}, "spend_usd_today": 6.35}` |
| OpenAI | `GET {BaseURL}/v1/usage` with `Authorization: Bearer ...` (if provided) | `{"object": "usage", "windows": [{"name": "5h", "used", "limit", "unit?", "starts_at?", "resets_at"}, {"name": "monthly", ...}], "spend_usd_today": 3.10}` |

`starts_at` is optional and inferred from `resets_at` for known window names. Both parsers validate
required windows, numeric bounds, timestamps, and ordering. Because vendor usage APIs are not
universally available in the same shape, these are documented endpoint contracts; point `BaseURL` at
a compatible endpoint, proxy, or local stub. All fetcher tests run against local `httptest` servers.

Code: [`internal/fetcher`](internal/fetcher).

### Local SQLite store

One local SQLite file (pure-Go `modernc.org/sqlite`, no CGO) with `accounts` and `quota_snapshots`
tables and `ON DELETE CASCADE` foreign keys. Snapshots are append-only, so history over time is kept;
`status` reads the latest snapshot per `(account, window)`. Database files are created with `0600`
permissions.

Code: [`internal/store`](internal/store).

### Burn-rate predictor

Given a window's `used`, `limit`, `starts_at`, and `resets_at` at time `now`:

```text
elapsed_hours      = max(now - starts_at, 0)
burn_rate_per_hour = used / elapsed_hours
remaining          = max(limit - used, 0)
time_to_exhaustion = remaining / burn_rate_per_hour
exhausts_at        = now + time_to_exhaustion
exhausts_before_reset = exhausts_at < resets_at
```

Edge cases are explicit: zero elapsed time or zero usage means no burn rate; already-exhausted windows
return `EXHAUSTED`; exhaustions after `resets_at` are not flagged as pre-reset risks; reset times in
the past do not project growth. `CheckTask(window, now, task_duration)` warns when exhaustion happens
at or before task completion and before the reset replenishes the window. A task is not flagged if the
window resets before exhaustion. Formatting is per-window; a mid-task warning names the account, window,
and how many minutes into the task the quota is expected to run out.

Code: [`internal/predict`](internal/predict).

## Tests

Everything runs locally; there are no external service dependencies.

```bash
go test ./...
go build ./...
```

- Table-driven burn-rate and mid-task math tests: [`internal/predict/predict_test.go`](internal/predict/predict_test.go).
- Table-driven Anthropic/OpenAI quota-window parsing, validation, and HTTP behavior tests:
  [`internal/fetcher/fetcher_test.go`](internal/fetcher/fetcher_test.go).
- SQLite account/snapshot/cascade tests and CLI flow tests:
  [`internal/store/store_test.go`](internal/store/store_test.go), [`internal/cli/cli_test.go`](internal/cli/cli_test.go).

## Project layout

```text
cmd/metermaid/       CLI entrypoint
internal/domain/     Accounts, quota windows, spend caps
internal/fetcher/    Fetcher interface + Anthropic/OpenAI HTTP implementations
internal/predict/    Burn-rate forecasting and mid-task runout check
internal/seed/       Deterministic demo data
internal/store/      SQLite schema and persistence
internal/cli/        Commands, table rendering, warnings, headroom
```

## MVP limits / next steps

- Spend caps are persisted and surfaced as hard warnings plus `!` markers in `status`; there is no agent
  runtime hook yet to physically block an external agent process. A wrapper/`check --strict` exit code
  is a natural next step.
- The MVP ships concrete fetchers for Anthropic and OpenAI. Copilot, GLM, and Kimi can be added behind
  the same `fetcher.Fetcher` interface.
- `refresh` is a one-shot command; a scheduled daemon loop (and systemd/launchd unit examples) is next.
- Credentials are never read from vendor keychains or stored in SQLite. Live refresh takes an injected
  endpoint/token from the caller's environment for the duration of a request only.
