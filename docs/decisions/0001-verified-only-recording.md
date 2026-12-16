# ADR 0001: Verified-Only Recording (`done` Requires Confirmation Assertion)

## Status
Accepted

## Context
Clicking a "Submit Application" button on an ATS form is not proof that an application was accepted. Forms frequently fail silently on client-side validation, drop file attachments, trigger invisible anti-bot challenges, or redirect back to a generic careers page. Recording `done` after clicking submit creates false positives in the candidate's ledger and causes real applications to be missed.

## Decision
A submission may only be classified as `status: "done"` when an adapter explicitly asserts a positive employer confirmation marker (e.g., `#application_confirmation`, `[data-ashby-confirmation]`, `[data-qa="msg-submit-success"]`, or confirmation copy) and sets `verified: true`.

If submission finishes with no validation error and no confirmation assertion, the outcome is classified as `unverified` (`verified: false`). This invariant is enforced in three places:
1. `assertResultInvariants()` in `packages/core`.
2. `CHECK (status != 'done' OR verified = 1)` in `packages/store` SQLite schema.
3. Read-back verification after every SQLite upsert.

## Consequences
- Zero silent false positives: `done` means the employer's confirmation page was observed.
- Some real submissions on redesigned confirmation pages may temporarily land in `unverified` until the adapter's confirmation selector is updated; this is strictly preferable to falsely marking a failed submission as `done`.
