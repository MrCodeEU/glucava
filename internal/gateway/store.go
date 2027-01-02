// Package gateway serves one athlete's Strava data, collected through the web
// session, over a read-only API shaped like Strava's v3.
package gateway

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // database/sql driver
)

// Store keeps the synced data in SQLite.
type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS activities (
	id INTEGER PRIMARY KEY,
	start INTEGER NOT NULL,
	log TEXT NOT NULL,           -- training log entry as Strava sent it
	detail TEXT,                 -- page data and values derived from streams
	failures INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS activities_start ON activities (start);
CREATE TABLE IF NOT EXISTS streams (
	activity_id INTEGER PRIMARY KEY REFERENCES activities (id) ON DELETE CASCADE,
	data BLOB NOT NULL           -- gzipped JSON object: type -> array
);
CREATE TABLE IF NOT EXISTS logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	at INTEGER NOT NULL,         -- unix milliseconds
	level INTEGER NOT NULL,
	message TEXT NOT NULL,
	attrs TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS kv (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS tokens (
	id INTEGER PRIMARY KEY,
	name TEXT NOT NULL UNIQUE,
	hash TEXT NOT NULL UNIQUE,
	write INTEGER NOT NULL,
	created INTEGER NOT NULL,
	used INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS sessions (hash TEXT PRIMARY KEY, expires INTEGER NOT NULL);
`

// Open opens (and creates) the database in dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	q := url.Values{"_pragma": {"busy_timeout(5000)", "journal_mode(WAL)", "foreign_keys(1)"}}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "gateway.db")+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Get returns a stored setting; ok is false when it is not set.
func (s *Store) Get(ctx context.Context, key string) (value string, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT value FROM kv WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return value, err == nil, err
}

// Set stores a setting.
func (s *Store) Set(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO kv (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// Record is one stored activity.
type Record struct {
	ID     int64
	Start  time.Time
	Log    json.RawMessage
	Detail *DetailData // nil until the activity page has been read
}

// UpsertLog stores a log entry and reports whether the activity is new.
func (s *Store) UpsertLog(ctx context.Context, id int64, start time.Time, log json.RawMessage) (isNew bool, err error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM activities WHERE id = ?`, id).Scan(&n); err != nil {
		return false, err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO activities (id, start, log) VALUES (?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET start = excluded.start, log = excluded.log`, id, start.Unix(), string(log))
	return n == 0, err
}

// SetDescription updates the stored copy after a write, so reads show it at once.
func (s *Store) SetDescription(ctx context.Context, id int64, text string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE activities SET log = json_set(log, '$.description', ?) WHERE id = ?`, text, id)
	return err
}

// maxFailures is how often reading an activity's detail is tried.
const maxFailures = 3

// PendingDetails lists activities whose page has not been read, newest first.
func (s *Store) PendingDetails(ctx context.Context, limit int) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM activities WHERE detail IS NULL AND failures < ?
		ORDER BY start DESC LIMIT ?`, maxFailures, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Fail counts a failed detail read.
func (s *Store) Fail(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE activities SET failures = failures + 1 WHERE id = ?`, id)
	return err
}

// SaveDetail stores an activity's detail and streams together.
func (s *Store) SaveDetail(ctx context.Context, id int64, d DetailData, streams map[string]json.RawMessage) error {
	detail, err := json.Marshal(d)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if err := json.NewEncoder(zw).Encode(streams); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE activities SET detail = ? WHERE id = ?`, string(detail), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO streams (activity_id, data) VALUES (?, ?)
		ON CONFLICT (activity_id) DO UPDATE SET data = excluded.data`, id, buf.Bytes()); err != nil {
		return err
	}
	return tx.Commit()
}

// Streams returns an activity's streams; nil when none are stored.
func (s *Store) Streams(ctx context.Context, id int64) (map[string]json.RawMessage, error) {
	var blob []byte
	err := s.db.QueryRowContext(ctx, `SELECT data FROM streams WHERE activity_id = ?`, id).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	var out map[string]json.RawMessage
	return out, json.Unmarshal(raw, &out)
}

// Query selects activities. Zero values mean no bound.
type Query struct {
	ID            int64
	Sport         string
	After, Before time.Time
	Limit, Offset int
	OldestFirst   bool
}

// Activities returns the matching activities.
func (s *Store) Activities(ctx context.Context, q Query) ([]Record, error) {
	after, before, limit := int64(-1<<62), int64(1<<62), q.Limit
	if !q.After.IsZero() {
		after = q.After.Unix()
	}
	if !q.Before.IsZero() {
		before = q.Before.Unix()
	}
	if limit <= 0 {
		limit = -1
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, start, log, detail FROM activities
		WHERE start > ? AND start < ? AND (? = 0 OR id = ?) AND (? = '' OR json_extract(log, '$.sport_type') = ?)
		ORDER BY CASE WHEN ? THEN start ELSE -start END LIMIT ? OFFSET ?`,
		after, before, q.ID, q.ID, q.Sport, q.Sport, q.OldestFirst, limit, q.Offset)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Record
	for rows.Next() {
		var (
			r      Record
			start  int64
			log    string
			detail sql.NullString
		)
		if err := rows.Scan(&r.ID, &start, &log, &detail); err != nil {
			return nil, err
		}
		r.Start, r.Log = time.Unix(start, 0).UTC(), json.RawMessage(log)
		if detail.Valid {
			r.Detail = &DetailData{}
			if err := json.Unmarshal([]byte(detail.String), r.Detail); err != nil {
				return nil, err
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
