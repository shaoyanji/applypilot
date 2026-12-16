# ADR 0003: Per-ATS Adapters Over a Single Universal Form Filler

## Status
Accepted

## Context
A single heuristic form filler struggles with ATS-specific quirks: custom file-upload slots (where resume parsing overwrites fields if uploaded out of order), differing validation error containers, and distinct confirmation page DOM structures. Conversely, duplicating generic logic (label matching, select-by-option-text, date formatting, blocker detection) across every ATS creates maintenance drift.

## Decision
Implement one thin adapter per ATS (`packages/adapters/greenhouse`, `packages/adapters/ashby`, `packages/adapters/lever`) behind a single `Adapter` interface in `packages/core`, backed by a shared generic lifecycle in `packages/adapters/shared`.

Each adapter declares only what genuinely differs by platform:
- URL matching rules
- Form, submit, and upload-slot selectors
- Validation error selectors
- Positive confirmation selectors and text assertions

Tenant-specific hacks are excluded; generic patterns (label matching, select-by-option-text, ISO/EU/US date formatting, resume-before-cover-letter upload ordering) live in `packages/core` and `packages/adapters/shared`.

## Consequences
- Adding a new ATS requires ~40 lines of declarative configuration plus fixture tests.
- Confirmation and validation assertions stay accurate per platform instead of relying on fragile global heuristics.
