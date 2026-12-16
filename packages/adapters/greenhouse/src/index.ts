import type { Adapter, AdapterRunOptions, JobContext, PageDriver, Profile, SubmissionResult } from '@applypilot/core';
import { runStandardAtsFlow, type AtsAdapterConfig } from '@applypilot/adapter-shared';

export const GREENHOUSE_CONFIG: AtsAdapterConfig = {
  name: 'greenhouse',
  formSelectors: ['form#application_form', 'form[data-ats="greenhouse"]', 'form.application-form'],
  submitSelectors: ['#submit_app', 'button[type="submit"]', 'input[type="submit"]'],
  uploadSlots: [
    {
      kind: 'resume',
      selectors: ['input#resume[type="file"]', 'input[name*="resume"][type="file"]'],
      labelPattern: /\b(resume|cv|curriculum vitae)\b/i,
    },
    {
      kind: 'cover_letter',
      selectors: ['input#cover_letter[type="file"]', 'input[name*="cover_letter"][type="file"]'],
      labelPattern: /\b(cover[\s_-]*letter|motivation)\b/i,
    },
  ],
  validationErrorSelectors: [
    '.field_with_errors',
    '.application-error',
    '[data-greenhouse-error]',
    '[aria-invalid="true"]',
  ],
  confirmationSelectors: [
    '#application_confirmation',
    '[data-confirmation="greenhouse"]',
    '.application-confirmation',
  ],
  confirmationPatterns: [
    /thank you for applying/i,
    /your application has been (received|submitted)/i,
    /application confirmation/i,
  ],
};

export const greenhouseAdapter: Adapter = {
  name: 'greenhouse',

  matches(url: string): boolean {
    const lower = url.toLowerCase();
    return (
      lower.includes('boards.greenhouse.io') ||
      lower.includes('job-boards.greenhouse.io') ||
      lower.includes('greenhouse.io/') ||
      lower.includes('greenhouse')
    );
  },

  run(
    page: PageDriver,
    job: JobContext,
    profile: Profile,
    options?: AdapterRunOptions,
  ): Promise<SubmissionResult> {
    return runStandardAtsFlow(page, job, profile, GREENHOUSE_CONFIG, options);
  },
};
