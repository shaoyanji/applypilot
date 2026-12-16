import { mkdirSync } from 'node:fs';
import { dirname } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import {
  assertResultInvariants,
  type BlockerKind,
  type Recorder,
  type SubmissionRecord,
  type SubmissionResult,
  type SubmissionStatus,
} from '@applypilot/core';
import { SCHEMA_SQL } from './schema.js';

export class ReadBackVerificationError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'ReadBackVerificationError';
  }
}

export interface ApplicationEvent {
  id: number;
  normalizedUrl: string;
  adapter: string;
  status: SubmissionStatus;
  blockerKind: BlockerKind | null;
  blockerDetail: string | null;
  note: string;
  recordedAt: string;
}

interface ApplicationRow {
  normalized_url: string;
  raw_url: string;
  adapter: string;
  status: SubmissionStatus;
  blocker_kind: BlockerKind | null;
  blocker_detail: string | null;
  fields: number;
  uploaded_json: string;
  note: string;
  verified: number;
  attempts: number;
  created_at: string;
  updated_at: string;
}

interface EventRow {
  id: number;
  normalized_url: string;
  adapter: string;
  status: SubmissionStatus;
  blocker_kind: BlockerKind | null;
  blocker_detail: string | null;
  note: string;
  recorded_at: string;
}

function rowToRecord(row: ApplicationRow): SubmissionRecord {
  return {
    normalizedUrl: row.normalized_url,
    rawUrl: row.raw_url,
    adapter: row.adapter,
    status: row.status,
    blockerKind: row.blocker_kind,
    blockerDetail: row.blocker_detail,
    fields: row.fields,
    uploaded: JSON.parse(row.uploaded_json) as string[],
    note: row.note,
    verified: row.verified === 1,
    attempts: row.attempts,
    createdAt: row.created_at,
    updatedAt: row.updated_at,
  };
}

export class SqliteRecorder implements Recorder {
  private readonly db: DatabaseSync;

  constructor(dbPath: string = ':memory:') {
    if (dbPath !== ':memory:') {
      mkdirSync(dirname(dbPath), { recursive: true });
    }
    this.db = new DatabaseSync(dbPath);
    if (dbPath !== ':memory:') {
      this.db.exec('PRAGMA journal_mode = WAL;');
    }
    this.db.exec('PRAGMA foreign_keys = ON;');
    this.db.exec(SCHEMA_SQL);
  }

  hasCompleted(normalizedUrl: string): boolean {
    const stmt = this.db.prepare(
      'SELECT status, verified FROM applications WHERE normalized_url = ?',
    );
    const row = stmt.get(normalizedUrl) as { status: string; verified: number } | undefined;
    return row !== undefined && row.status === 'done' && row.verified === 1;
  }

  record(result: SubmissionResult): SubmissionRecord {
    assertResultInvariants(result);

    const existing = this.get(result.normalizedUrl);
    if (existing && existing.status === 'done' && existing.verified) {
      return existing;
    }

    const now = new Date().toISOString();
    const blockerKind = result.blocker?.kind ?? null;
    const blockerDetail = result.blocker?.detail ?? null;
    const uploadedJson = JSON.stringify(result.uploaded);
    const verifiedInt = result.verified ? 1 : 0;

    this.db.exec('BEGIN IMMEDIATE');
    try {
      this.db
        .prepare(
          `INSERT INTO applications (
             normalized_url, raw_url, adapter, status,
             blocker_kind, blocker_detail, fields, uploaded_json,
             note, verified, attempts, created_at, updated_at
           ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)
           ON CONFLICT(normalized_url) DO UPDATE SET
             raw_url        = excluded.raw_url,
             adapter        = excluded.adapter,
             status         = excluded.status,
             blocker_kind   = excluded.blocker_kind,
             blocker_detail = excluded.blocker_detail,
             fields         = excluded.fields,
             uploaded_json  = excluded.uploaded_json,
             note           = excluded.note,
             verified       = excluded.verified,
             attempts       = applications.attempts + 1,
             updated_at     = excluded.updated_at`,
        )
        .run(
          result.normalizedUrl,
          result.url,
          result.adapter,
          result.status,
          blockerKind,
          blockerDetail,
          result.fields,
          uploadedJson,
          result.note,
          verifiedInt,
          now,
          now,
        );

      this.db
        .prepare(
          `INSERT INTO application_events (
             normalized_url, adapter, status, blocker_kind, blocker_detail, note, recorded_at
           ) VALUES (?, ?, ?, ?, ?, ?, ?)`,
        )
        .run(
          result.normalizedUrl,
          result.adapter,
          result.status,
          blockerKind,
          blockerDetail,
          result.note,
          now,
        );

      this.db.exec('COMMIT');
    } catch (err) {
      this.db.exec('ROLLBACK');
      throw err;
    }

    // Read-back verification: re-read from SQLite and assert persisted fields match.
    const persisted = this.get(result.normalizedUrl);
    if (!persisted) {
      throw new ReadBackVerificationError(
        `Read-back verification failed: row missing after upsert for ${result.normalizedUrl}`,
      );
    }

    if (
      persisted.status !== result.status ||
      persisted.verified !== result.verified ||
      persisted.adapter !== result.adapter ||
      persisted.blockerKind !== blockerKind ||
      persisted.fields !== result.fields ||
      JSON.stringify(persisted.uploaded) !== uploadedJson ||
      persisted.note !== result.note
    ) {
      throw new ReadBackVerificationError(
        `Read-back verification mismatch for ${result.normalizedUrl}: expected status=${result.status} verified=${result.verified}, got status=${persisted.status} verified=${persisted.verified}`,
      );
    }

    return persisted;
  }

  get(normalizedUrl: string): SubmissionRecord | undefined {
    const row = this.db
      .prepare('SELECT * FROM applications WHERE normalized_url = ?')
      .get(normalizedUrl) as ApplicationRow | undefined;
    return row ? rowToRecord(row) : undefined;
  }

  list(): SubmissionRecord[] {
    const rows = this.db
      .prepare('SELECT * FROM applications ORDER BY updated_at DESC, normalized_url ASC')
      .all() as unknown as ApplicationRow[];
    return rows.map(rowToRecord);
  }

  listEvents(normalizedUrl: string): ApplicationEvent[] {
    const rows = this.db
      .prepare('SELECT * FROM application_events WHERE normalized_url = ? ORDER BY id ASC')
      .all(normalizedUrl) as unknown as EventRow[];
    return rows.map((row) => ({
      id: row.id,
      normalizedUrl: row.normalized_url,
      adapter: row.adapter,
      status: row.status,
      blockerKind: row.blocker_kind,
      blockerDetail: row.blocker_detail,
      note: row.note,
      recordedAt: row.recorded_at,
    }));
  }

  close(): void {
    this.db.close();
  }
}
