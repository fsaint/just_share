ALTER TABLE shares ADD COLUMN collab INTEGER NOT NULL DEFAULT 0;
ALTER TABLE shares ADD COLUMN baseline_version INTEGER;
ALTER TABLE shares ADD COLUMN collab_floor INTEGER;
ALTER TABLE shares ADD COLUMN pending_base INTEGER;
ALTER TABLE shares ADD COLUMN owner_seen INTEGER;
ALTER TABLE share_versions ADD COLUMN author TEXT NOT NULL DEFAULT '';
ALTER TABLE share_versions ADD COLUMN origin TEXT NOT NULL DEFAULT 'owner';
CREATE TABLE comments (
  id INTEGER PRIMARY KEY,
  share_id INTEGER NOT NULL REFERENCES shares(id),
  parent_id INTEGER REFERENCES comments(id),
  version INTEGER NOT NULL,
  author TEXT NOT NULL,
  body TEXT NOT NULL,
  anchor TEXT NOT NULL DEFAULT '',
  quote TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  resolved_at INTEGER,
  resolved_by TEXT NOT NULL DEFAULT ''
);
CREATE INDEX comments_share ON comments(share_id, id);
