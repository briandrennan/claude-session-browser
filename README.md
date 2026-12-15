# Claude Code Session Browser

A local web app for exploring Claude Code transcripts (`~/.claude/projects/**.jsonl`):
usage and API-equivalent cost over time by project / model / project × model, session
classification tags, and a per-session view with turn history, agents, tools, skills,
memories and friction insights.

## Run

```sh
make build          # pnpm build (web/) + go build -> bin/csb
./bin/csb           # http://127.0.0.1:8484, reads config.yml
./bin/csb list      # print indexed sessions
./bin/csb sources   # print the Claude directories being read
./bin/csb dump <session-id>    # parsed session detail as JSON
make dev            # Go API on :8484 + Vite on :5173 with hot reload
```

### Windows executable

```sh
make build-windows  # pnpm build (web/) + cross-compile -> bin/csb.exe (Windows amd64)
```

This works from Linux, macOS or WSL; no Windows toolchain is needed (`GOOS=windows GOARCH=amd64
CGO_ENABLED=0`). The web UI is embedded, so `csb.exe` is a single file you can hand to someone.
Run it from a terminal (`csb.exe`, then open http://127.0.0.1:8484). Without a `config.yml` in the
folder you run it from, it reads `%USERPROFILE%\.claude` under a source named after `%USERNAME%`.

### Ports

The server listens on `listen` from `config.yml` (default `127.0.0.1:8484`). To use a different
port without editing the config, pass `-listen` (a bare port binds `127.0.0.1`; `host:port` is
used as given):

```sh
./bin/csb -listen 9090                  # http://127.0.0.1:9090
./bin/csb -listen 0.0.0.0:9090          # every interface
make run PORT=9090                      # build, then serve on 127.0.0.1:9090
make dev PORT=9090 WEB_PORT=5174        # API on :9090, Vite on http://localhost:5174
```

`make dev` points the Vite `/api` proxy at `PORT` (via `CSB_PORT`), so set it there rather than
in `config.yml` alone. Vite uses `--strictPort`: if `WEB_PORT` is taken it exits rather than
picking another port.

## All of your sessions on this machine (WSL included)

Besides the `sources` in `config.yml`, the browser looks for every other Claude Code directory
you can read, and lists each as its own source:

- `$CLAUDE_CONFIG_DIR`, `~/.claude`, `~/.claude-*` (e.g. `~/.claude-work`) and `~/.config/claude`.
- **Under WSL**, the same directories in your **Windows** profile, so sessions you ran from
  Windows (PowerShell, the desktop app) appear next to the ones you ran in Linux. WSL is detected
  from `WSL_DISTRO_NAME`/`WSL_INTEROP`, `/proc/sys/fs/binfmt_misc/WSLInterop` or the kernel
  release. Your Windows identity comes from Windows itself (`cmd.exe` via interop: `%USERPROFILE%`,
  `%USERNAME%`, `%CLAUDE_CONFIG_DIR%`), and the paths are mapped with `wslpath` (or the
  `[automount] root` in `/etc/wsl.conf`). With interop disabled, the readable profiles under
  `/mnt/c/Users` are used instead. Windows sources are named `<windows-user>@windows`.

A directory counts only if it has a readable `projects/` folder or a `history.jsonl`. Links are
resolved, so a `~/.claude` symlinked into the Windows profile is read once, and a directory
already in `sources` is not added again. Other people's directories are never readable, and
other WSL distributions' file systems are not visible from inside WSL: add them with
`-claude-dir` if you have them mounted.

```sh
./bin/csb sources                                 # what is being read, and from where
./bin/csb -claude-dir /mnt/d/backup/.claude       # add a directory (repeatable)
./bin/csb -claude-dir old=/mnt/d/backup/.claude   # ... under the source name "old"
./bin/csb -no-discover                            # only the configured sources
```

At startup the log shows what discovery did (WSL detected or not, the Windows user and profile
it found and how that maps into WSL, each directory found or skipped and why) and then every
source being read, with its origin and session count:

```text
discover: running under WSL (distro "Ubuntu", Windows drives under /mnt/); Linux home /home/ann
discover: found linux directory /home/ann/.claude (source "ann")
discover: Windows user Ann, profile C:\Users\Ann is /mnt/c/Users/Ann
discover: found windows directory /mnt/c/Users/Ann/.claude (source "Ann@windows")
reading 2 source(s):
  ann                  configured            /home/ann/.claude: 412 live, 37 archived sessions
  Ann@windows          discovered (windows)  /mnt/c/Users/Ann/.claude: 96 live, 0 archived sessions
```

The **Sources** button in the header shows the same thing in the browser: every source with
where it came from (config.yml, discovered on Linux or Windows, team folder, upload), its path,
whether it exists and its session counts, plus the discovery log (`GET /api/sources`).

Set `discover: false` in `config.yml` to turn discovery off permanently. Note that a
`~/.claude-*` folder that is a *copy* of `~/.claude` (a backup) is read as a separate source, so
its sessions are counted twice; move it or turn discovery off.

## Team usage

Each person exports their transcripts into a shared folder (a mount, synced drive, or a
local folder you `rsync` somewhere):

```sh
csb export -dest /srv/claude-usage -name alice                  # full transcripts
csb export -dest /srv/claude-usage -name bob -redact            # metrics only
csb export -dest /srv/claude-usage -name carol -exclude '*-secret-*'
```

Exports are incremental (unchanged files are skipped), so a cron entry such as
`*/30 * * * * csb export -dest /srv/claude-usage -name $USER` keeps it current. `-redact`
keeps usage, models, tool names, skills, subagent types/descriptions, file paths and session
titles, and drops prompts, responses, thinking and tool input/output (the allowlist is in
`internal/export/export.go`). Add the folder to `team_dirs` and every person appears as a
source; the dashboard gains a *Person* grouping.

## Uploading and exporting sessions

Sessions can be shared for teaching and review: export them from the browser, and upload an
export (or anyone's transcripts) into another browser to analyse them.

**Upload** (header button): a `.zip`, `.tar` or `.tar.gz` of transcripts — a whole `~/.claude`
folder, just `projects/`, one project folder, an export from this browser — or a single `.jsonl`.
Uploaded sessions are listed with an *uploaded* badge (source `upload:<name>`), and are left out
of your usage charts, KPIs and friction stats, and of tag suggestions (which cost API calls).
Uploads are **temporary**: they live in a per-run folder under the system temp directory, are
deleted after `uploads.ttl` (24h), when you delete them, and when the server stops; folders
left by a crashed run are removed on the next start. Tags and notes on uploaded sessions live
in memory only (an export's tags and notes are restored on upload). Unpacking is defensive:
only `.jsonl`, `.meta.json` and `sessions-index.json` files are kept, entries with absolute or
`..` paths fail the upload, links and other non-regular files are skipped, and the size and
file count are capped (1 GB upload, 5 GB unpacked by default).

**Export** a session from its page (one click for a full transcript, or *Redact or edit
prompts…*), or several from the session table (tick rows, or export every row the filters
show):

- *Export all with one redaction…* applies one set of redaction settings to every session.
- *Redact per session…* opens the export page: shared settings, and per session either the
  shared settings or its own, plus prompt edits.

An export is one archive: `<name>/csb-export.yml` (titles, projects, tags, notes, and what was
redacted, never the rules' text) plus `<name>/<source>/projects/<project>/<id>.jsonl` with each
session's subagents, so uploading it shows the same sessions again.

Exports are full transcripts by default. Redaction is as light or heavy as you like:

| Option | Effect |
| --- | --- |
| Categories | Replace prompts, responses, thinking, tool input, tool output, injected context (memory files, system reminders, attachments, hook output, compaction summaries), titles, and/or tags & notes with `[redacted N chars]`. Tool input keeps file paths, skill names and subagent types so the session still analyses. |
| Metrics only | The `csb export -redact` allowlist: usage, models, tool names, skills, subagent types, file paths and titles; every other field, including ones future Claude Code versions add, is dropped. |
| Find & replace | Plain text or Go RE2 regex, ignore case, whole word. Scope *Prompts* touches only what was typed; *All text* touches every text value, including paths, the working directory and the project folder name (to anonymise usernames). A word list adds one whole-word rule per word (e.g. foul language). |
| Prompt edits | Rewrite or remove any prompt the person typed. Verbatim copies of the original elsewhere (queue and last-prompt lines, snapshots, subagent briefs quoting it) are replaced too. |

*Preview as exported* runs the redaction on the server and shows the resulting prompts and how
often each rule matched.

The API, for scripting: `POST /api/exports` with `{"format":"zip|tar|tgz","name":"…","redaction":{…},
"sessions":[{"id":"…","redaction":{…},"promptEdits":[{"uuid":"…","text":"…"}]}]}` returns a
download `url` (valid 15 minutes); `POST /api/uploads` takes the archive as the raw body with its
file name in `X-Filename`. State-changing API requests sent by a browser from another site are
refused (`Sec-Fetch-Site`/`Origin` check); the server has no login, so keep `listen` on
127.0.0.1 unless the machine is trusted.

## Tag suggestions

With `ANTHROPIC_API_KEY` set (or after `ant auth login`), Claude Haiku 5.5 proposes 1-3 tags
from your vocabulary (or one new tag) for each untagged session, from a digest of its prompts,
edited files, commands, tools, skills and subagents (`csb classify -dry-run` prints it). Suggestions wait for
review (accept/dismiss in the table or on the session page) and are stored with their cost in
`data/enrichment.yml`. `classifier.auto` suggests for sessions idle for `min_idle`;
`csb classify` runs it from the CLI. Redacted exports classify from titles and file paths only.

## Pricing

Costs are undiscounted API list prices **at the time of each response**, from `pricing.yml`
(created from a built-in default on first run, checked against the pricing page on
2026-10-28). Rows carry an optional `from` date; when a price changes, a new row is appended,
so earlier usage keeps its original price. The server compares the table with the live
pricing page daily (see the Pricing page); `csb pricing check -write` appends dated rows for
any differences. Long-context tiers (Haiku 5.5 over 100K prompt tokens), fast mode and
US-only inference (`inference_geo: us`, ×1.1) are applied per response.

## Configuration (`config.yml`)

- `sources`: one entry per `~/.claude` directory. Point extra sources at copies of
  teammates' `~/.claude/projects` folders to compare usage across people.
- `discover`: also read the other Claude directories found on this machine, including the
  Windows profile's under WSL (default `true`); see "All of your sessions on this machine".
- `default_tags`: seed vocabulary for classification. Tags and notes are stored in
  `data/enrichment.yml`.
- `team_dirs`: folders of `csb export` output, one sub-folder per person.
- `pricing_file`: the time-versioned price table (see above).
- `classifier`: model, `auto`, and `min_idle` for tag suggestions.
- `search.engine`: `auto` (default), `rg` or `go`; see "Searching tool calls".
- `uploads`: `enabled` (default true), `dir` (default `<temp>/csb-uploads`), `ttl` (24h),
  `max_upload` (1 GiB), `max_unpacked` (5 GiB) and `max_files` (100000); see "Uploading and
  exporting sessions".

### Searching tool calls

`GET /api/sessions/{id}/search?q=…` searches the full, unclipped input and result text of every
tool call in a session, including its subagents. Tool input is searched as readable text
(`key: value` per top-level key, string values verbatim with real newlines), so a pattern
can match across what would be `\n` escapes in the raw JSON. Parameters: `engine`
(`auto|rg|go`), `case` (`smart|insensitive|sensitive`), `scope` (`both|input|output`) and
`literal` (`0|1`). Results hold up to 5 matching lines per call and at most 500 calls.

With `auto`, [ripgrep](https://github.com/BurntSushi/ripgrep) is used when `rg` is on PATH
(regex syntax is then rg's); otherwise Go's RE2 `regexp` runs the same line-oriented search.
There are two ways to force the Go engine: set `search.engine: go` in `config.yml` (it is the
default whenever a request omits `engine`, which the UI does unless you pick "force Go"), or
choose "force Go" in the UI's engine select (remembered in the browser) or pass `engine=go`.
The UI's "default engine" choice defers to the config; an explicit `engine=auto` on the API always
auto-detects. `search.engine: rg` fails the search when `rg` is missing.

Both engines match one line at a time (`--crlf` for rg, so `foo$` matches CRLF lines), cap
at 1000 matching lines per text, and reject patterns containing a newline or `\n`. Remaining
differences: `\w`/`\b` are Unicode-aware in rg but ASCII in Go, and a few syntax details differ
(for example `a{,2}` and `\z`).

## How transcripts are interpreted

| Need | Source in the JSONL |
| --- | --- |
| Title | last `custom-title`, else `ai-title`, else `summary`, else first prompt |
| Tokens / cost | `assistant.message.usage`, de-duplicated by `message.id` (one response is logged once per content block); cache writes split into 5m / 1h via `usage.cache_creation` |
| Subagents | `<session>/subagents/agent-<id>.jsonl` + `.meta.json` (type, description, parent `toolUseId`); legacy top-level `agent-*.jsonl` files are attached by `sessionId` |
| Tool calls | `tool_use` blocks, results from `tool_result` blocks (`is_error`), rejection text |
| Skills | `Skill` tool calls, plus `<command-name>` slash commands |
| Memories | `CLAUDE.md` / `.claude/rules/*.md` / `memory/*.md` files loaded as `Contents of <path>` in injected context (meta lines and `<system-reminder>` blocks, not prompts or relayed subagent reports) or `instructions` attachments, with their content (a load identical to the previous load of that path is folded into that row as a "reload"); plus Read/Write/Edit calls on those paths |
| Friction | tool errors, rejections, `[Request interrupted by user]`, API errors, compactions, repeated identical calls, very large tool results, idle gaps, low cache hit rate |

Claude Code deletes transcripts after `cleanupPeriodDays` (30 by default; raise it in
`~/.claude/settings.json` to keep history). Sessions whose transcript is gone are still listed
as **archived**, rebuilt from `history.jsonl` (the prompts you typed, by `sessionId`) and any
leftover `projects/*/sessions-index.json` (title, branch, start/end). They have no responses,
usage or cost, and are not auto-classified. On the usage timeline they count toward the
Sessions metric (model `(archived)`), placed at their prompt timestamps.

Per-tool token figures are estimates (≈4 characters per token); session and model costs use
the exact usage that the API reported.
