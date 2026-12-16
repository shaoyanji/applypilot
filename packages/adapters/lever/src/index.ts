import type { Adapter, AdapterRunOptions, JobContext, PageDriver, Profile, SubmissionResult } from '@applypilot/core';
import { runStandardAtsFlow, type AtsAdapterConfig } from '@applypilot/adapter-shared';

export const LEVER_CONFIG: AtsAdapterConfig = {
  name: 'lever',
  formSelectors: ['form#application-form', 'form[data-ats="lever"]', 'form.application-form'],
  submitSelectors: ['#btn-submit', 'button[data-qa="btn-submit"]', 'button[type="submit"]'],
  uploadSlots: [
    {
      kind: 'resume',
      selectors: ['input[name="resume"][type="file"]', 'input#resume-upload-input[type="file"]'],
      labelPattern: /\b(resume|cv)\b/i,
    },
    {
      kind: 'cover_letter',
      selectors: ['input[name="coverLetter"][type="file"]', 'input[name*="cover"][type="file"]'],
      labelPattern: /\b(cover[\s_-]*letter)\b/i,
    },
  ],
  validationErrorSelectors: [
    '.error-message',
    '.application-form-error',
    '[data-lever-error]',
    '[aria-invalid="true"]',
  ],
  confirmationSelectors: [
    '[data-qa="msg-submit-success"]',
    '[data-confirmation="lever"]',
    '.application-confirmation',
  ],
  confirmationPatterns: [
    /application submitted/i,
    /thank you for applying/i,
    /we received your application/i,
  ],
};

export const leverAdapter: Adapter = {
  name: 'lever',

  matches(url: string): boolean {
    const lower = url.toLowerCase();
    return lower.includes('jobs.lever.co') || lower.includes('jobs.eu.lever.co') || lower.includes('lever');
  },

  run(
    page: PageDriver,
    job: JobContext,
    profile: Profile,
    options?: AdapterRunOptions,
  ): Promise<SubmissionResult> {
    return runStandardAtsFlow(page, job, profile, LEVER_CONFIG, options);
  },
};
