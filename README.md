# applypilot

One Go CLI for the job-search pipeline: delphi appflow client, LoopCV seeding, ATS result
ingest, triage, form-answer safety rules, apply planning, ledger posting and a stdio MCP server.
Standard library only, no external modules.

## Quickstart

```sh
go build -o applypilot .          # Go 1.24+
./applypilot doctor               # check config, profile, key files, appflow reachability
./applypilot answers --check      # run the answers safety self-test (no network, no config)
./applypilot appflow stats
```

Create `~/.config/applypilot/config.json` (every key is optional):

```json
{
  "appflow_base": "https://delphi.cloudforest-kardashev.ts.net:8452",
  "appflow_ip": "100.123.145.53",
  "appflow_socks": "127.0.0.1:1055",
  "loopcv_key_file": "~/.config/applypilot/loopcv.key",
  "profile_file": "~/.config/applypilot/profile.json",
  "state_file": "~/.local/state/applypilot/state.json",
  "cdp_url": "http://127.0.0.1:9222",
  "ledger_ssh": "root@delphi",
  "driver": "~/applypilot/apply_driver.js"
}
```

Global flags: `--config PATH` and `--json` (accepted before or after the subcommand).
Exit codes: 0 success, 1 failure, 2 usage error.

## Commands

```sh
applypilot doctor [--json]
applypilot appflow stats
applypilot appflow list --stage scouted --query acme --limit 10
applypilot appflow get <id>
applypilot appflow upsert --id acme-dev --company Acme --title "Go Developer" \
    --url https://boards.greenhouse.io/acme/jobs/1 --stage scouted --fit 4 \
    --next-action "Triage" --origin manual --document-kind jd --document-text "$(cat jd.txt)"
applypilot appflow update --id acme-dev --stage prep --status "CV tailored" --next-action "Submit"
applypilot appflow document --id acme-dev --kind cover --text "..."
applypilot appflow emails --q acme            # or: --lim 20

applypilot ledger post "job search" "triaged 12 leads" --outcome done --claims "12 leads,3 prep"
applypilot ledger post s a --dry-run          # print the JSON record only
applypilot ledger flush ~/.local/state/applypilot/ledger-queue.jsonl

applypilot seed --dry-run --max 5 [--search-id ID] [--state PATH]
applypilot ingest --dry-run results1.jsonl results2.jsonl
applypilot triage --due-days 7 [--due 2026-01-31] [--stage prep] [--json]

applypilot answers --label "Are you legally authorized to work?" --options Yes,No --json
applypilot apply                              # plan for every scouted/prep/lead row
applypilot apply --check-url https://jobs.lever.co/acme/123
applypilot apply --exec --prep                # run the configured driver (--prep), never claims "applied"
applypilot mcp                                # stdio MCP server
applypilot release --version v0.1.0           # dist/ + SHA256SUMS
```

`fit` must be an integer 1..5 (delphi rejects other values with 22P02). `appflow update`
needs `id, stage, status, nextAction`. A failed `ledger post` appends the record to a JSONL queue
(`--queue`, else `ledger-queue.jsonl` beside the state file) and exits 1. Replay it with `ledger flush`.
`apply --offline URL...` classifies URLs without contacting appflow.

### MCP

```json
{"mcpServers": {"applypilot": {"command": "/path/to/applypilot", "args": ["mcp", "--config", "/path/config.json"]}}}
```

Tools: `appflow_stats`, `appflow_list`, `appflow_get`, `appflow_update`, `appflow_upsert`,
`appflow_add_document`, `appflow_emails`, `ledger_post`, `triage`. Stdout carries protocol
messages only. Diagnostics go to stderr.

## Unified build mapping

| Old build | New command |
|---|---|
| `tools/mcp-appflow/server.py` | `applypilot mcp` |
| `research/appflow/appflow.py` | `applypilot appflow` (`internal/appflow`) |
| `scripts/ats-cron.py`, `research/appflow/ingest_ats.py` | `applypilot ingest` |
| `scripts/loopcv-seed.py` | `applypilot seed` |
| `scripts/income-checkpoint.py`, daily triage SQL | `applypilot triage` |
| `research/auto-apply/scripts/lib/answers.js` | `applypilot answers` (`internal/answers`) |
| `scripts/xs-turn.sh`, `scripts/xs-flush.sh` | `applypilot ledger post` / `ledger flush` |
| `scripts/delphi-relay.sh` | `internal/delphi` transport |
| `research/appflow/apply_cdp.js`, `apply_softgarden.js`, v2 runners | `applypilot apply` (adapter registry + external driver) |

## Safety policy

- Demographic, EEO, diversity, gender, ethnicity, disability, veteran, age, religion and
  sexual-orientation questions are never answered. Declining pronouns is the only exception
  ("Prefer not to say").
- If no form option matches, the answer is `SKIP` with a warning. Nothing is guessed.
- No positive claims that invite follow-ups (prior interview, referral, "know anyone here").
  "<product> user" questions default to No.
- Consent, SMS and marketing opt-ins never default to Yes.
- Yes/No button groups take plain `Yes`/`No` overrides above prose rules. The salary matcher is
  word-anchored, so `ote` inside `remote` does not match.
- Work authorization answers Yes. Sponsorship or visa requirement answers No.
- `ingest` writes only to rows in `scouted`, `prep` or `lead`. It never overwrites `applied`,
  `screening`, `interview`, `contacted` or `rejected`.
- `apply` defaults to a plan, never solves captchas (Turnstile/reCAPTCHA become `manual-captcha`),
  and downgrades any driver-reported "applied" to `unverified`.
- Secrets (LoopCV key, ledger token) are never printed or logged. `doctor` reports only file
  presence and mode.

## Config and environment

Precedence: defaults, then the config file, then environment, then command-line flags.

| Key | Env override | Default |
|---|---|---|
| `appflow_base` | `APPFLOW_BASE` | `https://delphi.cloudforest-kardashev.ts.net:8452` |
| `appflow_ip` | `APPFLOW_IP` | `100.123.145.53` |
| `appflow_socks` | `APPFLOW_SOCKS` (empty = direct) | `127.0.0.1:1055` |
| `loopcv_key_file` | `LOOPCV_API_KEY` (value, wins over file) | none |
| `profile_file` | `APPLYPILOT_PROFILE` | none |
| `state_file` | `APPLYPILOT_STATE` (file, or directory holding `state.json`) | `~/.local/state/applypilot/state.json` |
| `cdp_url` | | none |
| `ledger_ssh` | | `root@delphi` |
| `driver` | | none (path to the external JS runner; `.js` runs under node) |
| | `APPLYPILOT_LEDGER_TOKEN` | read from `/run/secrets/agent-turns-token` on the ledger host |

## Releases

`applypilot release --version v1.2.3` cross-compiles linux, darwin and windows on amd64 and arm64
into `dist/` with `-X main.version=v1.2.3` and writes `dist/SHA256SUMS`. Pushing a `v*` tag
runs `.github/workflows/release.yml`, which builds the linux/darwin/windows matrix (amd64 and arm64)
and publishes with `gh release create` (re-runs upload with `--clobber`). CI (`ci.yml`) runs `go build`, `go vet` and `go test` on every push and PR.
