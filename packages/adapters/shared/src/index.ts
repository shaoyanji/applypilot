import {
  assertResultInvariants,
  resolveFieldAnswer,
  type AdapterRunOptions,
  type Blocker,
  type JobContext,
  type PageDriver,
  type PageElement,
  type Profile,
  type SubmissionResult,
  type SubmissionStatus,
} from '@applypilot/core';

export interface UploadSlot {
  kind: 'resume' | 'cover_letter';
  selectors: string[];
  labelPattern: RegExp;
}

export interface AtsAdapterConfig {
  name: string;
  formSelectors: string[];
  submitSelectors: string[];
  uploadSlots: UploadSlot[];
  validationErrorSelectors: string[];
  confirmationSelectors: string[];
  confirmationPatterns: RegExp[];
  deadPostingSelectors?: string[];
  deadPostingPatterns?: RegExp[];
  accountWallSelectors?: string[];
  accountWallPatterns?: RegExp[];
  alreadyAppliedSelectors?: string[];
  alreadyAppliedPatterns?: RegExp[];
  captchaSelectors?: string[];
}

const DEFAULT_CAPTCHA_SELECTORS = [
  '.g-recaptcha',
  '.h-captcha',
  '.cf-turnstile',
  '[data-sitekey]',
  '[data-captcha]',
  'iframe[src*="recaptcha"]',
  'iframe[src*="hcaptcha"]',
  'iframe[src*="challenges.cloudflare.com/turnstile"]',
];

const DEFAULT_DEAD_PATTERNS = [
  /no longer accepting applications/i,
  /this (job|position|role) (has been filled|is closed|is no longer available|has expired)/i,
  /posting (not found|closed|expired)/i,
  /404\s*[-–—]?\s*(page|job) not found/i,
];

const DEFAULT_ACCOUNT_WALL_PATTERNS = [
  /sign in to apply/i,
  /create an account to apply/i,
  /log in to continue your application/i,
  /account required to apply/i,
];

const DEFAULT_ALREADY_APPLIED_PATTERNS = [
  /you have already applied/i,
  /already submitted an application/i,
  /duplicate application detected/i,
];

const DEFAULT_VALIDATION_SELECTORS = [
  '[aria-invalid="true"]',
  '.field-error',
  '.error-message',
  '.validation-error',
  '[role="alert"][data-error]',
];

function makeResult(
  adapter: string,
  job: JobContext,
  status: SubmissionStatus,
  blocker: Blocker | null,
  fields: number,
  uploaded: string[],
  note: string,
  verified: boolean,
): SubmissionResult {
  return assertResultInvariants({
    url: job.url,
    normalizedUrl: job.normalizedUrl,
    adapter,
    status,
    blocker,
    fields,
    uploaded,
    note,
    verified,
  });
}

async function firstVisible(page: PageDriver, selectors: string[]): Promise<{ selector: string; el: PageElement } | null> {
  for (const selector of selectors) {
    const el = await page.querySelector(selector);
    if (el && (await el.isVisible())) {
      return { selector, el };
    }
  }
  return null;
}

async function detectCaptcha(page: PageDriver, extraSelectors: string[] = []): Promise<Blocker | null> {
  const selectors = [...extraSelectors, ...DEFAULT_CAPTCHA_SELECTORS];
  const hit = await firstVisible(page, selectors);
  if (hit) {
    return {
      kind: 'captcha',
      detail: `CAPTCHA wall detected (${hit.selector}); ApplyPilot never attempts to solve CAPTCHAs`,
      selector: hit.selector,
    };
  }
  return null;
}

async function detectPreFlight(
  page: PageDriver,
  httpStatus: number,
  config: AtsAdapterConfig,
): Promise<{ status: SubmissionStatus; blocker: Blocker; note: string } | null> {
  const bodyText = await page.bodyText();

  if (httpStatus === 404 || httpStatus === 410) {
    return {
      status: 'dead',
      blocker: { kind: 'dead-posting', detail: `HTTP ${httpStatus} returned for job posting` },
      note: `dead posting (HTTP ${httpStatus})`,
    };
  }

  const deadHit = await firstVisible(page, config.deadPostingSelectors ?? ['[data-status="dead"]', '.job-closed']);
  if (deadHit) {
    return {
      status: 'dead',
      blocker: { kind: 'dead-posting', detail: (await deadHit.el.textContent()).trim() || 'Job posting closed', selector: deadHit.selector },
      note: 'dead posting detected',
    };
  }
  for (const pattern of [...(config.deadPostingPatterns ?? []), ...DEFAULT_DEAD_PATTERNS]) {
    if (pattern.test(bodyText)) {
      return {
        status: 'dead',
        blocker: { kind: 'dead-posting', detail: `Matched closed-posting marker: ${pattern.source}` },
        note: 'dead posting detected',
      };
    }
  }

  const accountHit = await firstVisible(page, config.accountWallSelectors ?? ['[data-account-wall]', 'form[data-auth="login"]']);
  if (accountHit) {
    return {
      status: 'account-required',
      blocker: { kind: 'account-wall', detail: (await accountHit.el.textContent()).trim() || 'Login wall detected', selector: accountHit.selector },
      note: 'account required before application form',
    };
  }
  for (const pattern of [...(config.accountWallPatterns ?? []), ...DEFAULT_ACCOUNT_WALL_PATTERNS]) {
    if (pattern.test(bodyText)) {
      return {
        status: 'account-required',
        blocker: { kind: 'account-wall', detail: `Matched login-wall marker: ${pattern.source}` },
        note: 'account required before application form',
      };
    }
  }

  const alreadyHit = await firstVisible(page, config.alreadyAppliedSelectors ?? ['[data-already-applied]', '.already-applied']);
  if (alreadyHit) {
    return {
      status: 'blocked',
      blocker: { kind: 'already-applied', detail: (await alreadyHit.el.textContent()).trim() || 'Already applied', selector: alreadyHit.selector },
      note: 'already applied to this posting',
    };
  }
  for (const pattern of [...(config.alreadyAppliedPatterns ?? []), ...DEFAULT_ALREADY_APPLIED_PATTERNS]) {
    if (pattern.test(bodyText)) {
      return {
        status: 'blocked',
        blocker: { kind: 'already-applied', detail: `Matched already-applied marker: ${pattern.source}` },
        note: 'already applied to this posting',
      };
    }
  }

  const captcha = await detectCaptcha(page, config.captchaSelectors);
  if (captcha) {
    return {
      status: 'blocked',
      blocker: captcha,
      note: 'blocked by captcha wall (never attempted)',
    };
  }

  return null;
}

async function selectByOptionText(el: PageElement, desired: string): Promise<boolean> {
  if (await el.selectOptionByLabel(desired)) {
    return true;
  }
  const options = await el.getOptions();
  const needle = desired.trim().toLowerCase();
  const match = options.find((opt) => {
    const label = opt.label.trim().toLowerCase();
    const val = opt.value.trim().toLowerCase();
    return label === needle || val === needle || label.includes(needle) || needle.includes(label);
  });
  if (match) {
    return el.selectOptionByLabel(match.label);
  }
  return false;
}

async function fillFields(page: PageDriver, formSelector: string, job: JobContext, profile: Profile): Promise<number> {
  const inputs = await page.querySelectorAll(`${formSelector} input, ${formSelector} textarea, ${formSelector} select`);
  let filledCount = 0;

  for (const el of inputs) {
    if (!(await el.isVisible()) || (await el.isDisabled())) {
      continue;
    }

    const tag = (await el.tagName()).toLowerCase();
    const type = ((await el.getAttribute('type')) ?? 'text').toLowerCase();

    if (tag === 'input' && ['hidden', 'submit', 'button', 'reset', 'file', 'image'].includes(type)) {
      continue;
    }

    const label = await el.getLabelText();
    const name = (await el.getAttribute('name')) ?? undefined;
    const id = (await el.getAttribute('id')) ?? undefined;
    const placeholder = (await el.getAttribute('placeholder')) ?? undefined;
    const required = (await el.getAttribute('required')) !== null || (await el.getAttribute('aria-required')) === 'true';

    if (tag === 'input' && type === 'checkbox') {
      const hint = `${label} ${name ?? ''}`.toLowerCase();
      if (required && /(privacy|consent|terms|agree|acknowledge|gdpr|data)/.test(hint)) {
        await el.check();
        filledCount += 1;
      }
      continue;
    }

    if (tag === 'input' && type === 'radio') {
      continue;
    }

    const answer = resolveFieldAnswer({ label, name, id, placeholder, inputType: type, required }, profile, job);
    if (answer === null) {
      continue;
    }

    if (tag === 'select') {
      const selected = await selectByOptionText(el, answer);
      if (selected) {
        filledCount += 1;
      }
    } else {
      await el.fill(answer);
      filledCount += 1;
    }
  }

  return filledCount;
}

async function uploadFilesInOrder(
  page: PageDriver,
  formSelector: string,
  profile: Profile,
  slots: UploadSlot[],
): Promise<string[]> {
  const uploaded: string[] = [];
  const fileInputs = await page.querySelectorAll(`${formSelector} input[type="file"]`);

  // Upload strictly in slot order (resume first, then cover_letter) so ATS parsers
  // that auto-populate fields from the resume run before secondary attachments.
  for (const slot of slots) {
    const filePath = slot.kind === 'resume' ? profile.resumePath : profile.coverLetterPath;
    if (!filePath) {
      continue;
    }

    let target: PageElement | null = null;
    for (const selector of slot.selectors) {
      const candidate = await page.querySelector(selector);
      if (candidate) {
        target = candidate;
        break;
      }
    }

    if (!target) {
      for (const candidate of fileInputs) {
        const label = await candidate.getLabelText();
        const name = (await candidate.getAttribute('name')) ?? '';
        const id = (await candidate.getAttribute('id')) ?? '';
        if (slot.labelPattern.test(`${label} ${name} ${id}`)) {
          target = candidate;
          break;
        }
      }
    }

    if (target) {
      await target.setInputFiles(filePath);
      uploaded.push(slot.kind);
    }
  }

  return uploaded;
}

async function detectValidationErrors(page: PageDriver, extraSelectors: string[]): Promise<Blocker | null> {
  const selectors = [...extraSelectors, ...DEFAULT_VALIDATION_SELECTORS];
  const messages: string[] = [];
  let firstSelector: string | undefined;

  for (const selector of selectors) {
    const elements = await page.querySelectorAll(selector);
    for (const el of elements) {
      if (!(await el.isVisible())) {
        continue;
      }
      if (!firstSelector) {
        firstSelector = selector;
      }
      const text = (await el.textContent()).trim();
      const label = await el.getLabelText();
      if (text) {
        messages.push(text);
      } else if (label) {
        messages.push(`Invalid field: ${label}`);
      } else {
        messages.push(`Validation error at ${selector}`);
      }
    }
  }

  if (messages.length > 0) {
    const unique = [...new Set(messages)];
    return {
      kind: 'validation',
      detail: unique.join('; '),
      selector: firstSelector,
    };
  }
  return null;
}

async function assertConfirmationPage(page: PageDriver, config: AtsAdapterConfig): Promise<string | null> {
  const selectorHit = await firstVisible(page, config.confirmationSelectors);
  if (selectorHit) {
    const text = (await selectorHit.el.textContent()).replace(/\s+/g, ' ').trim();
    return text || `Confirmed via ${selectorHit.selector}`;
  }

  const bodyText = await page.bodyText();
  for (const pattern of config.confirmationPatterns) {
    const match = pattern.exec(bodyText);
    if (match) {
      return `Confirmed via text marker "${match[0]}"`;
    }
  }

  return null;
}

/**
 * Executes the shared verified-outcome lifecycle for an ATS adapter:
 * 1. Navigate & pre-flight check (dead, account-required, already-applied, captcha)
 * 2. Upload documents in deterministic order (resume before cover letter)
 * 3. Fill matched fields (label matching, select-by-option-text, date formats)
 * 4. Stop here when dryRun === true -> 'prepared'
 * 5. Submit, settle, classify post-submit captcha/already-applied/validation errors
 * 6. Assert explicit confirmation page -> 'done' (verified: true), else 'unverified'
 */
export async function runStandardAtsFlow(
  page: PageDriver,
  job: JobContext,
  profile: Profile,
  config: AtsAdapterConfig,
  options: AdapterRunOptions = {},
): Promise<SubmissionResult> {
  try {
    const nav = await page.goto(job.url);
    await page.waitForSettlement(options.timeoutMs);

    const preFlight = await detectPreFlight(page, nav.status, config);
    if (preFlight) {
      return makeResult(config.name, job, preFlight.status, preFlight.blocker, 0, [], preFlight.note, false);
    }

    const formHit = await firstVisible(page, config.formSelectors);
    if (!formHit) {
      return makeResult(
        config.name,
        job,
        'error',
        { kind: 'adapter-error', detail: `Application form not found for ${config.name}` },
        0,
        [],
        'application form selector not found',
        false,
      );
    }

    const uploaded = await uploadFilesInOrder(page, formHit.selector, profile, config.uploadSlots);
    const fields = await fillFields(page, formHit.selector, job, profile);

    if (options.dryRun) {
      return makeResult(
        config.name,
        job,
        'prepared',
        null,
        fields,
        uploaded,
        `dry-run: filled ${fields} fields and attached ${uploaded.length} file(s)`,
        false,
      );
    }

    const submitHit = await firstVisible(page, config.submitSelectors);
    if (!submitHit) {
      return makeResult(
        config.name,
        job,
        'error',
        { kind: 'adapter-error', detail: `Submit button not found for ${config.name}` },
        fields,
        uploaded,
        'submit button not found',
        false,
      );
    }

    await submitHit.el.click();
    await page.waitForSettlement(options.timeoutMs);

    const postCaptcha = await detectCaptcha(page, config.captchaSelectors);
    if (postCaptcha) {
      return makeResult(config.name, job, 'blocked', postCaptcha, fields, uploaded, 'captcha appeared on submit', false);
    }

    const alreadyApplied = await firstVisible(
      page,
      config.alreadyAppliedSelectors ?? ['[data-already-applied]', '.already-applied'],
    );
    if (alreadyApplied) {
      return makeResult(
        config.name,
        job,
        'blocked',
        { kind: 'already-applied', detail: (await alreadyApplied.el.textContent()).trim() || 'Already applied', selector: alreadyApplied.selector },
        fields,
        uploaded,
        'already applied detected after submit',
        false,
      );
    }

    const validationBlocker = await detectValidationErrors(page, config.validationErrorSelectors);
    if (validationBlocker) {
      return makeResult(
        config.name,
        job,
        'failed',
        validationBlocker,
        fields,
        uploaded,
        `validation failed: ${validationBlocker.detail}`,
        false,
      );
    }

    const confirmationNote = await assertConfirmationPage(page, config);
    if (confirmationNote) {
      return makeResult(config.name, job, 'done', null, fields, uploaded, confirmationNote, true);
    }

    return makeResult(
      config.name,
      job,
      'unverified',
      {
        kind: 'unverified-confirmation',
        detail: 'Submit completed without validation errors, but employer confirmation marker was not asserted',
      },
      fields,
      uploaded,
      'submitted but confirmation page could not be verified',
      false,
    );
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    return makeResult(
      config.name,
      job,
      'error',
      { kind: 'adapter-error', detail: message },
      0,
      [],
      `adapter error: ${message}`,
      false,
    );
  }
}
