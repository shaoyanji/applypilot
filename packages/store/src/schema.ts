export const SCHEMA_SQL = `
CREATE TABLE IF NOT EXISTS applications (
  normalized_url TEXT PRIMARY KEY,
  raw_url        TEXT NOT NULL,
  adapter        TEXT NOT NULL,
  status         TEXT NOT NULL CHECK (
    status IN ('done', 'prepared', 'blocked', 'failed', 'unverified', 'account-required', 'dead', 'error')
  ),
  blocker_kind   TEXT,
  blocker_detail TEXT,
  fields         INTEGER NOT NULL DEFAULT 0,
  uploaded_json  TEXT NOT NULL DEFAULT '[]',
  note           TEXT NOT NULL DEFAULT '',
  verified       INTEGER NOT NULL DEFAULT 0 CHECK (verified IN (0, 1)),
  attempts       INTEGER NOT NULL DEFAULT 1,
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL,
  CHECK (status != 'done' OR verified = 1)
);

CREATE TABLE IF NOT EXISTS application_events (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,
  normalized_url TEXT NOT NULL,
  adapter        TEXT NOT NULL,
  status         TEXT NOT NULL,
  blocker_kind   TEXT,
  blocker_detail TEXT,
  note           TEXT NOT NULL DEFAULT '',
  recorded_at    TEXT NOT NULL,
  FOREIGN KEY (normalized_url) REFERENCES applications(normalized_url) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_applications_status ON applications(status);
CREATE INDEX IF NOT EXISTS idx_events_url ON application_events(normalized_url);
`;
