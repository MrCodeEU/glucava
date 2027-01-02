package gateway

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// This file holds what the web UI needs from the store.

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

// Secret returns a new random value, fit for a token or a session.
func Secret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Token is an API token as listed; the token itself is never stored.
type Token struct {
	ID      int64
	Name    string
	Write   bool
	Created time.Time
	Used    time.Time // zero when never used
}

// ErrTokenName means the name is empty, too long or taken.
var ErrTokenName = errors.New("gateway: the token name must be unused and 1 to 40 characters")

// CreateToken adds a token and returns it. It cannot be read back later.
func (s *Store) CreateToken(ctx context.Context, name string, write bool) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 40 {
		return "", ErrTokenName
	}
	t, err := Secret()
	if err != nil {
		return "", err
	}
	res, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO tokens (name, hash, write, created) VALUES (?, ?, ?, ?)`,
		name, hashToken(t), write, time.Now().Unix())
	if err != nil {
		return "", err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return "", errors.Join(ErrTokenName, err)
	}
	return t, nil
}

// Tokens lists the tokens, oldest first.
func (s *Store) Tokens(ctx context.Context) ([]Token, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, write, created, used FROM tokens ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Token
	for rows.Next() {
		var t Token
		var created, used int64
		if err := rows.Scan(&t.ID, &t.Name, &t.Write, &created, &used); err != nil {
			return nil, err
		}
		t.Created = time.Unix(created, 0)
		if used > 0 {
			t.Used = time.Unix(used, 0)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RevokeToken removes a token.
func (s *Store) RevokeToken(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM tokens WHERE id = ?`, id)
	return err
}

// useToken checks a token and notes that it was used.
func (s *Store) useToken(ctx context.Context, token string, write bool) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE tokens SET used = ? WHERE hash = ? AND write >= ?`,
		time.Now().Unix(), hashToken(token), write)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// NewSession starts a UI session lasting ttl and returns its cookie value.
func (s *Store) NewSession(ctx context.Context, ttl time.Duration) (string, error) {
	v, err := Secret()
	if err != nil {
		return "", err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires < ?`, time.Now().Unix()); err != nil {
		return "", err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO sessions (hash, expires) VALUES (?, ?)`, hashToken(v), time.Now().Add(ttl).Unix())
	return v, err
}

// Session reports whether a cookie value names a live session.
func (s *Store) Session(ctx context.Context, value string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions WHERE hash = ? AND expires >= ?`,
		hashToken(value), time.Now().Unix()).Scan(&n)
	return n == 1, err
}

// EndSessions ends one session, or all of them when value is empty.
func (s *Store) EndSessions(ctx context.Context, value string) error {
	q, args := `DELETE FROM sessions`, []any{}
	if value != "" {
		q, args = q+` WHERE hash = ?`, []any{hashToken(value)}
	}
	_, err := s.db.ExecContext(ctx, q, args...)
	return err
}

// Counts sums up the sync's progress.
type Counts struct {
	Activities, Detailed, Failed int
}

// Counts returns how far the sync has got.
func (s *Store) Counts(ctx context.Context) (c Counts, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(detail),
		COALESCE(SUM(detail IS NULL AND failures >= ?), 0) FROM activities`, maxFailures).Scan(&c.Activities, &c.Detailed, &c.Failed)
	return c, err
}

// RetryFailed lets activities whose page could not be read be tried again.
func (s *Store) RetryFailed(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE activities SET failures = 0 WHERE detail IS NULL`)
	return err
}

// Limits of the sync settings, to stay gentle on the athlete's account.
const (
	MinInterval = 5 * time.Minute
	MaxDetails  = 100
)

const (
	keyInterval = "sync_interval_minutes"
	keyDetails  = "sync_details"
)

// SyncSettings returns the stored interval and activity pages per run, falling
// back to the given defaults.
func (s *Store) SyncSettings(ctx context.Context, every time.Duration, details int) (time.Duration, int) {
	if v, ok, err := s.Get(ctx, keyInterval); err == nil && ok {
		if n, err := strconv.Atoi(v); err == nil && time.Duration(n)*time.Minute >= MinInterval {
			every = time.Duration(n) * time.Minute
		}
	}
	if v, ok, err := s.Get(ctx, keyDetails); err == nil && ok {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= MaxDetails {
			details = n
		}
	}
	return every, details
}

// SetSyncSettings stores them.
func (s *Store) SetSyncSettings(ctx context.Context, minutes, details int) error {
	if time.Duration(minutes)*time.Minute < MinInterval || minutes > 24*60 || details < 0 || details > MaxDetails {
		return errors.New("gateway: the interval must be 5 to 1440 minutes and the pages per run 0 to 100")
	}
	if err := s.Set(ctx, keyInterval, strconv.Itoa(minutes)); err != nil {
		return err
	}
	return s.Set(ctx, keyDetails, strconv.Itoa(details))
}

// Delete removes a stored setting.
func (s *Store) Delete(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM kv WHERE key = ?`, key)
	return err
}

// Summary is an activity as the UI lists it.
type Summary struct {
	ID                  int64
	Name, Sport         string
	Start, Local        time.Time
	Elapsed             time.Duration
	Moving              time.Duration
	Distance, Elevation float64
	Description         string      // as of the last sync
	Detail              *DetailData // nil until the page has been read
}

// Summaries returns one page of activities, newest first, and the number that
// match. An empty sport matches all.
func (s *Store) Summaries(ctx context.Context, sport string, limit, offset int) ([]Summary, int, error) {
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM activities WHERE ? = '' OR json_extract(log, '$.sport_type') = ?`,
		sport, sport).Scan(&total); err != nil {
		return nil, 0, err
	}
	recs, err := s.Activities(ctx, Query{Sport: sport, Limit: limit, Offset: offset})
	var out []Summary
	for _, r := range recs {
		if x, ok := summarize(r); ok {
			out = append(out, x)
		}
	}
	return out, total, err
}

// Summary returns one activity; ok is false when there is none.
func (s *Store) Summary(ctx context.Context, id int64) (Summary, bool, error) {
	recs, err := s.Activities(ctx, Query{ID: id})
	if err != nil || len(recs) == 0 || id <= 0 {
		return Summary{}, false, err
	}
	x, ok := summarize(recs[0])
	return x, ok, nil
}

func summarize(r Record) (Summary, bool) {
	e, ok := parseLog(r.Log)
	if !ok {
		return Summary{}, false
	}
	return Summary{ID: e.id, Name: e.Name, Sport: e.Sport, Start: e.Start, Local: e.local, Elapsed: e.Duration,
		Moving: time.Duration(e.moving) * time.Second, Distance: e.Distance, Elevation: e.ElevationGain,
		Description: e.description, Detail: r.Detail}, true
}

// Sports lists the sport types present.
func (s *Store) Sports(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT json_extract(log, '$.sport_type') FROM activities ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var v sql.NullString
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		if v.String != "" {
			out = append(out, v.String)
		}
	}
	return out, rows.Err()
}

// Mark is how far one activity has been read.
type Mark int

const (
	MarkWaiting Mark = iota
	MarkRead
	MarkFailed
)

// Marks returns the state of every activity, newest first.
func (s *Store) Marks(ctx context.Context) ([]Mark, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT CASE WHEN detail IS NOT NULL THEN ? WHEN failures >= ? THEN ? ELSE ? END
		FROM activities ORDER BY start DESC`, MarkRead, maxFailures, MarkFailed, MarkWaiting)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Mark
	for rows.Next() {
		var m Mark
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
