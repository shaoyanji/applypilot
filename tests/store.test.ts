import { describe, expect, it } from 'vitest';
import { VerificationInvariantError, type SubmissionResult } from '@applypilot/core';
import { SqliteRecorder } from '@applypilot/store';

function sampleResult(overrides: Partial<SubmissionResult> = {}): SubmissionResult {
  return {
    url: 'https://boards.greenhouse.io/examplecorp/jobs/1001?utm_source=test',
    normalizedUrl: 'https://boards.greenhouse.io/examplecorp/jobs/1001',
    adapter: 'greenhouse',
    status: 'done',
    blocker: null,
    fields: 6,
    uploaded: ['resume', 'cover_letter'],
    note: 'Thank you for applying!',
    verified: true,
    ...overrides,
  };
}

describe('SqliteRecorder', () => {
  it('upserts with read-back verification and records audit events', () => {
    const store = new SqliteRecorder(':memory:');
    try {
      const first = store.record(
        sampleResult({
          status: 'failed',
          verified: false,
          blocker: { kind: 'validation', detail: 'Missing field' },
          note: 'validation failed',
        }),
      );
      expect(first.status).toBe('failed');
      expect(first.attempts).toBe(1);
      expect(store.hasCompleted(first.normalizedUrl)).toBe(false);

      const second = store.record(sampleResult());
      expect(second.status).toBe('done');
      expect(second.verified).toBe(true);
      expect(second.attempts).toBe(2);
      expect(store.hasCompleted(second.normalizedUrl)).toBe(true);

      const events = store.listEvents(second.normalizedUrl);
      expect(events).toHaveLength(2);
      expect(events.map((e) => e.status)).toEqual(['failed', 'done']);
    } finally {
      store.close();
    }
  });

  it('refuses to record done when verified is false', () => {
    const store = new SqliteRecorder(':memory:');
    try {
      expect(() =>
        store.record(sampleResult({ status: 'done', verified: false })),
      ).toThrow(VerificationInvariantError);
      expect(store.list()).toHaveLength(0);
    } finally {
      store.close();
    }
  });

  it('never overwrites an already verified done record', () => {
    const store = new SqliteRecorder(':memory:');
    try {
      const done = store.record(sampleResult());
      const after = store.record(
        sampleResult({
          status: 'error',
          verified: false,
          blocker: { kind: 'adapter-error', detail: 'transient failure' },
          note: 'should not overwrite done',
        }),
      );
      expect(after.status).toBe('done');
      expect(after.verified).toBe(true);
      expect(after.attempts).toBe(done.attempts);
    } finally {
      store.close();
    }
  });
});
