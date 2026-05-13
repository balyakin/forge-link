PRAGMA foreign_keys = ON;
PRAGMA journal_mode = WAL;

CREATE TABLE IF NOT EXISTS schema_migrations (
  version INTEGER PRIMARY KEY,
  applied_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS events (
  id TEXT PRIMARY KEY,
  repo_config_id TEXT NOT NULL,
  forge_account_id TEXT NOT NULL,
  provider TEXT NOT NULL,
  provider_delivery_id TEXT NOT NULL,
  event_name TEXT NOT NULL,
  received_at TEXT NOT NULL,
  normalized_json TEXT NOT NULL,
  raw_headers_json TEXT NOT NULL,
  raw_payload_json TEXT NOT NULL,
  status TEXT NOT NULL,
  UNIQUE(provider, provider_delivery_id)
);

CREATE INDEX IF NOT EXISTS idx_events_repo_received
ON events(repo_config_id, received_at DESC);

CREATE INDEX IF NOT EXISTS idx_events_status_received
ON events(status, received_at DESC);

CREATE TABLE IF NOT EXISTS deliveries (
  id TEXT PRIMARY KEY,
  event_id TEXT NOT NULL,
  replay_of_delivery_id TEXT,
  destination_id TEXT NOT NULL,
  adapter TEXT NOT NULL,
  state TEXT NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0,
  max_attempts INTEGER NOT NULL DEFAULT 5,
  next_attempt_at TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  last_error TEXT,
  request_summary_json TEXT,
  response_summary_json TEXT,
  external_id TEXT,
  FOREIGN KEY(event_id) REFERENCES events(id) ON DELETE CASCADE,
  FOREIGN KEY(replay_of_delivery_id) REFERENCES deliveries(id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS idx_deliveries_state_next
ON deliveries(state, next_attempt_at);

CREATE INDEX IF NOT EXISTS idx_deliveries_event
ON deliveries(event_id);

CREATE TABLE IF NOT EXISTS delivery_attempts (
  id TEXT PRIMARY KEY,
  delivery_id TEXT NOT NULL,
  attempt_number INTEGER NOT NULL,
  started_at TEXT NOT NULL,
  finished_at TEXT,
  state TEXT NOT NULL,
  error TEXT,
  request_summary_json TEXT,
  response_summary_json TEXT,
  FOREIGN KEY(delivery_id) REFERENCES deliveries(id) ON DELETE CASCADE,
  UNIQUE(delivery_id, attempt_number)
);

CREATE INDEX IF NOT EXISTS idx_delivery_attempts_delivery
ON delivery_attempts(delivery_id, attempt_number);

CREATE TABLE IF NOT EXISTS status_reports (
  id TEXT PRIMARY KEY,
  event_id TEXT NOT NULL,
  delivery_id TEXT,
  repo_config_id TEXT NOT NULL,
  sha TEXT NOT NULL,
  context TEXT NOT NULL,
  state TEXT NOT NULL,
  target_url TEXT,
  description TEXT NOT NULL,
  created_at TEXT NOT NULL,
  last_error TEXT,
  FOREIGN KEY(event_id) REFERENCES events(id) ON DELETE CASCADE,
  FOREIGN KEY(delivery_id) REFERENCES deliveries(id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS idx_status_reports_event
ON status_reports(event_id);

CREATE TABLE IF NOT EXISTS audit_log (
  id TEXT PRIMARY KEY,
  event_id TEXT,
  actor_type TEXT NOT NULL,
  actor_id TEXT NOT NULL,
  level TEXT NOT NULL,
  message TEXT NOT NULL,
  metadata_json TEXT,
  created_at TEXT NOT NULL,
  FOREIGN KEY(event_id) REFERENCES events(id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS idx_audit_log_created
ON audit_log(created_at DESC);
