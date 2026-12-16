# applypilot

Verified-outcome job application automation across ATS platforms (Greenhouse, Ashby, Lever) with typed failure classification, SQLite idempotency, and offline HTML fixture replay.

## The Problem

Most browser automation scripts treat clicking **Submit** as success. On real Applicant Tracking Systems (ATS), clicking submit often fails silently — client-side validation blocks the form, an upload drops, a CAPTCHA appears, or the page redirects without confirming receipt. Blind retries then either spam employers or corrupt the candidate's tracking state.

`applypilot` treats **an ATS as an adversary, not an API**:

- Every run ends in one of eight explicit statuses rather than a boolean pass/fail.
- A submission is **never** marked `done` until the employer's confirmation page is positively asserted (`verified: true`).
- Blockers (CAPTCHA walls, login walls, closed postings, validation errors) are classified and recorded instead of retried blindly.
- URLs are normalized and checked against SQLite before opening a page so interrupted batches resume cleanly without duplicate submissions.

## What "Verified" Means

Three layers enforce the verified-only invariant:

1. **Adapter assertion** — after submit, the adapter checks for post-submit CAPTCHAs, duplicate notices, and validation errors, then asserts an ATS-specific confirmation selector or confirmation text. If neither error nor confirmation is observed, the status is `unverified` (never `done`).
2. **Core invariant** — `assertResultInvariants()` rejects any `SubmissionResult` with `status === "done"` unless `verified === true` and `blocker === null`.
3. **SQLite schema + read-back** — the `applications` table enforces `CHECK (status != 'done' OR verified = 1)`, and `SqliteRecorder.record()` re-reads every upserted row via `SELECT` to verify the persisted state matches what was written.

## Status Machine

```mermaid
stateDiagram-v2
  [*] --> CheckStore
  CheckStore --> done: already verified (skip)
  CheckStore --> PreFlight: new URL
  PreFlight --> dead: 404 / closed posting
  PreFlight --> account_required: login / SSO wall
  PreFlight --> blocked: CAPTCHA or already applied
  PreFlight --> FillUpload: form ready
  state "account-required" as account_required
  FillUpload --> prepared: --dry-run
  FillUpload --> Submit: submit & settle
  Submit --> blocked: CAPTCHA / duplicate on submit
  Submit --> failed: validation errors
  Submit --> done: confirmation asserted (verified=true)
  Submit --> unverified: no error, no confirmation
  Submit --> error: unexpected exception
```

| Status | Meaning | Retried blindly? |
| --- | --- | --- |
| `done` | Employer confirmation page asserted (`verified: true`) | Never (skipped via idempotency) |
| `prepared` | Dry-run filled fields and attached files without submitting | Manual submit |
| `blocked` | CAPTCHA wall (never attempted) or already-applied notice | Never |
| `failed` | ATS returned validation errors after submit | After fixing profile/answers |
| `unverified` | Submitted without errors, but confirmation marker was not found | Inspect before retrying |
| `account-required` | Login or account-creation wall precedes the form | Out of scope |
| `dead` | Closed, expired, or HTTP 404/410 job posting | Never |
| `error` | Missing form, unsupported ATS, or unexpected runtime exception | After triage |

## Architecture

See [`docs/architecture.md`](docs/architecture.md) and the Architecture Decision Records in [`docs/decisions/`](docs/decisions/):

- `packages/core` — pure TypeScript types (`Adapter`, `SubmissionResult`, `Blocker`, `Profile`, `Recorder`, `PageDriver`), URL normalizer, answer resolver, and verification invariants (zero I/O).
- `packages/adapters/{greenhouse,ashby,lever}` — thin ATS adapters built on `packages/adapters/shared` (label matching, select-by-option-text, ISO/EU/US date formatting, resume-before-cover-letter upload ordering).
- `packages/store` — SQLite (`node:sqlite`) schema, idempotent upsert, audit log, and read-back verification.
- `packages/runner` — NDJSON CLI (`{url, status, blocker, fields, uploaded, note}`), `PlaywrightPageDriver` for live Chromium, and `FixturePageDriver` (`happy-dom`) for offline replay.

## Quickstart

Requires **Node.js >= 22.13**. No network access or browser download is required to run the test suite or offline demo.

```bash
npm ci
npm test
npm run demo
```

Or via Make:

```bash
make demo
```

`npm run demo` replays three sanitised offline fixtures (`examples/fixtures/`) with `examples/profile.example.json`, emits NDJSON status lines on `stdout`, and runs a second pass against the same SQLite database to demonstrate URL-normalized idempotency (skipping the verified `done` postings).

To run against live URLs with Chromium:

```bash
npx playwright-core install chromium
npm run cli -- --profile ./my-profile.json --db ./state.sqlite --dry-run https://boards.greenhouse.io/example/jobs/123
```

## Limitations

- **CAPTCHA walls are out of scope.** When a reCAPTCHA, hCaptcha, or Cloudflare Turnstile widget is detected, `applypilot` immediately classifies the posting as `blocked` and never attempts to solve or bypass it.
- **Account walls are out of scope.** Portals requiring account creation, email verification, or SSO login are classified as `account-required`.
- **ATS DOMs change without notice.** Because an ATS is an adversary rather than a versioned API, selectors can drift. The `unverified` status ensures DOM drift degrades safely instead of silently recording false completions.

## License

[MIT](LICENSE)
