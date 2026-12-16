import {
  assertResultInvariants,
  normalizeJobUrl,
  toNdjsonLine,
  type Adapter,
  type JobContext,
  type PageDriver,
  type Profile,
  type Recorder,
  type SubmissionResult,
} from '@applypilot/core';
import { greenhouseAdapter } from '@applypilot/adapter-greenhouse';
import { ashbyAdapter } from '@applypilot/adapter-ashby';
import { leverAdapter } from '@applypilot/adapter-lever';

export const DEFAULT_ADAPTERS: Adapter[] = [greenhouseAdapter, ashbyAdapter, leverAdapter];

export interface RunBatchOptions {
  urls: string[];
  profile: Profile;
  recorder: Recorder;
  createPage: () => Promise<{ page: PageDriver; close: () => Promise<void> | void }>;
  adapters?: Adapter[];
  dryRun?: boolean;
  timeoutMs?: number;
  onResult?: (result: SubmissionResult) => void;
}

export function selectAdapter(url: string, adapters: Adapter[] = DEFAULT_ADAPTERS): Adapter | null {
  return adapters.find((adapter) => adapter.matches(url)) ?? null;
}

/**
 * Runs a list of job URLs one at a time with idempotency, strict verification,
 * and durable read-back recording.
 */
export async function runBatch(options: RunBatchOptions): Promise<SubmissionResult[]> {
  const adapters = options.adapters ?? DEFAULT_ADAPTERS;
  const results: SubmissionResult[] = [];

  for (const rawUrl of options.urls) {
    const trimmed = rawUrl.trim();
    if (!trimmed || trimmed.startsWith('#')) {
      continue;
    }

    let normalizedUrl: string;
    try {
      normalizedUrl = normalizeJobUrl(trimmed);
    } catch (err) {
      const result: SubmissionResult = {
        url: trimmed,
        normalizedUrl: trimmed,
        adapter: 'none',
        status: 'error',
        blocker: {
          kind: 'adapter-error',
          detail: err instanceof Error ? err.message : String(err),
        },
        fields: 0,
        uploaded: [],
        note: 'invalid job URL',
        verified: false,
      };
      results.push(result);
      options.onResult?.(result);
      continue;
    }

    // Reload idempotency state per URL from the durable store so restarts resume cleanly.
    const alreadyDone = await options.recorder.hasCompleted(normalizedUrl);
    if (alreadyDone) {
      const existing = await options.recorder.get(normalizedUrl);
      const skippedResult: SubmissionResult = {
        url: trimmed,
        normalizedUrl,
        adapter: existing?.adapter ?? 'unknown',
        status: 'done',
        blocker: null,
        fields: 0,
        uploaded: [],
        note: 'skipped: already recorded as verified done',
        verified: true,
        skipped: true,
      };
      results.push(skippedResult);
      options.onResult?.(skippedResult);
      continue;
    }

    const adapter = selectAdapter(normalizedUrl, adapters);
    if (!adapter) {
      const unsupported: SubmissionResult = {
        url: trimmed,
        normalizedUrl,
        adapter: 'none',
        status: 'error',
        blocker: {
          kind: 'unsupported-ats',
          detail: `No adapter registered for URL: ${normalizedUrl}`,
        },
        fields: 0,
        uploaded: [],
        note: 'unsupported ATS platform',
        verified: false,
      };
      await options.recorder.record(unsupported);
      results.push(unsupported);
      options.onResult?.(unsupported);
      continue;
    }

    const job: JobContext = { url: trimmed, normalizedUrl };
    const handle = await options.createPage();
    let result: SubmissionResult;
    try {
      result = await adapter.run(handle.page, job, options.profile, {
        dryRun: options.dryRun,
        timeoutMs: options.timeoutMs,
      });
    } catch (err) {
      result = {
        url: trimmed,
        normalizedUrl,
        adapter: adapter.name,
        status: 'error',
        blocker: {
          kind: 'adapter-error',
          detail: err instanceof Error ? err.message : String(err),
        },
        fields: 0,
        uploaded: [],
        note: `unexpected runner error: ${err instanceof Error ? err.message : String(err)}`,
        verified: false,
      };
    } finally {
      await handle.close();
    }

    assertResultInvariants(result);
    await options.recorder.record(result);
    results.push(result);
    options.onResult?.(result);
  }

  return results;
}

export function formatNdjson(result: SubmissionResult): string {
  return JSON.stringify(toNdjsonLine(result));
}
