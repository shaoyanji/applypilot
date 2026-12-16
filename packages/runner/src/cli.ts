import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import type { Profile } from '@applypilot/core';
import { SqliteRecorder } from '@applypilot/store';
import { FixturePageDriver } from './fixture-driver.js';
import { PlaywrightPageDriver } from './playwright-driver.js';
import { formatNdjson, runBatch } from './runner.js';

interface CliArgs {
  profilePath: string;
  dbPath: string;
  urlsFile?: string;
  fixtureMapPath?: string;
  dryRun: boolean;
  headless: boolean;
  urls: string[];
}

function parseArgs(argv: string[]): CliArgs {
  const args: CliArgs = {
    profilePath: 'examples/profile.example.json',
    dbPath: '.demo-state/applypilot.sqlite',
    dryRun: false,
    headless: true,
    urls: [],
  };

  for (let i = 0; i < argv.length; i += 1) {
    const token = argv[i];
    if (!token) continue;
    if (token === '--profile' && argv[i + 1]) {
      args.profilePath = argv[++i]!;
    } else if (token === '--db' && argv[i + 1]) {
      args.dbPath = argv[++i]!;
    } else if (token === '--urls-file' && argv[i + 1]) {
      args.urlsFile = argv[++i]!;
    } else if (token === '--fixture-map' && argv[i + 1]) {
      args.fixtureMapPath = argv[++i]!;
    } else if (token === '--dry-run') {
      args.dryRun = true;
    } else if (token === '--headed') {
      args.headless = false;
    } else if (token === '--help' || token === '-h') {
      console.error(
        'Usage: applypilot [--profile <path>] [--db <sqlite>] [--urls-file <file>] [--fixture-map <json>] [--dry-run] [url ...]',
      );
      process.exit(0);
    } else if (!token.startsWith('--')) {
      args.urls.push(token);
    }
  }

  return args;
}

async function main(): Promise<void> {
  const args = parseArgs(process.argv.slice(2));
  const profile = JSON.parse(readFileSync(resolve(args.profilePath), 'utf-8')) as Profile;

  if (args.urlsFile) {
    const lines = readFileSync(resolve(args.urlsFile), 'utf-8')
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter((line) => line.length > 0 && !line.startsWith('#'));
    args.urls.push(...lines);
  }

  if (args.urls.length === 0) {
    console.error('No URLs supplied. Pass URLs as arguments or via --urls-file.');
    process.exit(1);
  }

  const recorder = new SqliteRecorder(args.dbPath);

  try {
    if (args.fixtureMapPath || args.urls.every((u) => u.startsWith('file://'))) {
      const fixtureMap = args.fixtureMapPath
        ? (JSON.parse(readFileSync(resolve(args.fixtureMapPath), 'utf-8')) as Record<string, string>)
        : {};
      await runBatch({
        urls: args.urls,
        profile,
        recorder,
        dryRun: args.dryRun,
        createPage: async () => {
          const driver = new FixturePageDriver({ fixtureMap });
          return { page: driver, close: () => driver.close() };
        },
        onResult: (result) => {
          process.stdout.write(`${formatNdjson(result)}\n`);
        },
      });
    } else {
      const { chromium } = await import('playwright-core');
      const browser = await chromium.launch({ headless: args.headless });
      try {
        await runBatch({
          urls: args.urls,
          profile,
          recorder,
          dryRun: args.dryRun,
          createPage: async () => {
            const context = await browser.newContext();
            const page = await context.newPage();
            return {
              page: new PlaywrightPageDriver(page),
              close: async () => {
                await context.close();
              },
            };
          },
          onResult: (result) => {
            process.stdout.write(`${formatNdjson(result)}\n`);
          },
        });
      } finally {
        await browser.close();
      }
    }
  } finally {
    recorder.close();
  }
}

main().catch((err) => {
  console.error(err instanceof Error ? err.message : String(err));
  process.exit(1);
});
