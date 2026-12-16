# ADR 0002: CAPTCHAs Are Classified as `blocked` and Never Solved

## Status
Accepted

## Context
Modern ATS boards occasionally place reCAPTCHA, hCaptcha, or Cloudflare Turnstile challenges in front of application forms or submit actions. Attempting to bypass or solve CAPTCHAs introduces brittle third-party solver dependencies, violates platform terms of service, and undermines trust in an engineering portfolio tool.

## Decision
Adapters detect common CAPTCHA widgets (`.g-recaptcha`, `.h-captcha`, `.cf-turnstile`, `[data-sitekey]`, CAPTCHA iframes) during pre-flight inspection before filling any fields, and again after submit. When detected, the adapter immediately returns:
- `status: "blocked"`
- `blocker: { kind: "captcha", ... }`
- `fields: 0`, `uploaded: []` (when detected pre-flight)

The runner records the classification and moves on without retrying.

## Consequences
- Clean, explicit boundary: human-gated postings are surfaced cleanly for manual handling instead of burning retries or failing cryptically.
- Zero reliance on CAPTCHA-solving services or browser-fingerprint evasion hacks.
