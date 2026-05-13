package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"forgelink/internal/domain"
	"forgelink/internal/events"

	sqlite "modernc.org/sqlite"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrDuplicate = errors.New("duplicate")
)

type Store struct {
	db *sql.DB
}

type EventFilter = domain.EventFilter
type DeliveryFilter = domain.DeliveryFilter
type Pagination = domain.Pagination
type EventPage = domain.EventPage
type DeliveryPage = domain.DeliveryPage
type StatusReport = domain.StatusReport
type AuditEntry = domain.AuditEntry
type Metrics = domain.Metrics

func Open(ctx context.Context, path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil && filepath.Dir(path) != "." {
		return nil, err
	}
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1)
	conn.SetMaxIdleConns(1)
	if err := conn.PingContext(ctx); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := RunMigrations(ctx, conn); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &Store{db: conn}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

func (s *Store) DB() *sql.DB {
	return s.db
}

func (s *Store) CreateEvent(ctx context.Context, event *events.Event) error {
	normalized, _ := json.Marshal(event.Normalized)
	headers, _ := json.Marshal(event.RawHeaders)
	raw := event.RawPayload
	if raw == nil {
		raw = []byte("{}")
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO events(id, repo_config_id, forge_account_id, provider, provider_delivery_id, event_name, received_at, normalized_json, raw_headers_json, raw_payload_json, status)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		event.ID, event.RepoConfigID, event.ForgeAccountID, event.Provider, event.ProviderDeliveryID, event.EventName,
		events.FormatTime(event.ReceivedAt), string(normalized), string(headers), string(raw), event.Status)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return ErrDuplicate
		}
		return err
	}
	return nil
}

func (s *Store) UpdateEventStatus(ctx context.Context, eventID, status string) error {
	res, err := s.db.ExecContext(ctx, "UPDATE events SET status = ? WHERE id = ?", status, eventID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) RefreshEventStatusFromDeliveries(ctx context.Context, eventID string) error {
	rows, err := s.db.QueryContext(ctx, "SELECT state, COUNT(*) FROM deliveries WHERE event_id = ? GROUP BY state", eventID)
	if err != nil {
		return err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var state string
		var count int
		if err := rows.Scan(&state, &count); err != nil {
			return err
		}
		counts[state] = count
	}
	if counts[domain.DeliveryPending] > 0 || counts[domain.DeliveryRunning] > 0 {
		return nil
	}
	status := events.StatusCompleted
	if counts[domain.DeliveryFailed] > 0 || counts[domain.DeliveryDeadLetter] > 0 {
		status = events.StatusFailed
	}
	return s.UpdateEventStatus(ctx, eventID, status)
}

func (s *Store) GetEvent(ctx context.Context, eventID string) (*events.Event, error) {
	row := s.db.QueryRowContext(ctx, eventSelectBase()+" WHERE id = ?", eventID)
	return scanEvent(row)
}

func (s *Store) GetEventByDeliveryKey(ctx context.Context, provider, deliveryID string) (*events.Event, error) {
	row := s.db.QueryRowContext(ctx, eventSelectBase()+" WHERE provider = ? AND provider_delivery_id = ?", provider, deliveryID)
	return scanEvent(row)
}

func (s *Store) ListEvents(ctx context.Context, filter EventFilter, page Pagination) (EventPage, error) {
	page = normalizePage(page)
	offset := (page.Page - 1) * page.Limit
	var total int64
	if err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM events
WHERE (? = '' OR repo_config_id = ?)
  AND (? = '' OR status = ?)
  AND (? = '' OR event_name = ?)
  AND (? = '' OR received_at >= ?)
  AND (? = '' OR received_at <= ?)
  AND (? = '' OR json_extract(normalized_json, '$.branch') = ?)
  AND (? = '' OR json_extract(normalized_json, '$.tag') = ?)
  AND (? = '' OR json_extract(normalized_json, '$.actor.username') = ?)`,
		filter.RepoConfigID, filter.RepoConfigID,
		filter.Status, filter.Status,
		filter.EventName, filter.EventName,
		filter.From, filter.From,
		filter.To, filter.To,
		filter.Branch, filter.Branch,
		filter.Tag, filter.Tag,
		filter.Actor, filter.Actor).Scan(&total); err != nil {
		return EventPage{}, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT
  id, repo_config_id, forge_account_id, provider, provider_delivery_id, event_name, received_at,
  normalized_json, raw_headers_json, raw_payload_json, status
FROM events
WHERE (? = '' OR repo_config_id = ?)
  AND (? = '' OR status = ?)
  AND (? = '' OR event_name = ?)
  AND (? = '' OR received_at >= ?)
  AND (? = '' OR received_at <= ?)
  AND (? = '' OR json_extract(normalized_json, '$.branch') = ?)
  AND (? = '' OR json_extract(normalized_json, '$.tag') = ?)
  AND (? = '' OR json_extract(normalized_json, '$.actor.username') = ?)
ORDER BY received_at DESC
LIMIT ? OFFSET ?`,
		filter.RepoConfigID, filter.RepoConfigID,
		filter.Status, filter.Status,
		filter.EventName, filter.EventName,
		filter.From, filter.From,
		filter.To, filter.To,
		filter.Branch, filter.Branch,
		filter.Tag, filter.Tag,
		filter.Actor, filter.Actor,
		page.Limit, offset)
	if err != nil {
		return EventPage{}, err
	}
	defer rows.Close()
	items := []*events.Event{}
	for rows.Next() {
		ev, err := scanEventRows(rows)
		if err != nil {
			return EventPage{}, err
		}
		items = append(items, ev)
	}
	return EventPage{Items: items, Page: page.Page, Limit: page.Limit, Total: total}, rows.Err()
}

func (s *Store) EnqueueDeliveries(ctx context.Context, deliveries []*domain.Delivery) error {
	if len(deliveries) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO deliveries(id, event_id, replay_of_delivery_id, destination_id, adapter, state, attempts, max_attempts, next_attempt_at, created_at, updated_at, last_error, request_summary_json, response_summary_json, external_id)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, d := range deliveries {
		next := nullableTime(d.NextAttemptAt)
		req := jsonString(d.RequestSummary)
		resp := jsonString(d.ResponseSummary)
		if _, err := stmt.ExecContext(ctx, d.ID, d.EventID, nullEmpty(d.ReplayOfDeliveryID), d.DestinationID, d.Adapter, d.State, d.Attempts, d.MaxAttempts, next, events.FormatTime(d.CreatedAt), events.FormatTime(d.UpdatedAt), nullEmpty(d.LastError), req, resp, nullEmpty(d.ExternalID)); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) AcquireNextDeliveries(ctx context.Context, limit int, now time.Time) ([]*domain.Delivery, error) {
	if err := domain.ValidateDeliveryTransition(domain.DeliveryPending, domain.DeliveryRunning); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `
UPDATE deliveries
SET state = 'running',
    updated_at = ?
WHERE id IN (
  SELECT id
  FROM deliveries
  WHERE state = 'pending'
    AND (next_attempt_at IS NULL OR next_attempt_at <= ?)
  ORDER BY created_at ASC
  LIMIT ?
)
RETURNING
  id, event_id, replay_of_delivery_id, destination_id, adapter, state, attempts, max_attempts, next_attempt_at,
  created_at, updated_at, last_error, request_summary_json, response_summary_json, external_id`,
		events.FormatTime(now), events.FormatTime(now), limit)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	items := []*domain.Delivery{}
	for rows.Next() {
		d, err := scanDeliveryRows(rows)
		if err != nil {
			_ = rows.Close()
			_ = tx.Rollback()
			return nil, err
		}
		items = append(items, d)
	}
	if err := rows.Close(); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Store) ResetInterruptedRunningDeliveries(ctx context.Context, now time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
UPDATE deliveries
SET state = 'pending',
    next_attempt_at = ?,
    updated_at = ?,
    last_error = 'delivery returned to pending after process restart'
WHERE state = 'running'
  AND NOT (adapter = 'digitalocean_app_platform' AND external_id IS NOT NULL AND external_id != '')`,
		events.FormatTime(now), events.FormatTime(now))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) UpdateDeliveryState(ctx context.Context, deliveryID string, tr domain.DeliveryTransition) error {
	d, err := s.GetDelivery(ctx, deliveryID)
	if err != nil {
		return err
	}
	if tr.From != "" && d.State != tr.From {
		return fmt.Errorf("delivery %s is %s, expected %s", deliveryID, d.State, tr.From)
	}
	if err := domain.ValidateDeliveryTransition(d.State, tr.To); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE deliveries
SET state = ?, updated_at = ?, attempts = CASE WHEN ? = 'running' THEN attempts + 1 ELSE attempts END,
    next_attempt_at = ?, last_error = ?, request_summary_json = ?, response_summary_json = ?,
    external_id = COALESCE(NULLIF(?, ''), external_id)
WHERE id = ? AND state = ?`,
		tr.To, events.FormatTime(time.Now()), d.State, nullableTime(tr.NextAttemptAt), nullEmpty(tr.Error),
		jsonString(tr.RequestSummary), jsonString(tr.ResponseSummary), tr.ExternalID, deliveryID, d.State)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return fmt.Errorf("delivery %s state changed during transition from %s to %s", deliveryID, d.State, tr.To)
	}
	return nil
}

func (s *Store) UpdateDeliveryMetadata(ctx context.Context, deliveryID string, tr domain.DeliveryTransition) error {
	res, err := s.db.ExecContext(ctx, `
UPDATE deliveries
SET updated_at = ?,
    last_error = COALESCE(?, last_error),
    request_summary_json = ?,
    response_summary_json = ?,
    external_id = COALESCE(NULLIF(?, ''), external_id)
WHERE id = ?`,
		events.FormatTime(time.Now()), nullEmpty(tr.Error), jsonString(tr.RequestSummary), jsonString(tr.ResponseSummary), tr.ExternalID, deliveryID)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) AddAttempt(ctx context.Context, attempt *domain.Attempt) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO delivery_attempts(id, delivery_id, attempt_number, started_at, finished_at, state, error, request_summary_json, response_summary_json)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		attempt.ID, attempt.DeliveryID, attempt.AttemptNumber, events.FormatTime(attempt.StartedAt), nullableTime(attempt.FinishedAt), attempt.State, nullEmpty(attempt.Error), jsonString(attempt.RequestSummary), jsonString(attempt.ResponseSummary))
	return err
}

func (s *Store) UpdateAttempt(ctx context.Context, attempt *domain.Attempt) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE delivery_attempts
SET finished_at = ?, state = ?, error = ?, request_summary_json = ?, response_summary_json = ?
WHERE id = ?`,
		nullableTime(attempt.FinishedAt), attempt.State, nullEmpty(attempt.Error), jsonString(attempt.RequestSummary), jsonString(attempt.ResponseSummary), attempt.ID)
	return err
}

func (s *Store) GetDelivery(ctx context.Context, deliveryID string) (*domain.Delivery, error) {
	row := s.db.QueryRowContext(ctx, deliverySelectBase()+" WHERE d.id = ?", deliveryID)
	d, err := scanDelivery(row)
	if err != nil {
		return nil, err
	}
	attempts, err := s.ListAttempts(ctx, deliveryID)
	if err != nil {
		return nil, err
	}
	d.AttemptsList = attempts
	return d, nil
}

func (s *Store) ListDeliveries(ctx context.Context, filter DeliveryFilter, page Pagination) (DeliveryPage, error) {
	page = normalizePage(page)
	offset := (page.Page - 1) * page.Limit
	var total int64
	if err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM deliveries d
JOIN events e ON e.id = d.event_id
WHERE (? = '' OR e.repo_config_id = ?)
  AND (? = '' OR d.event_id = ?)
  AND (? = '' OR d.destination_id = ?)
  AND (? = '' OR d.adapter = ?)
  AND (? = '' OR d.state = ?)
  AND (? = '' OR d.created_at >= ?)
  AND (? = '' OR d.created_at <= ?)`,
		filter.RepoConfigID, filter.RepoConfigID,
		filter.EventID, filter.EventID,
		filter.DestinationID, filter.DestinationID,
		filter.Adapter, filter.Adapter,
		filter.State, filter.State,
		filter.From, filter.From,
		filter.To, filter.To).Scan(&total); err != nil {
		return DeliveryPage{}, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT d.id, d.event_id, d.replay_of_delivery_id, d.destination_id, d.adapter, d.state, d.attempts, d.max_attempts,
       d.next_attempt_at, d.created_at, d.updated_at, d.last_error, d.request_summary_json, d.response_summary_json, d.external_id
FROM deliveries d
JOIN events e ON e.id = d.event_id
WHERE (? = '' OR e.repo_config_id = ?)
  AND (? = '' OR d.event_id = ?)
  AND (? = '' OR d.destination_id = ?)
  AND (? = '' OR d.adapter = ?)
  AND (? = '' OR d.state = ?)
  AND (? = '' OR d.created_at >= ?)
  AND (? = '' OR d.created_at <= ?)
ORDER BY d.created_at DESC
LIMIT ? OFFSET ?`,
		filter.RepoConfigID, filter.RepoConfigID,
		filter.EventID, filter.EventID,
		filter.DestinationID, filter.DestinationID,
		filter.Adapter, filter.Adapter,
		filter.State, filter.State,
		filter.From, filter.From,
		filter.To, filter.To,
		page.Limit, offset)
	if err != nil {
		return DeliveryPage{}, err
	}
	defer rows.Close()
	items := []*domain.Delivery{}
	for rows.Next() {
		d, err := scanDeliveryRows(rows)
		if err != nil {
			return DeliveryPage{}, err
		}
		items = append(items, d)
	}
	return DeliveryPage{Items: items, Page: page.Page, Limit: page.Limit, Total: total}, rows.Err()
}

func (s *Store) ListAttempts(ctx context.Context, deliveryID string) ([]*domain.Attempt, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, delivery_id, attempt_number, started_at, finished_at, state, error, request_summary_json, response_summary_json
FROM delivery_attempts
WHERE delivery_id = ?
ORDER BY attempt_number ASC`, deliveryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*domain.Attempt{}
	for rows.Next() {
		attempt, err := scanAttemptRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, attempt)
	}
	return out, rows.Err()
}

func (s *Store) AddStatusReport(ctx context.Context, report *StatusReport) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO status_reports(id, event_id, delivery_id, repo_config_id, sha, context, state, target_url, description, created_at, last_error)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		report.ID, report.EventID, nullEmpty(report.DeliveryID), report.RepoConfigID, report.SHA, report.Context, report.State, nullEmpty(report.TargetURL), report.Description, events.FormatTime(report.CreatedAt), nullEmpty(report.LastError))
	return err
}

func (s *Store) UpdateStatusReportError(ctx context.Context, id, lastError string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE status_reports SET last_error = ? WHERE id = ?", lastError, id)
	return err
}

func (s *Store) ListStatusReportsByEvent(ctx context.Context, eventID string) ([]*StatusReport, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, event_id, delivery_id, repo_config_id, sha, context, state, target_url, description, created_at, last_error
FROM status_reports
WHERE event_id = ?
ORDER BY created_at ASC`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*StatusReport{}
	for rows.Next() {
		r, err := scanStatusReportRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) AddAuditEntry(ctx context.Context, entry *AuditEntry) error {
	metadata := jsonString(entry.Metadata)
	_, err := s.db.ExecContext(ctx, `
INSERT INTO audit_log(id, event_id, actor_type, actor_id, level, message, metadata_json, created_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, nullEmpty(entry.EventID), entry.ActorType, entry.ActorID, entry.Level, entry.Message, metadata, events.FormatTime(entry.CreatedAt))
	return err
}

func (s *Store) ListAudit(ctx context.Context, page Pagination) ([]*AuditEntry, error) {
	page = normalizePage(page)
	offset := (page.Page - 1) * page.Limit
	rows, err := s.db.QueryContext(ctx, `
SELECT id, event_id, actor_type, actor_id, level, message, metadata_json, created_at
FROM audit_log
ORDER BY created_at DESC
LIMIT ? OFFSET ?`, page.Limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AuditEntry{}
	for rows.Next() {
		entry, err := scanAuditRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

func (s *Store) Metrics(ctx context.Context) (Metrics, error) {
	var m Metrics
	_ = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM events").Scan(&m.EventsTotal)
	_ = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM deliveries WHERE state = 'pending'").Scan(&m.DeliveriesPending)
	_ = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM deliveries WHERE state = 'running'").Scan(&m.DeliveriesRunning)
	_ = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM deliveries WHERE state = 'failed'").Scan(&m.DeliveriesFailed)
	_ = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM deliveries WHERE state = 'dead_letter'").Scan(&m.DeliveriesDeadLetter)
	m.QueueDepth = m.DeliveriesPending + m.DeliveriesRunning
	return m, nil
}

func (s *Store) Prune(ctx context.Context, olderThan time.Time, dryRun bool) (map[string]int64, error) {
	cutoff := events.FormatTime(olderThan)
	counts := map[string]int64{}
	queries := map[string]string{
		"events":            "SELECT COUNT(*) FROM events WHERE received_at < ?",
		"deliveries":        "SELECT COUNT(*) FROM deliveries WHERE event_id IN (SELECT id FROM events WHERE received_at < ?)",
		"delivery_attempts": "SELECT COUNT(*) FROM delivery_attempts WHERE delivery_id IN (SELECT d.id FROM deliveries d JOIN events e ON e.id = d.event_id WHERE e.received_at < ?)",
		"status_reports":    "SELECT COUNT(*) FROM status_reports WHERE event_id IN (SELECT id FROM events WHERE received_at < ?)",
		"audit_log":         "SELECT COUNT(*) FROM audit_log WHERE event_id IS NULL AND created_at < ?",
	}
	for name, q := range queries {
		var n int64
		if err := s.db.QueryRowContext(ctx, q, cutoff).Scan(&n); err != nil {
			return nil, err
		}
		counts[name] = n
	}
	if dryRun {
		return counts, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM events WHERE received_at < ?", cutoff); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM audit_log WHERE event_id IS NULL AND created_at < ?", cutoff); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return counts, tx.Commit()
}

func (s *Store) Backup(ctx context.Context, output string) error {
	if output == "" {
		return errors.New("backup output path is required")
	}
	_ = os.Remove(output)
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.Raw(func(driverConn any) error {
		source, ok := driverConn.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("sqlite driver connection does not expose online backup API")
		}
		backup, err := source.NewBackup(output)
		if err != nil {
			return err
		}
		finished := false
		defer func() {
			if !finished {
				_ = backup.Finish()
			}
		}()
		for {
			more, err := backup.Step(64)
			if err != nil {
				return err
			}
			if !more {
				finished = true
				return backup.Finish()
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
	})
}

func eventSelectBase() string {
	return `SELECT id, repo_config_id, forge_account_id, provider, provider_delivery_id, event_name, received_at, normalized_json, raw_headers_json, raw_payload_json, status FROM events`
}

func deliverySelectBase() string {
	return `SELECT d.id, d.event_id, d.replay_of_delivery_id, d.destination_id, d.adapter, d.state, d.attempts, d.max_attempts, d.next_attempt_at, d.created_at, d.updated_at, d.last_error, d.request_summary_json, d.response_summary_json, d.external_id FROM deliveries d`
}

type scanner interface {
	Scan(dest ...any) error
}

func scanEvent(row scanner) (*events.Event, error) {
	var ev events.Event
	var received, normalized, headers, raw string
	if err := row.Scan(&ev.ID, &ev.RepoConfigID, &ev.ForgeAccountID, &ev.Provider, &ev.ProviderDeliveryID, &ev.EventName, &received, &normalized, &headers, &raw, &ev.Status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	t, err := events.ParseTime(received)
	if err != nil {
		return nil, err
	}
	ev.ReceivedAt = t
	_ = json.Unmarshal([]byte(normalized), &ev.Normalized)
	_ = json.Unmarshal([]byte(headers), &ev.RawHeaders)
	ev.RawPayload = []byte(raw)
	return &ev, nil
}

func scanEventRows(rows *sql.Rows) (*events.Event, error) {
	return scanEvent(rows)
}

func scanDelivery(row scanner) (*domain.Delivery, error) {
	var d domain.Delivery
	var replay, next, created, updated, last, req, resp, external sql.NullString
	if err := row.Scan(&d.ID, &d.EventID, &replay, &d.DestinationID, &d.Adapter, &d.State, &d.Attempts, &d.MaxAttempts, &next, &created, &updated, &last, &req, &resp, &external); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	d.ReplayOfDeliveryID = replay.String
	if next.Valid && next.String != "" {
		if t, err := events.ParseTime(next.String); err == nil {
			d.NextAttemptAt = &t
		}
	}
	d.CreatedAt, _ = events.ParseTime(created.String)
	d.UpdatedAt, _ = events.ParseTime(updated.String)
	d.LastError = last.String
	d.ExternalID = external.String
	_ = json.Unmarshal([]byte(req.String), &d.RequestSummary)
	_ = json.Unmarshal([]byte(resp.String), &d.ResponseSummary)
	return &d, nil
}

func scanDeliveryRows(rows *sql.Rows) (*domain.Delivery, error) {
	return scanDelivery(rows)
}

func scanAttemptRows(rows *sql.Rows) (*domain.Attempt, error) {
	var a domain.Attempt
	var finished, started, errStr, req, resp sql.NullString
	if err := rows.Scan(&a.ID, &a.DeliveryID, &a.AttemptNumber, &started, &finished, &a.State, &errStr, &req, &resp); err != nil {
		return nil, err
	}
	a.StartedAt, _ = events.ParseTime(started.String)
	if finished.Valid && finished.String != "" {
		t, _ := events.ParseTime(finished.String)
		a.FinishedAt = &t
	}
	a.Error = errStr.String
	_ = json.Unmarshal([]byte(req.String), &a.RequestSummary)
	_ = json.Unmarshal([]byte(resp.String), &a.ResponseSummary)
	return &a, nil
}

func scanStatusReportRows(rows *sql.Rows) (*StatusReport, error) {
	var r StatusReport
	var delivery, target, created, last sql.NullString
	if err := rows.Scan(&r.ID, &r.EventID, &delivery, &r.RepoConfigID, &r.SHA, &r.Context, &r.State, &target, &r.Description, &created, &last); err != nil {
		return nil, err
	}
	r.DeliveryID = delivery.String
	r.TargetURL = target.String
	r.CreatedAt, _ = events.ParseTime(created.String)
	r.LastError = last.String
	return &r, nil
}

func scanAuditRows(rows *sql.Rows) (*AuditEntry, error) {
	var a AuditEntry
	var eventID, metadata, created sql.NullString
	if err := rows.Scan(&a.ID, &eventID, &a.ActorType, &a.ActorID, &a.Level, &a.Message, &metadata, &created); err != nil {
		return nil, err
	}
	a.EventID = eventID.String
	_ = json.Unmarshal([]byte(metadata.String), &a.Metadata)
	a.CreatedAt, _ = events.ParseTime(created.String)
	return &a, nil
}

func normalizePage(page Pagination) Pagination {
	if page.Page < 1 {
		page.Page = 1
	}
	if page.Limit <= 0 {
		page.Limit = 50
	}
	if page.Limit > 200 {
		page.Limit = 200
	}
	return page
}

func nullableTime(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return events.FormatTime(*t)
}

func nullEmpty(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func jsonString(v map[string]any) any {
	if len(v) == 0 {
		return "{}"
	}
	raw, _ := json.Marshal(v)
	return string(raw)
}
