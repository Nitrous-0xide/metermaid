# MeterMaid — Launch Posts

Three drafts, in publish order. Adjust the repo URL / author name before posting.
Timing note: post Tue–Thu, 15:00–17:00 UTC (HN front page window). One platform at a time,
24–48h apart — don't cross-post the same day.

---

## 1. Hacker News — "Show HN"

**Title:**
Show HN: MeterMaid – local daemon that watches your AI subscription quotas and burn rates

**Body:**

I pay for Claude Max, ChatGPT Pro, and a couple of coding-plan subscriptions, and I run
several AI agents daily. The recurring question is always the same: "which plan has quota
left right now, and will it survive this task?" Today that question is answered by
spreadsheets, anxiety, and burning a 5-hour window at 3am because nothing told me to.

MeterMaid is a single Go binary + SQLite that answers it:

- Tracks quota windows (5h, daily, monthly) across vendors, snapshots them over time
- Forecasts exhaustion from current burn rate — including "will this 30-minute agent task
  outlive the window?" (mid-task runout check)
- Hard daily spend caps with breach warnings
- Prints "headroom now: <account> has the most headroom" so you can route work instantly
- Fully local: one SQLite file, credentials never leave the machine, no SaaS component, MIT

It started as a weekend project because existing tools (magpie, LiteLLM, routers) solve
routing/pooling but leave quota *visibility* to guesswork — and their own issue trackers
are full of quota-management requests.

Honest limitations: fetchers currently implement vendor-shaped /v1/usage contracts
(Anthropic, OpenAI) with injectable base URLs; Copilot/GLM/Kimi are next; caps warn but
don't yet block agent processes; there's no daemon loop yet, refresh is one-shot.

Repo: https://github.com/Nitrous-0xide/metermaid
Demo: `go install` + `metermaid seed && metermaid status --task-minutes 30` gives the whole
story in one table (screenshot in README).

Would love feedback on the quota-window model — I suspect every vendor's reset semantics
are subtly different and I've probably oversimplified.

---

## 2. X / Twitter thread

**Tweet 1 (hook + screenshot of the warnings block):**
I have 4 AI subscriptions and 2 agents running daily.
Last week one of them burned through a 5-hour window at 2am because nothing told me.
So I built MeterMaid: a local daemon that watches every quota you have, forecasts when
each one runs out, and tells you which plan has headroom RIGHT NOW.
Single binary. SQLite. Nothing leaves your machine. 1/

**Tweet 2 (the money shot):**
The feature nobody else has: mid-task runout prediction.
"Will this 30-minute agent task outlive my Claude window?"
→ "codex-team runs out in 12m. anthropic-personal is safe. Route there."
That's it. That's the app. 2/

**Tweet 3 (self-hosted angle):**
No SaaS. No account. No telemetry.
One Go binary, one SQLite file, MIT license.
Your quota data is the most annoyingly personal data you have about your AI usage.
It stays on your disk. 3/

**Tweet 4 (CTA):**
Weekend project, MVP done: domain model, SQLite history, burn-rate forecasting,
Anthropic+OpenAI fetchers, CLI.
Copilot/GLM/Kimi next. PRs very welcome.
github.com/Nitrous-0xide/metermaid 4/

---

## 3. Reddit

### r/LocalLLaMA (title + body)
**Title:** Built a local daemon that tracks AI subscription quotas + burn rates across vendors (single binary, no SaaS)

**Body:**
If you run multiple AI subscriptions (Claude Max + ChatGPT + coding plans) and agents
daily, you've probably had the "which plan has quota left?" panic. I got tired of it and
built MeterMaid — a Go binary + SQLite that:

- snapshots quota windows across vendors over time
- forecasts exhaustion from burn rate, including mid-task runout ("this 30m agent task
  will outlive your 5h window by 18 minutes")
- enforces daily spend caps
- tells you which account has the most headroom right now

Everything is local — one SQLite file, no hosted component, MIT. Fetchers for Anthropic
and OpenAI are in (vendor-shaped /v1/usage contracts); GLM/Kimi/Copilot are on the roadmap.
Looking for feedback on the quota-window model and interest in the other vendors.

Repo: https://github.com/Nitrous-0xide/metermaid

### r/selfhosted (shorter, self-host angle first)
**Title:** MeterMaid – self-hosted quota & spend tracker for all your AI subscriptions (Go + SQLite, single binary)

**Body:**
Watches the quota windows of every AI subscription you pay for (Claude, ChatGPT, and soon
GLM/Kimi/Copilot), forecasts when each runs out based on burn rate, warns before agent
tasks run out mid-flight, and enforces daily spend caps. Single static binary, one SQLite
file, no external services, credentials never leave the machine. MIT.
Repo: https://github.com/Nitrous-0xide/metermaid

---

## Launch checklist
- [ ] Record demo per DEMO_SCRIPT.md → export docs/screenshot.png + tweet image
- [ ] Push repo public, repo description: "Local daemon that watches your AI subscription quotas, burn rates, and spend caps. Single binary, no SaaS."
- [ ] Topics: `llm`, `quota`, `self-hosted`, `cli`, `go`, `ai-agents`, `claude`, `chatgpt`
- [ ] Post HN Tuesday or Wednesday ~16:00 UTC; stay online 2h for comments
- [ ] X thread same evening or next morning
- [ ] Reddit next day (r/LocalLLaMA first, r/selfhosted 48h later)
- [ ] Reply to every comment; the "quota semantics differ per vendor" question is the one to welcome
