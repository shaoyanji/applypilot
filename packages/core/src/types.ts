export const SUBMISSION_STATUSES = [
  'done',
  'prepared',
  'blocked',
  'failed',
  'unverified',
  'account-required',
  'dead',
  'error',
] as const;

export type SubmissionStatus = (typeof SUBMISSION_STATUSES)[number];

export type BlockerKind =
  | 'captcha'
  | 'already-applied'
  | 'validation'
  | 'account-wall'
  | 'dead-posting'
  | 'unverified-confirmation'
  | 'upload-error'
  | 'unsupported-ats'
  | 'adapter-error';

export interface Blocker {
  kind: BlockerKind;
  detail: string;
  selector?: string;
}

export interface CustomAnswerRule {
  /** Case-insensitive regex pattern matched against question label or name. */
  pattern: string;
  answer: string;
}

export interface Profile {
  firstName: string;
  lastName: string;
  fullName?: string;
  email: string;
  phone: string;
  location: string;
  city?: string;
  country?: string;
  linkedinUrl?: string;
  githubUrl?: string;
  portfolioUrl?: string;
  websiteUrl?: string;
  workAuthorization?: string;
  requiresSponsorship?: boolean;
  noticePeriod?: string;
  /** ISO date string (YYYY-MM-DD) for earliest start date. */
  availableFrom?: string;
  salaryExpectation?: string;
  resumePath?: string;
  coverLetterPath?: string;
  /** Exact or substring key -> answer map for screening questions. */
  screeningAnswers?: Record<string, string>;
  /** Ordered regex rules for free-text or domain-specific screening questions. */
  customAnswers?: CustomAnswerRule[];
}

export interface JobContext {
  url: string;
  normalizedUrl: string;
  company?: string;
  title?: string;
  location?: string;
  description?: string;
}

export interface SubmissionResult {
  url: string;
  normalizedUrl: string;
  adapter: string;
  status: SubmissionStatus;
  blocker: Blocker | null;
  fields: number;
  uploaded: string[];
  note: string;
  /** Must be true for status === 'done'; enforced by core invariants and store. */
  verified: boolean;
  skipped?: boolean;
}

/**
 * Compact NDJSON wire format emitted by the CLI, one JSON object per line.
 */
export interface NdjsonStatusLine {
  url: string;
  status: SubmissionStatus;
  blocker: string | null;
  fields: number;
  uploaded: string[];
  note: string;
}

export interface PageOption {
  value: string;
  label: string;
}

export interface PageElement {
  tagName(): Promise<string>;
  getAttribute(name: string): Promise<string | null>;
  textContent(): Promise<string>;
  isVisible(): Promise<boolean>;
  isDisabled(): Promise<boolean>;
  fill(value: string): Promise<void>;
  check(): Promise<void>;
  click(): Promise<void>;
  selectOptionByLabel(label: string): Promise<boolean>;
  getOptions(): Promise<PageOption[]>;
  setInputFiles(filePaths: string | string[]): Promise<void>;
  getLabelText(): Promise<string>;
  getValue(): Promise<string>;
}

/**
 * Minimal structural subset of Playwright's Page API so adapters remain
 * independent of I/O and run identically against live Chromium or offline HTML fixtures.
 */
export interface PageDriver {
  url(): string;
  goto(url: string): Promise<{ status: number }>;
  title(): Promise<string>;
  bodyText(): Promise<string>;
  querySelector(selector: string): Promise<PageElement | null>;
  querySelectorAll(selector: string): Promise<PageElement[]>;
  waitForSettlement(timeoutMs?: number): Promise<void>;
}

export interface AdapterRunOptions {
  /** Fill fields and attach files, but stop before clicking the final submit button. */
  dryRun?: boolean;
  timeoutMs?: number;
}

export interface Adapter {
  readonly name: string;
  matches(url: string): boolean;
  run(
    page: PageDriver,
    job: JobContext,
    profile: Profile,
    options?: AdapterRunOptions,
  ): Promise<SubmissionResult>;
}

export interface SubmissionRecord {
  normalizedUrl: string;
  rawUrl: string;
  adapter: string;
  status: SubmissionStatus;
  blockerKind: BlockerKind | null;
  blockerDetail: string | null;
  fields: number;
  uploaded: string[];
  note: string;
  verified: boolean;
  attempts: number;
  createdAt: string;
  updatedAt: string;
}

export interface Recorder {
  hasCompleted(normalizedUrl: string): boolean | Promise<boolean>;
  record(result: SubmissionResult): SubmissionRecord | Promise<SubmissionRecord>;
  get(normalizedUrl: string): SubmissionRecord | undefined | Promise<SubmissionRecord | undefined>;
  list(): SubmissionRecord[] | Promise<SubmissionRecord[]>;
}
