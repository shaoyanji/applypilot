import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import type { Profile } from '@applypilot/core';
import { SqliteRecorder } from '@applypilot/store';
import { FixturePageDriver, formatNdjson, runBatch } from '@applypilot/runner';

const repoRoot = resolve(import.meta.dirname, '..');

const profile: Profile = {
  firstName: 'Ada',
  lastName: 'Example',
  fullName: 'Ada Example',
  email: 'ada.example@example.com',
  phone: '+1 555 0100',
  location: 'Example City, Exampleland',
  workAuthorization: 'Authorized to work',
  requiresSponsorship: false,
  availableFrom: '2026-07-01',
  resumePath: resolve(repoRoot, 'examples/files/resume.example.txt'),
  coverLetterPath: resolve(repoRoot, 'examples/files/cover-letter.example.txt'),
};

describe('runBatch idempotency and NDJSON output', () => {
  it('skips already-done URLs across tracking-parameter variants and never marks unverified as done', async () => {
    const store = new SqliteRecorder(':memory:');
    const urlDoneA = 'https://boards.greenhouse.io/examplecorp/jobs/1001?utm_source=first';
    const urlDoneB = 'https://boards.greenhouse.io/examplecorp/jobs/1001?gh_src=second';
    const urlUnverified = 'https://jobs.lever.co/examplecorp/3004';

    const fixtureMap: Record<string, string> = {
      [urlDoneA]: resolve(repoRoot, 'examples/fixtures/greenhouse-form.html'),
      [urlDoneB]: resolve(repoRoot, 'examples/fixtures/greenhouse-form.html'),
      [urlUnverified]: resolve(repoRoot, 'tests/fixtures/lever-unverified-form.html'),
    };

    try {
      const lines: string[] = [];
      const firstPass = await runBatch({
        urls: [urlDoneA, urlUnverified],
        profile,
        recorder: store,
        createPage: async () => {
          const driver = new FixturePageDriver({ fixtureMap });
          return { page: driver, close: () => driver.close() };
        },
        onResult: (r) => lines.push(formatNdjson(r)),
      });

      expect(firstPass.map((r) => r.status)).toEqual(['done', 'unverified']);
      expect(lines).toHaveLength(2);
      const parsedFirst = JSON.parse(lines[0]!) as Record<string, unknown>;
      expect(parsedFirst).toMatchObject({
        url: urlDoneA,
        status: 'done',
        blocker: null,
        uploaded: ['resume', 'cover_letter'],
      });

      // Second pass: urlDoneB normalises to the same canonical URL as urlDoneA and must be skipped.
      const secondPass = await runBatch({
        urls: [urlDoneB, urlUnverified],
        profile,
        recorder: store,
        createPage: async () => {
          const driver = new FixturePageDriver({ fixtureMap });
          return { page: driver, close: () => driver.close() };
        },
      });

      expect(secondPass[0]?.status).toBe('done');
      expect(secondPass[0]?.skipped).toBe(true);
      expect(secondPass[1]?.status).toBe('unverified');
      expect(store.hasCompleted('https://boards.greenhouse.io/examplecorp/jobs/1001')).toBe(true);
      expect(store.hasCompleted(urlUnverified)).toBe(false);
    } finally {
      store.close();
    }
  });
});
