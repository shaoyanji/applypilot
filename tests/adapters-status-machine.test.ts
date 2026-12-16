import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import {
  SUBMISSION_STATUSES,
  normalizeJobUrl,
  type PageDriver,
  type Profile,
  type SubmissionStatus,
} from '@applypilot/core';
import { greenhouseAdapter } from '@applypilot/adapter-greenhouse';
import { ashbyAdapter } from '@applypilot/adapter-ashby';
import { leverAdapter } from '@applypilot/adapter-lever';
import { FixturePageDriver } from '@applypilot/runner';

const repoRoot = resolve(import.meta.dirname, '..');

const profile: Profile = {
  firstName: 'Ada',
  lastName: 'Example',
  fullName: 'Ada Example',
  email: 'ada.example@example.com',
  phone: '+1 555 0100',
  location: 'Example City, Exampleland',
  githubUrl: 'https://example.com/ada-example',
  workAuthorization: 'Authorized to work',
  requiresSponsorship: false,
  availableFrom: '2026-07-01',
  resumePath: resolve(repoRoot, 'examples/files/resume.example.txt'),
  coverLetterPath: resolve(repoRoot, 'examples/files/cover-letter.example.txt'),
  customAnswers: [{ pattern: 'preferred programming language', answer: 'TypeScript and Go' }],
};

function jobFor(url: string) {
  return { url, normalizedUrl: normalizeJobUrl(url) };
}

describe('ATS adapter status machine (one acceptance test per status value)', () => {
  const observedStatuses = new Set<SubmissionStatus>();

  it('done: Greenhouse asserts confirmation page and preserves resume-before-cover-letter upload order', async () => {
    const url = 'https://boards.greenhouse.io/examplecorp/jobs/1001';
    const driver = new FixturePageDriver({
      fixtureMap: { [url]: resolve(repoRoot, 'examples/fixtures/greenhouse-form.html') },
    });
    try {
      const res = await greenhouseAdapter.run(driver, jobFor(url), profile);
      observedStatuses.add(res.status);
      expect(res.status).toBe('done');
      expect(res.verified).toBe(true);
      expect(res.blocker).toBeNull();
      expect(res.fields).toBeGreaterThanOrEqual(6);
      expect(res.uploaded).toEqual(['resume', 'cover_letter']);
    } finally {
      driver.close();
    }
  });

  it('done: Ashby and Lever also verify confirmation pages', async () => {
    const ashbyUrl = 'https://jobs.ashbyhq.com/examplecorp/2002';
    const ashbyDriver = new FixturePageDriver({
      fixtureMap: { [ashbyUrl]: resolve(repoRoot, 'examples/fixtures/ashby-form.html') },
    });
    try {
      const ashbyRes = await ashbyAdapter.run(ashbyDriver, jobFor(ashbyUrl), profile);
      expect(ashbyRes.status).toBe('done');
      expect(ashbyRes.verified).toBe(true);
      expect(ashbyRes.uploaded).toEqual(['resume']);
    } finally {
      ashbyDriver.close();
    }

    const leverUrl = 'https://jobs.lever.co/examplecorp/3001';
    const leverDriver = new FixturePageDriver({
      fixtureMap: { [leverUrl]: resolve(repoRoot, 'tests/fixtures/lever-form.html') },
    });
    try {
      const leverRes = await leverAdapter.run(leverDriver, jobFor(leverUrl), profile);
      expect(leverRes.status).toBe('done');
      expect(leverRes.verified).toBe(true);
      expect(leverRes.uploaded).toEqual(['resume']);
    } finally {
      leverDriver.close();
    }
  });

  it('prepared: dryRun fills fields and attaches files without submitting', async () => {
    const url = 'https://boards.greenhouse.io/examplecorp/jobs/1002';
    const driver = new FixturePageDriver({
      fixtureMap: { [url]: resolve(repoRoot, 'examples/fixtures/greenhouse-form.html') },
    });
    try {
      const res = await greenhouseAdapter.run(driver, jobFor(url), profile, { dryRun: true });
      observedStatuses.add(res.status);
      expect(res.status).toBe('prepared');
      expect(res.verified).toBe(false);
      expect(res.fields).toBeGreaterThanOrEqual(6);
      expect(res.uploaded).toEqual(['resume', 'cover_letter']);
    } finally {
      driver.close();
    }
  });

  it('blocked (captcha): detects captcha wall before touching form and never attempts fill or submit', async () => {
    const url = 'https://jobs.lever.co/examplecorp/3003';
    const driver = new FixturePageDriver({
      fixtureMap: { [url]: resolve(repoRoot, 'examples/fixtures/lever-captcha.html') },
    });
    try {
      const res = await leverAdapter.run(driver, jobFor(url), profile);
      observedStatuses.add(res.status);
      expect(res.status).toBe('blocked');
      expect(res.verified).toBe(false);
      expect(res.blocker?.kind).toBe('captcha');
      expect(res.fields).toBe(0);
      expect(res.uploaded).toEqual([]);
    } finally {
      driver.close();
    }
  });

  it('blocked (already-applied): detects duplicate application notice', async () => {
    const url = 'https://boards.greenhouse.io/examplecorp/jobs/1003';
    const driver = new FixturePageDriver({
      fixtureMap: { [url]: resolve(repoRoot, 'tests/fixtures/greenhouse-already-applied.html') },
    });
    try {
      const res = await greenhouseAdapter.run(driver, jobFor(url), profile);
      observedStatuses.add(res.status);
      expect(res.status).toBe('blocked');
      expect(res.verified).toBe(false);
      expect(res.blocker?.kind).toBe('already-applied');
    } finally {
      driver.close();
    }
  });

  it('failed: classifies validation errors returned after submit', async () => {
    const url = 'https://boards.greenhouse.io/examplecorp/jobs/1004';
    const driver = new FixturePageDriver({
      fixtureMap: { [url]: resolve(repoRoot, 'tests/fixtures/greenhouse-validation-form.html') },
    });
    try {
      const res = await greenhouseAdapter.run(driver, jobFor(url), profile);
      observedStatuses.add(res.status);
      expect(res.status).toBe('failed');
      expect(res.verified).toBe(false);
      expect(res.blocker?.kind).toBe('validation');
      expect(res.blocker?.detail).toContain('Security clearance code is required');
    } finally {
      driver.close();
    }
  });

  it('unverified: submit without confirmation marker is never recorded as done', async () => {
    const url = 'https://jobs.lever.co/examplecorp/3004';
    const driver = new FixturePageDriver({
      fixtureMap: { [url]: resolve(repoRoot, 'tests/fixtures/lever-unverified-form.html') },
    });
    try {
      const res = await leverAdapter.run(driver, jobFor(url), profile);
      observedStatuses.add(res.status);
      expect(res.status).toBe('unverified');
      expect(res.verified).toBe(false);
      expect(res.blocker?.kind).toBe('unverified-confirmation');
    } finally {
      driver.close();
    }
  });

  it('account-required: detects login/account wall before application form', async () => {
    const url = 'https://jobs.ashbyhq.com/examplecorp/2003';
    const driver = new FixturePageDriver({
      fixtureMap: { [url]: resolve(repoRoot, 'tests/fixtures/ashby-account-wall.html') },
    });
    try {
      const res = await ashbyAdapter.run(driver, jobFor(url), profile);
      observedStatuses.add(res.status);
      expect(res.status).toBe('account-required');
      expect(res.verified).toBe(false);
      expect(res.blocker?.kind).toBe('account-wall');
    } finally {
      driver.close();
    }
  });

  it('dead: detects closed/404 job posting', async () => {
    const url = 'https://jobs.lever.co/examplecorp/3005';
    const driver = new FixturePageDriver({
      fixtureMap: { [url]: resolve(repoRoot, 'tests/fixtures/lever-dead-posting.html') },
    });
    try {
      const res = await leverAdapter.run(driver, jobFor(url), profile);
      observedStatuses.add(res.status);
      expect(res.status).toBe('dead');
      expect(res.verified).toBe(false);
      expect(res.blocker?.kind).toBe('dead-posting');
    } finally {
      driver.close();
    }
  });

  it('error: captures unexpected navigation/driver exceptions cleanly', async () => {
    const url = 'https://boards.greenhouse.io/examplecorp/jobs/9999';
    const failingDriver: PageDriver = {
      url: () => url,
      goto: async () => {
        throw new Error('simulated navigation timeout');
      },
      title: async () => '',
      bodyText: async () => '',
      querySelector: async () => null,
      querySelectorAll: async () => [],
      waitForSettlement: async () => undefined,
    };
    const res = await greenhouseAdapter.run(failingDriver, jobFor(url), profile);
    observedStatuses.add(res.status);
    expect(res.status).toBe('error');
    expect(res.verified).toBe(false);
    expect(res.blocker?.kind).toBe('adapter-error');
    expect(res.blocker?.detail).toContain('simulated navigation timeout');
  });

  it('covers every single SubmissionStatus value', () => {
    for (const status of SUBMISSION_STATUSES) {
      expect(observedStatuses.has(status)).toBe(true);
    }
  });
});
