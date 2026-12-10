-- Initial go-sbx schema. See plan.md section 4 for the source-of-truth split:
-- runtime state (state, agent, workspace) is cached from `sbx ls`; app-side
-- columns (display_name, notes, tags, pinned) belong to this database only.

CREATE TABLE IF NOT EXISTS sandboxes (
  name             TEXT PRIMARY KEY,          -- sbx sandbox name (natural key)
  agent            TEXT,
  workspace        TEXT,                      -- host path, if any
  display_name     TEXT,                      -- app-side alias (optional)
  notes            TEXT NOT NULL DEFAULT '',
  tags             TEXT NOT NULL DEFAULT '',  -- comma-separated for MVP
  pinned           INTEGER NOT NULL DEFAULT 0,
  last_known_state TEXT,                      -- cache from sbx ls; 'missing' if absent
  first_seen_at    TEXT NOT NULL,
  last_seen_at     TEXT
);

CREATE TABLE IF NOT EXISTS operations (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  sandbox_name TEXT NOT NULL,
  op           TEXT NOT NULL,                 -- create|start|stop|remove|exec|prune
  status       TEXT NOT NULL,                 -- running|succeeded|failed
  detail       TEXT,                          -- error message / exit code / summary
  started_at   TEXT NOT NULL,
  finished_at  TEXT
);

CREATE TABLE IF NOT EXISTS settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
