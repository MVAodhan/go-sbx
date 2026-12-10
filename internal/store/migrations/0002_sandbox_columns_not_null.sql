-- 0002: display_name (and friends) were nullable with no default, so rows
-- inserted by Reconcile — which deliberately omits app-side columns to avoid
-- clobbering user metadata — stored NULL, and database/sql cannot scan NULL
-- into a string. Rebuild the table with the intended constraints and backfill.

CREATE TABLE sandboxes_v2 (
  name             TEXT PRIMARY KEY,          -- sbx sandbox name (natural key)
  agent            TEXT NOT NULL DEFAULT '',
  workspace        TEXT NOT NULL DEFAULT '',  -- host path, if any
  display_name     TEXT NOT NULL DEFAULT '',  -- app-side alias (optional)
  notes            TEXT NOT NULL DEFAULT '',
  tags             TEXT NOT NULL DEFAULT '',  -- comma-separated for MVP
  pinned           INTEGER NOT NULL DEFAULT 0,
  last_known_state TEXT NOT NULL DEFAULT '',  -- cache from sbx ls; 'missing' if absent
  first_seen_at    TEXT NOT NULL,
  last_seen_at     TEXT NOT NULL DEFAULT ''
);

INSERT INTO sandboxes_v2
  (name, agent, workspace, display_name, notes, tags, pinned,
   last_known_state, first_seen_at, last_seen_at)
SELECT name,
       COALESCE(agent, ''),
       COALESCE(workspace, ''),
       COALESCE(display_name, ''),
       COALESCE(notes, ''),
       COALESCE(tags, ''),
       pinned,
       COALESCE(last_known_state, ''),
       first_seen_at,
       COALESCE(last_seen_at, '')
FROM sandboxes;

DROP TABLE sandboxes;
ALTER TABLE sandboxes_v2 RENAME TO sandboxes;
