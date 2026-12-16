# ADR 0004: NDJSON Status Lines on `stdout`

## Status
Accepted

## Context
The CLI processes job URLs sequentially in batches and is designed to be composed with shell pipelines, `jq`, cron jobs, and external orchestrators. Human-formatted tables or multi-line logs are brittle to parse and break streaming when a batch is interrupted mid-run.

## Decision
`packages/runner` emits one compact JSON object per URL on `stdout` (NDJSON / JSONL):

```json
{"url":"https://boards.greenhouse.io/examplecorp/jobs/1001","status":"done","blocker":null,"fields":7,"uploaded":["resume","cover_letter"],"note":"Thank you for applying!"}
```

Human diagnostics and progress commentary go to `stderr` only, keeping `stdout` strictly machine-parseable.

## Consequences
- Streaming output survives partial runs and crashes without corrupting a surrounding JSON array.
- Downstream tooling can filter outcomes directly with `jq`, e.g. `applypilot ... | jq 'select(.status != "done")'`.
