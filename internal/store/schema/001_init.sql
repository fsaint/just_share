CREATE TABLE users (
  id INTEGER PRIMARY KEY,
  email TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL DEFAULT 'member',
  created_at INTEGER NOT NULL
);
CREATE TABLE api_tokens (
  id INTEGER PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users(id),
  name TEXT NOT NULL,
  hash TEXT NOT NULL UNIQUE,
  scopes TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  last_used_at INTEGER,
  revoked_at INTEGER
);
CREATE TABLE shares (
  id INTEGER PRIMARY KEY,
  slug TEXT NOT NULL UNIQUE,
  user_id INTEGER NOT NULL REFERENCES users(id),
  kind TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  visibility TEXT NOT NULL DEFAULT 'public',
  password_hash TEXT,
  expires_at INTEGER,
  max_views INTEGER,
  view_count INTEGER NOT NULL DEFAULT 0,
  current_version INTEGER NOT NULL DEFAULT 0,
  pending_files TEXT,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  expired_at INTEGER,
  deleted_at INTEGER,
  purged_at INTEGER
);
CREATE INDEX shares_user ON shares(user_id, id);
CREATE TABLE share_versions (
  id INTEGER PRIMARY KEY,
  share_id INTEGER NOT NULL REFERENCES shares(id),
  version INTEGER NOT NULL,
  created_at INTEGER NOT NULL,
  UNIQUE(share_id, version)
);
CREATE TABLE files (
  id INTEGER PRIMARY KEY,
  share_version_id INTEGER NOT NULL REFERENCES share_versions(id),
  path TEXT NOT NULL,
  mime TEXT NOT NULL DEFAULT '',
  size INTEGER NOT NULL,
  sha256 TEXT NOT NULL,
  width INTEGER, height INTEGER, duration_s REAL,
  UNIQUE(share_version_id, path)
);
CREATE TABLE blobs (
  sha256 TEXT PRIMARY KEY,
  size INTEGER NOT NULL,
  refcount INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);
CREATE TABLE views (
  id INTEGER PRIMARY KEY,
  share_id INTEGER NOT NULL REFERENCES shares(id),
  ts INTEGER NOT NULL,
  referrer TEXT NOT NULL DEFAULT '',
  is_agent INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX views_share ON views(share_id, ts);
