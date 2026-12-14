# MeterMaid — Demo Script (60–90 seconds)

Goal: one screen recording, no narration needed, loops cleanly. Terminal + a timer overlay is enough.
Tool: `asciinema` + `agg` (ASCII GIF/video), or `vhs` (charmbracelet) for a polished GIF. Both open source.

## Setup before recording
```sh
cd ~/projects/metermaid
go build -o metermaid ./cmd/metermaid
./metermaid seed --reset          # deterministic demo data
export METERMAID_DB=/tmp/mm-demo.db
```

## Shot list

### Shot 1 — The hook (0:00–0:10)
Open on `metermaid status --task-minutes 30`. Hold ~4s on the table.
Camera/attention lands on the `!` row:
```
openai/codex-team  5h  95%  ...  in 12m (BEFORE RESET)  $31.50/$30.00 !
```
Type nothing. Let the warnings scroll into view — the CAP breach and TASK runout are the story.

### Shot 2 — The problem in one line (0:10–0:20)
Delete the table output (`clear`), type:
```sh
# "I have Claude Max, ChatGPT Pro, and a GLM coding plan.
#  Which one can I burn on this 30-minute agent task right now?"
```
Then re-run `metermaid status` and point at the last line:
```
Headroom now: anthropic/claude-personal has the most headroom (...)
```

### Shot 3 — It's not a dashboard, it's a forecast (0:20–0:40)
Type:
```sh
metermaid status --task-minutes 120   # longer task horizon
```
Show the TASK warning flipping: with a 120m task, codex-team "will run out ~12m in" and
claude-personal is the safe pick. This demonstrates the mid-task runout check — the feature
nobody else has.

### Shot 4 — Self-hosted, zero SaaS (0:40–0:60)
```sh
ls ~/.local/share/metermaid/          # or wherever the db lives — show it's one SQLite file
sqlite3 <db> "select count(*) from quota_snapshots;"   # history accumulates locally
```
One line of text over this shot: "One SQLite file. Your quotas never leave your machine."

### Shot 5 — Close (0:60–0:75)
```sh
metermaid version
```
End card (static, 3s): repo URL + "MIT · single binary · go install github.com/Nitrous-0xide/metermaid@latest"

## Recording commands (pick one)

### vhs (recommended — looks best)
```tml
# demo.tape
Output demo.gif
Require metermaid
Set FontSize 16
Set Width 1200
Set Height 640
Type "cd ~/projects/metermaid"
Enter
Type "./metermaid seed --reset"
Enter
Sleep 1s
Type "./metermaid status --task-minutes 30"
Enter
Sleep 6s
...
```
Then `vhs demo.tape`.

### asciinema + agg
```sh
asciinema rec -c "./metermaid status --task-minutes 30" demo.cast
agg demo.cast demo.gif
```

## Posting assets from the same record
- Export a still frame of Shot 1 as `docs/screenshot.png` (the README placeholder).
- Crop the warnings block for a standalone tweet/X image: the CAP + TASK lines are the viral part.
