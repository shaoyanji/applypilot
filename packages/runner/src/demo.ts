import { readFileSync, rmSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import type { Profile } from '@applypilot/core';
import { SqliteRecorder } from '@applypilot/store';
import { FixturePageDriver } from './fixture-driver.js';
import { formatNdjson, runBatch } from './runner.js';

const __dirname = dirname(fileURLToPath(import.meta.url));
const repoRoot = resolve(__dirname, '../../..');

async function runDemo(): Promise<void> {
  const profilePath = resolve(repoRoot, 'examples/profile.example.json');
  const rawProfile = JSON.parse(readFileSync(profilePath, 'utf-8')) as Profile;
  const profile: Profile = {
    ...rawProfile,
    resumePath: rawProfile.resumePath ? resolve(repoRoot, rawProfile.resumePath) : undefined,
    coverLetterPath: rawProfile.coverLetterPath ? resolve(repoRoot, rawProfile.coverLetterPath) : undefined,
  };

  const dbPath = resolve(repoRoot, '.demo-state/demo.sqlite');
  rmSync(resolve(repoRoot, '.demo-state'), { recursive: true, force: true });

  const fixtureMap: Record<string, string> = {
    'https://boards.greenhouse.io/examplecorp/jobs/1001?utm_source=demo': resolve(
      repoRoot,
      'examples/fixtures/greenhouse-form.html',
    ),
    'https://jobs.ashbyhq.com/examplecorp/2002': resolve(
      repoRoot,
      'examples/fixtures/ashby-form.html',
    ),
    'https://jobs.lever.co/examplecorp/3003': resolve(
      repoRoot,
      'examples/fixtures/lever-captcha.html',
    ),
  };

  const urls = Object.keys(fixtureMap);
  const recorder = new SqliteRecorder(dbPath);

  try {
    process.stderr.write('# Pass 1: offline fixture replay (no network)\n');
    await runBatch({
      urls,
      profile,
      recorder,
      createPage: async () => {
        const driver = new FixturePageDriver({ fixtureMap });
        return { page: driver, close: () => driver.close() };
      },
      onResult: (result) => {
        process.stdout.write(`${formatNdjson(result)}\n`);
      },
    });

    process.stderr.write('\n# Pass 2: resume same batch (idempotency skips verified done)\n');
    const replayUrls = [
      'https://boards.greenhouse.io/examplecorp/jobs/1001?gh_src=referral',
      'https://jobs.ashbyhq.com/examplecorp/2002',
      'https://jobs.lever.co/examplecorp/3003',
    ];
    const replayFixtureMap: Record<string, string> = {
      ...fixtureMap,
      'https://boards.greenhouse.io/examplecorp/jobs/1001?gh_src=referral': resolve(
        repoRoot,
        'examples/fixtures/greenhouse-form.html',
      ),
    };

    await runBatch({
      urls: replayUrls,
      profile,
      recorder,
      createPage: async () => {
        const driver = new FixturePageDriver({ fixtureMap: replayFixtureMap });
        return { page: driver, close: () => driver.close() };
      },
      onResult: (result) => {
        process.stdout.write(`${formatNdjson(result)}\n`);
      },
    });

    const summary = recorder.list().map((r) => `${r.adapter}:${r.status}(verified=${r.verified},attempts=${r.attempts})`);
    process.stderr.write(`\n# SQLite read-back state: ${summary.join(', ')}\n`);
  } finally {
    recorder.close();
  }
}

runDemo().catch((err) => {
  console.error(err);
  process.exit(1);
});
