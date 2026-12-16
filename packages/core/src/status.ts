import type { NdjsonStatusLine, SubmissionResult, SubmissionStatus } from './types.js';

export class VerificationInvariantError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'VerificationInvariantError';
  }
}

/**
 * Enforces the core verified-only recording invariant:
 * a result with status 'done' MUST carry verified === true and blocker === null.
 * Any unverified result claiming 'done' is rejected loudly.
 */
export function assertResultInvariants(result: SubmissionResult): SubmissionResult {
  if (result.status === 'done') {
    if (!result.verified) {
      throw new VerificationInvariantError(
        `Refusing to accept status="done" without verified=true for ${result.url}`,
      );
    }
    if (result.blocker !== null) {
      throw new VerificationInvariantError(
        `Refusing to accept status="done" with non-null blocker (${result.blocker.kind}) for ${result.url}`,
      );
    }
  }
  return result;
}

/**
 * Only 'error' is automatically retryable; 'blocked', 'account-required', 'dead',
 * 'failed', and 'unverified' require human or adapter intervention rather than blind retries.
 */
export function isBlindlyRetryable(status: SubmissionStatus): boolean {
  return status === 'error';
}

export function isTerminalOutcome(status: SubmissionStatus): boolean {
  return status === 'done' || status === 'dead' || status === 'account-required' || status === 'blocked';
}

export function toNdjsonLine(result: SubmissionResult): NdjsonStatusLine {
  return {
    url: result.url,
    status: result.status,
    blocker: result.blocker ? `${result.blocker.kind}: ${result.blocker.detail}` : null,
    fields: result.fields,
    uploaded: [...result.uploaded],
    note: result.note,
  };
}
