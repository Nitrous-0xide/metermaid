# MeterMaid — Build Task

## What we're building
MeterMaid: a local daemon (single Go binary preferred, Python acceptable if faster to ship) that gives
AI-subscription power users real-time quota visibility + spend caps across vendors.

MVP scope (this session):
1. Core domain model: ProviderAccount {vendor, label, quota windows (used/limit/reset_at), spend_cap}
2. Quota fetcher interface + two concrete implementations (stub HTTP is fine, but structure must be real):
   - anthropic: 5-hour window + monthly (parse from usage endpoint shape; mock data ok)
   - openai: similar
3. Local store: SQLite, accounts + quota snapshots over time
4. CLI: `metermaid status` (table of all accounts, burn rate, reset countdown), `metermaid add <vendor> <label>`,
   `metermaid cap <vendor> <label> <usd/day>`
5. Burn-rate predictor: given window usage + elapsed time, predict exhaustion time; warn if a project's
   agent will run out mid-task.
6. README.md with the pitch (see below) and quickstart.

## Pitch (for README)
"Plaid for AI agent budgets. One local daemon that watches every AI subscription you have —
Claude, ChatGPT, Copilot, GLM, Kimi — shows real-time quota windows, burn rate, and reset countdowns,
enforces hard spend caps, and tells you which plan has headroom right now. Zero SaaS, single binary,
your credentials never leave your machine."

## Constraints
- Go 1.22+ if Go; otherwise Python 3.11+ with pyproject.toml
- No external services in tests; everything local
- Tests for the burn-rate math and quota-window parsing (table-driven)
- Clean commits, conventional commit messages
- Do NOT read or store real credentials; the fetchers take injected config only

## Done when
- `go build ./...` (or `python -m compileall`/pytest) passes
- `metermaid status` runs against seeded demo data and prints a readable table
- README renders with pitch + quickstart + screenshot placeholder
