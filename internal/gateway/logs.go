package gateway

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The log is kept in the database so that the web page can show it, also after
// the container has been replaced.

// maxLogs is how many lines are kept, maxLogText how long each part of one may
// be: together they bound the space the log takes.
const (
	maxLogs    = 5000
	maxLogText = 2048
)

func clip(s string) string {
	if len(s) <= maxLogText {
		return s
	}
	return strings.ToValidUTF8(s[:maxLogText], "") + "…"
}

// LogEntry is one stored log line.
type LogEntry struct {
	Time    time.Time
	Level   slog.Level
	Message string
	Attrs   string // "key=value key=value"
}

// Logs returns the newest lines at level or above, newest first.
func (s *Store) Logs(ctx context.Context, level slog.Level, limit int) ([]LogEntry, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT at, level, message, attrs FROM logs WHERE level >= ? ORDER BY id DESC LIMIT ?`, int(level), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []LogEntry
	for rows.Next() {
		var e LogEntry
		var at int64
		if err := rows.Scan(&at, &e.Level, &e.Message, &e.Attrs); err != nil {
			return nil, err
		}
		e.Time = time.UnixMilli(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) addLog(e LogEntry) error {
	res, err := s.db.Exec(`INSERT INTO logs (at, level, message, attrs) VALUES (?, ?, ?, ?)`,
		e.Time.UnixMilli(), int(e.Level), e.Message, e.Attrs)
	if err != nil {
		return err
	}
	if id, err := res.LastInsertId(); err == nil && id%100 == 0 {
		_, err = s.db.Exec(`DELETE FROM logs WHERE id <= ?`, id-maxLogs)
		return err
	}
	return nil
}

// LogHandler passes every record on and also stores it. Storing happens on its
// own goroutine and drops lines when it falls behind: logging must never wait
// for the database.
type LogHandler struct {
	next   slog.Handler
	queue  *logQueue
	attrs  string
	prefix string
}

type logQueue struct {
	lines chan LogEntry
	done  chan struct{}
	mu    sync.RWMutex
	open  bool
}

// NewLogHandler stores in store what next logs.
func NewLogHandler(store *Store, next slog.Handler) *LogHandler {
	q := &logQueue{lines: make(chan LogEntry, 256), done: make(chan struct{}), open: true}
	go func() {
		defer close(q.done)
		for e := range q.lines {
			// A failure cannot be logged from here; next has the line anyway.
			_ = store.addLog(e)
		}
	}()
	return &LogHandler{next: next, queue: q}
}

// Close stores the queued lines; later ones go to next only.
func (h *LogHandler) Close() {
	h.queue.mu.Lock()
	if h.queue.open {
		h.queue.open = false
		close(h.queue.lines)
	}
	h.queue.mu.Unlock()
	<-h.queue.done
}

// Enabled follows next.
func (h *LogHandler) Enabled(ctx context.Context, l slog.Level) bool { return h.next.Enabled(ctx, l) }

// Handle implements slog.Handler.
func (h *LogHandler) Handle(ctx context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(h.attrs)
	r.Attrs(func(a slog.Attr) bool {
		appendAttr(&b, h.prefix, a)
		return true
	})
	e := LogEntry{Time: r.Time, Level: r.Level, Message: clip(r.Message), Attrs: clip(strings.TrimSpace(b.String()))}
	h.queue.mu.RLock()
	if h.queue.open {
		select {
		case h.queue.lines <- e:
		default:
		}
	}
	h.queue.mu.RUnlock()
	return h.next.Handle(ctx, r)
}

func appendAttr(b *strings.Builder, prefix string, a slog.Attr) {
	v := a.Value.Resolve().String()
	if v == "" || strings.ContainsAny(v, " \"=\n") {
		v = strconv.Quote(v)
	}
	b.WriteString(" " + prefix + a.Key + "=" + v)
}

// WithAttrs implements slog.Handler.
func (h *LogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	var b strings.Builder
	b.WriteString(h.attrs)
	for _, a := range attrs {
		appendAttr(&b, h.prefix, a)
	}
	return &LogHandler{next: h.next.WithAttrs(attrs), queue: h.queue, attrs: b.String(), prefix: h.prefix}
}

// WithGroup implements slog.Handler.
func (h *LogHandler) WithGroup(name string) slog.Handler {
	return &LogHandler{next: h.next.WithGroup(name), queue: h.queue, attrs: h.attrs, prefix: h.prefix + name + "."}
}
