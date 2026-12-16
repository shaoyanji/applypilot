import type { Adapter, AdapterRunOptions, JobContext, PageDriver, Profile, SubmissionResult } from '@applypilot/core';
import { runStandardAtsFlow, type AtsAdapterConfig } from '@applypilot/adapter-shared';

export const ASHBY_CONFIG: AtsAdapterConfig = {
  name: 'ashby',
  formSelectors: ['form[data-ats="ashby"]', 'form.ashby-application-form', 'form[id*="ashby"]'],
  submitSelectors: ['button[data-ashby-submit]', 'button.ashby-application-form-submit-button', 'button[type="submit"]'],
  uploadSlots: [
    {
      kind: 'resume',
      selectors: ['input[name="_systemfield_resume"][type="file"]', 'input[data-field="resume"][type="file"]'],
      labelPattern: /\b(resume|cv)\b/i,
    },
    {
      kind: 'cover_letter',
      selectors: ['input[name="_systemfield_cover_letter"][type="file"]', 'input[data-field="cover_letter"][type="file"]'],
      labelPattern: /\b(cover[\s_-]*letter)\b/i,
    },
  ],
  validationErrorSelectors: [
    '.ashby-application-form-error',
    '[data-ashby-error]',
    '[aria-invalid="true"]',
  ],
  confirmationSelectors: [
    '[data-ashby-confirmation]',
    '.ashby-application-confirmation',
    '[data-confirmation="ashby"]',
  ],
  confirmationPatterns: [
    /application submitted/i,
    /thank you for applying/i,
    /we have received your application/i,
  ],
};

export const ashbyAdapter: Adapter = {
  name: 'ashby',

  matches(url: string): boolean {
    const lower = url.toLowerCase();
    return lower.includes('jobs.ashbyhq.com') || lower.includes('ashbyhq.com') || lower.includes('ashby');
  },

  run(
    page: PageDriver,
    job: JobContext,
    profile: Profile,
    options?: AdapterRunOptions,
  ): Promise<SubmissionResult> {
    return runStandardAtsFlow(page, job, profile, ASHBY_CONFIG, options);
  },
};
