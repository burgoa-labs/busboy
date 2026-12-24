-- Busboy local state (planned; nothing writes to it yet).
CREATE TABLE IF NOT EXISTS scans (
  id INTEGER PRIMARY KEY,
  started_at TEXT NOT NULL,
  duration_ms INTEGER NOT NULL,
  incomplete INTEGER NOT NULL DEFAULT 0,
  report_json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS holds (
  id INTEGER PRIMARY KEY,
  item_id TEXT NOT NULL,
  original_path TEXT NOT NULL,
  holding_path TEXT NOT NULL,
  fingerprint_json TEXT NOT NULL,
  moved_at TEXT NOT NULL,
  restored_at TEXT
);
