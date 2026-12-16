# Architecture

`applypilot` is structured as a strict unidirectional TypeScript monorepo. Core domain types and answer-mapping rules perform zero I/O; browser automation, offline fixture replay, and SQLite durability sit behind explicit interfaces.

## System Overview

```mermaid
flowchart LR
  CLI["packages/runner<br/>CLI & Batch Loop"] --> URL["packages/core<br/>URL Normalizer & Answer Engine"]
  CLI --> Store["packages/store<br/>SQLite + Read-Back Verification"]
  CLI --> Driver{"PageDriver"}
  Driver -->|Live| PW["PlaywrightPageDriver<br/>(playwright-core)"]
  Driver -->|Offline / CI| Fix["FixturePageDriver<br/>(happy-dom)"]
  CLI --> GH["adapters/greenhouse"]
  CLI --> AS["adapters/ashby"]
  CLI --> LV["adapters/lever"]
  GH & AS & LV --> Shared["adapters/shared<br/>Pre-flight, Upload Order, Verify"]
  Shared --> URL
  CLI --> NDJSON["stdout: NDJSON Status Lines"]
```

## Package Boundaries

| Package | Responsibility | I/O |
| --- | --- | --- |
| `packages/core` | `Adapter`, `SubmissionResult`, `Blocker`, `Profile`, `Recorder`, `PageDriver`, URL normalization, answer resolution, verification invariants | None |
| `packages/adapters/shared` | Pre-flight blocker detection, label matching, select-by-option-text, deterministic upload ordering, post-submit confirmation assertions | Via `PageDriver` only |
| `packages/adapters/{greenhouse,ashby,lever}` | ATS-specific URL matchers, form/submit/error/confirmation selectors | Via `PageDriver` only |
| `packages/store` | SQLite schema (`applications` + `application_events`), idempotent upsert, verified-only `CHECK` constraint, read-back verification | `node:sqlite` |
| `packages/runner` | CLI, batch loop, per-URL idempotency check, NDJSON output, `PlaywrightPageDriver`, `FixturePageDriver`, offline demo | Filesystem, Playwright, stdout |

## Status Machine

Every URL run terminates in exactly one of eight typed statuses. Only an explicit employer confirmation assertion can produce `done`.

```mermaid
stateDiagram-v2
  [*] --> CheckStore: normalizeJobUrl()
  CheckStore --> done: already verified in SQLite (skip)
  CheckStore --> Navigate: not yet done

  Navigate --> dead: HTTP 404/410 or closed banner
  Navigate --> account_required: login / SSO wall
  Navigate --> blocked: CAPTCHA or already-applied notice
  Navigate --> error: missing form or runtime exception
  Navigate --> FillAndUpload: form ready

  state "account-required" as account_required

  FillAndUpload --> prepared: --dry-run (no submit click)
  FillAndUpload --> Submit: click submit & settle

  Submit --> blocked: CAPTCHA or duplicate notice on submit
  Submit --> failed: ATS validation errors detected
  Submit --> done: confirmation selector/text asserted (verified=true)
  Submit --> unverified: no error, but no confirmation assertion
  Submit --> error: unexpected exception

  done --> [*]: upsert + read-back verified
  prepared --> [*]: recorded (not done)
  blocked --> [*]: recorded (never blindly retried)
  failed --> [*]: recorded (inspect validation blocker)
  unverified --> [*]: recorded (never promoted to done)
  account_required --> [*]: recorded (out of scope)
  dead --> [*]: recorded (terminal)
  error --> [*]: recorded (retryable after triage)
```

## Durability & Read-Back Verification

1. `assertResultInvariants()` in `packages/core` rejects any `SubmissionResult` claiming `status: "done"` unless `verified === true` and `blocker === null`.
2. SQLite enforces `CHECK (status != 'done' OR verified = 1)` at the database schema level.
3. `SqliteRecorder.record()` writes both the canonical `applications` row and an append-only `application_events` row inside a transaction, then immediately executes a `SELECT` read-back and asserts field equality before returning.
4. An already-verified `done` row is immutable: subsequent runs skip the URL before launching a page, and even a direct `record()` call will not overwrite a verified `done` row.
