-- Project-scoped work state. History is append-only: revising an intent adds
-- a row, a result never changes the assignment it answers, and "stale" is
-- always derived by comparing revisions, never stored.

CREATE TABLE seq (n INTEGER NOT NULL);
INSERT INTO seq (n) VALUES (0);

CREATE TABLE work (
  id         TEXT PRIMARY KEY,
  title      TEXT NOT NULL,
  status     TEXT NOT NULL DEFAULT 'active',   -- active | parked | closed
  created_at TEXT NOT NULL,
  created_by TEXT NOT NULL,
  closed_at  TEXT,
  close_note TEXT NOT NULL DEFAULT '',
  seen_at    TEXT                              -- owner's "last looked" marker
);

-- rev = base+1 under a primary key is the whole concurrency story:
-- two revisions from the same base cannot both be inserted.
CREATE TABLE intent (
  work_id    TEXT NOT NULL REFERENCES work(id),
  rev        INTEGER NOT NULL,
  text       TEXT NOT NULL,
  reason     TEXT NOT NULL DEFAULT '',
  author     TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (work_id, rev)
);

-- note | correction | observation | hypothesis | proposal | decision | candidate | outcome
CREATE TABLE entry (
  id            TEXT PRIMARY KEY,
  work_id       TEXT NOT NULL REFERENCES work(id),
  kind          TEXT NOT NULL,
  private       INTEGER NOT NULL DEFAULT 0,
  author        TEXT NOT NULL,
  intent_rev    INTEGER NOT NULL,
  assignment_id TEXT,
  re_id         TEXT,                          -- what this entry responds to, if anything
  body          TEXT NOT NULL,
  created_at    TEXT NOT NULL
);

CREATE TABLE assignment (
  id          TEXT PRIMARY KEY,
  work_id     TEXT NOT NULL REFERENCES work(id),
  intent_rev  INTEGER NOT NULL,                -- the objective this was prepared for
  participant TEXT NOT NULL,
  purpose     TEXT NOT NULL,
  brief       TEXT NOT NULL DEFAULT '',
  source      TEXT NOT NULL,                   -- JSON gitx.Snapshot at handoff
  patch_sha   TEXT NOT NULL DEFAULT '',        -- stored dirty patch, if any
  package_sha TEXT NOT NULL DEFAULT '',        -- the exact context package handed over
  status      TEXT NOT NULL DEFAULT 'open',    -- open | withdrawn
  close_note  TEXT NOT NULL DEFAULT '',
  created_by  TEXT NOT NULL,
  created_at  TEXT NOT NULL
);

CREATE TABLE result (
  id                  TEXT PRIMARY KEY,
  assignment_id       TEXT NOT NULL REFERENCES assignment(id),
  work_id             TEXT NOT NULL REFERENCES work(id),
  author              TEXT NOT NULL,
  status              TEXT NOT NULL,           -- claimed: done | partial | blocked | failed
  body                TEXT NOT NULL,
  delivery_key        TEXT NOT NULL,
  content_sha         TEXT NOT NULL,
  source              TEXT NOT NULL,           -- JSON snapshot when reported
  source_relation     TEXT NOT NULL,           -- vs the assignment's pinned commit
  received_intent_rev INTEGER NOT NULL,        -- current objective at receipt
  created_at          TEXT NOT NULL,
  UNIQUE (assignment_id, delivery_key)
);

-- An owner's judgment of how a result bears on a given objective revision.
CREATE TABLE reconciliation (
  id         TEXT PRIMARY KEY,
  result_id  TEXT NOT NULL REFERENCES result(id),
  intent_rev INTEGER NOT NULL,
  verdict    TEXT NOT NULL,                    -- applies | partial | evidence-only | obsolete
  note       TEXT NOT NULL DEFAULT '',
  author     TEXT NOT NULL,
  created_at TEXT NOT NULL
);

-- requested -> started -> finished. A row that never reaches 'finished' is an
-- unknown outcome, not a failure.
CREATE TABLE execution (
  id            TEXT PRIMARY KEY,
  work_id       TEXT NOT NULL REFERENCES work(id),
  assignment_id TEXT,
  argv          TEXT NOT NULL,                 -- JSON array
  cwd           TEXT NOT NULL,
  criterion     TEXT NOT NULL DEFAULT '',      -- what a zero exit is supposed to show
  inputs        TEXT NOT NULL DEFAULT '[]',    -- JSON [{path,sha256,size}]
  state         TEXT NOT NULL,                 -- requested | started | finished
  exit_code     INTEGER,
  output_sha    TEXT NOT NULL DEFAULT '',
  output_size   INTEGER NOT NULL DEFAULT 0,
  source        TEXT NOT NULL,
  actor         TEXT NOT NULL,
  intent_rev    INTEGER NOT NULL,
  requested_at  TEXT NOT NULL,
  started_at    TEXT,
  finished_at   TEXT
);

CREATE TABLE resource (
  id            TEXT PRIMARY KEY,
  work_id       TEXT NOT NULL REFERENCES work(id),
  kind          TEXT NOT NULL,                 -- file (reference in place) | artifact (stored copy) | url
  label         TEXT NOT NULL DEFAULT '',
  ref           TEXT NOT NULL,                 -- workspace-relative path, absolute path or URL
  sha256        TEXT NOT NULL DEFAULT '',
  size          INTEGER NOT NULL DEFAULT 0,
  source        TEXT NOT NULL DEFAULT '{}',
  assignment_id TEXT,
  added_by      TEXT NOT NULL,
  created_at    TEXT NOT NULL
);

CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
