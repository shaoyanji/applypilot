import { describe, expect, it } from 'vitest';
import {
  VerificationInvariantError,
  assertResultInvariants,
  detectDateFormat,
  formatDateForField,
  normalizeJobUrl,
  resolveFieldAnswer,
  toNdjsonLine,
  type JobContext,
  type Profile,
  type SubmissionResult,
} from '@applypilot/core';

const syntheticProfile: Profile = {
  firstName: 'Ada',
  lastName: 'Example',
  email: 'ada.example@example.com',
  phone: '+1 555 0100',
  location: 'Example City, Exampleland',
  city: 'Example City',
  country: 'Exampleland',
  linkedinUrl: 'https://example.com/in/ada-example',
  githubUrl: 'https://example.com/ada-example',
  workAuthorization: 'Authorized to work',
  requiresSponsorship: false,
  noticePeriod: '4 weeks',
  availableFrom: '2026-07-01',
  salaryExpectation: '95000',
  screeningAnswers: {
    'years of typescript': '6',
  },
  customAnswers: [{ pattern: 'preferred.*language', answer: 'TypeScript and Go' }],
};

const sampleJob: JobContext = {
  url: 'https://boards.greenhouse.io/examplecorp/jobs/1001',
  normalizedUrl: 'https://boards.greenhouse.io/examplecorp/jobs/1001',
  company: 'ExampleCorp',
  title: 'Platform Engineer',
};

describe('normalizeJobUrl', () => {
  it('strips tracking params, hash, and trailing slash while keeping job IDs', () => {
    const a = normalizeJobUrl('HTTPS://Boards.Greenhouse.IO/examplecorp/jobs/1001/?utm_source=board&gh_src=abc&gh_jid=99#apply');
    const b = normalizeJobUrl('https://boards.greenhouse.io/examplecorp/jobs/1001?gh_jid=99&ref=newsletter');
    expect(a).toBe('https://boards.greenhouse.io/examplecorp/jobs/1001?gh_jid=99');
    expect(b).toBe(a);
  });

  it('rejects empty or invalid URLs', () => {
    expect(() => normalizeJobUrl('')).toThrow();
    expect(() => normalizeJobUrl('not-a-url')).toThrow();
  });
});

describe('resolveFieldAnswer & date formatting', () => {
  it('formats dates for ISO, EU, and US hints', () => {
    expect(formatDateForField('2026-07-01', 'iso')).toBe('2026-07-01');
    expect(formatDateForField('2026-07-01', 'eu')).toBe('01.07.2026');
    expect(formatDateForField('2026-07-01', 'us')).toBe('07/01/2026');
    expect(detectDateFormat({ label: 'Earliest Start Date', placeholder: 'DD.MM.YYYY' })).toBe('eu');
    expect(detectDateFormat({ label: 'Start Date', placeholder: 'MM/DD/YYYY' })).toBe('us');
    expect(detectDateFormat({ label: 'Start Date', inputType: 'date' })).toBe('iso');
  });

  it('maps standard fields, screening keywords, and custom regex rules', () => {
    expect(resolveFieldAnswer({ label: 'First Name' }, syntheticProfile, sampleJob)).toBe('Ada');
    expect(resolveFieldAnswer({ label: 'Last Name' }, syntheticProfile, sampleJob)).toBe('Example');
    expect(resolveFieldAnswer({ label: 'Full Name' }, syntheticProfile, sampleJob)).toBe('Ada Example');
    expect(resolveFieldAnswer({ label: 'Will you require visa sponsorship?' }, syntheticProfile, sampleJob)).toBe('No');
    expect(resolveFieldAnswer({ label: 'How many years of TypeScript experience?' }, syntheticProfile, sampleJob)).toBe('6');
    expect(resolveFieldAnswer({ label: 'Preferred programming language' }, syntheticProfile, sampleJob)).toBe('TypeScript and Go');
    expect(resolveFieldAnswer({ label: 'Earliest Start Date', placeholder: 'DD.MM.YYYY' }, syntheticProfile, sampleJob)).toBe('01.07.2026');
  });
});

describe('assertResultInvariants & NDJSON projection', () => {
  it('rejects status="done" unless verified === true and blocker === null', () => {
    const unverifiedDone: SubmissionResult = {
      url: sampleJob.url,
      normalizedUrl: sampleJob.normalizedUrl,
      adapter: 'greenhouse',
      status: 'done',
      blocker: null,
      fields: 5,
      uploaded: ['resume'],
      note: 'claimed done without assertion',
      verified: false,
    };
    expect(() => assertResultInvariants(unverifiedDone)).toThrow(VerificationInvariantError);
  });

  it('formats NDJSON status line with expected keys', () => {
    const line = toNdjsonLine({
      url: sampleJob.url,
      normalizedUrl: sampleJob.normalizedUrl,
      adapter: 'greenhouse',
      status: 'blocked',
      blocker: { kind: 'captcha', detail: 'hCaptcha detected' },
      fields: 0,
      uploaded: [],
      note: 'blocked by captcha wall',
      verified: false,
    });
    expect(line).toEqual({
      url: sampleJob.url,
      status: 'blocked',
      blocker: 'captcha: hCaptcha detected',
      fields: 0,
      uploaded: [],
      note: 'blocked by captcha wall',
    });
  });
});
