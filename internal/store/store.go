// Package store is the SQLite persistence layer: sessions, pairing secret,
// one-time app tickets, installed apps, chat threads and their event log.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// Store wraps the database handle.
type Store struct {
	db *sql.DB
}

// App is an installed catalog app.
type App struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Summary   string            `json:"summary"`
	Version   string            `json:"version"`
	Port      int               `json:"port"`
	ProxyPort int               `json:"proxyPort,omitempty"`
	Status    string            `json:"status"`
	Fields    map[string]string `json:"fields"`
	Perms     []string          `json:"perms"`
	CreatedAt int64             `json:"createdAt"`
}

// Thread is one chat conversation.
type Thread struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

// Event is one entry of the append-only chat log.
type Event struct {
	Seq      int64           `json:"seq"`
	ThreadID string          `json:"-"`
	Type     string          `json:"type"`
	At       int64           `json:"at"`
	Data     json.RawMessage `json:"data"`
}

const schema = `
CREATE TABLE IF NOT EXISTS meta (
  k TEXT PRIMARY KEY,
  v TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  last_seen INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS tickets (
  hash TEXT PRIMARY KEY,
  app_id TEXT NOT NULL,
  expires_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS apps (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  summary TEXT NOT NULL DEFAULT '',
  version TEXT NOT NULL DEFAULT '',
  port INTEGER NOT NULL,
  proxy_port INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL,
  fields TEXT NOT NULL DEFAULT '{}',
  fields_json TEXT NOT NULL DEFAULT '{}',
  perms TEXT NOT NULL DEFAULT '[]',
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS threads (
  id TEXT PRIMARY KEY,
  title TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'idle',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS events (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  thread_id TEXT NOT NULL,
  type TEXT NOT NULL,
  at INTEGER NOT NULL,
  data TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS events_by_thread ON events(thread_id, seq);
CREATE INDEX IF NOT EXISTS threads_by_update ON threads(updated_at DESC);
`

// Open opens (and migrates) the database at path.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{db: db}, nil
}

// migrate adds columns missing from databases created before they existed.
func migrate(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(apps)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	found := map[string]bool{}
	for rows.Next() {
		var (
			cid, notnull, pk int
			name, typ        string
			dflt             sql.NullString
		)
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return err
		}
		found[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for col, ddl := range map[string]string{
		"proxy_port":  `ALTER TABLE apps ADD COLUMN proxy_port INTEGER NOT NULL DEFAULT 0`,
		"fields_json": `ALTER TABLE apps ADD COLUMN fields_json TEXT NOT NULL DEFAULT '{}'`,
	} {
		if found[col] {
			continue
		}
		if _, err := db.Exec(ddl); err != nil {
			return err
		}
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func now() int64 { return time.Now().Unix() }

// Meta returns a meta value or "" when unset.
func (s *Store) Meta(k string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT v FROM meta WHERE k = ?`, k).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetMeta upserts a meta value.
func (s *Store) SetMeta(k, v string) error {
	_, err := s.db.Exec(`INSERT INTO meta(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v = excluded.v`, k, v)
	return err
}

// SetMetaIfEmpty stores a meta value only while the key is unset.
func (s *Store) SetMetaIfEmpty(k, v string) error {
	_, err := s.db.Exec(`INSERT INTO meta(k, v) VALUES(?, ?) ON CONFLICT(k) DO NOTHING`, k, v)
	return err
}

// Paired reports whether any session exists.
func (s *Store) Paired() (bool, error) {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// CreateSession stores a session and returns its id.
func (s *Store) CreateSession(id, name string) error {
	_, err := s.db.Exec(`INSERT INTO sessions(id, name, created_at, last_seen) VALUES(?, ?, ?, ?)`,
		id, name, now(), now())
	return err
}

// TouchSession refreshes last_seen and reports whether the session exists.
func (s *Store) TouchSession(id string) (bool, error) {
	res, err := s.db.Exec(`UPDATE sessions SET last_seen = ? WHERE id = ?`, now(), id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeleteSessions revokes every session (unpair).
func (s *Store) DeleteSessions() error {
	_, err := s.db.Exec(`DELETE FROM sessions`)
	return err
}

// CreateTicket stores a hashed one-time ticket for an app.
func (s *Store) CreateTicket(hash, appID string, ttl time.Duration) error {
	_, err := s.db.Exec(`INSERT INTO tickets(hash, app_id, expires_at) VALUES(?, ?, ?)`,
		hash, appID, time.Now().Add(ttl).Unix())
	return err
}

// ConsumeTicket atomically burns a ticket and returns its app id.
func (s *Store) ConsumeTicket(hash string) (string, error) {
	var appID string
	var exp int64
	// One statement: the row leaves the table and carries its app id, so two
	// concurrent hits can never both claim the same ticket.
	err := s.db.QueryRow(`DELETE FROM tickets WHERE hash = ? RETURNING app_id, expires_at`, hash).Scan(&appID, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if exp < now() {
		return "", ErrNotFound
	}
	return appID, nil
}

// SaveApp upserts an app row.
func (s *Store) SaveApp(a *App) error {
	fields, err := json.Marshal(a.Fields)
	if err != nil {
		return err
	}
	perms, err := json.Marshal(a.Perms)
	if err != nil {
		return err
	}
	// fields holds what the admin typed, fields_json the effective values
	// (generated secrets included) so a re-render reuses them.
	_, err = s.db.Exec(`INSERT INTO apps(id, name, summary, version, port, proxy_port, status, fields, fields_json, perms, created_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET name = excluded.name, summary = excluded.summary, version = excluded.version,
  port = excluded.port, proxy_port = excluded.proxy_port, status = excluded.status,
  fields = excluded.fields, fields_json = excluded.fields_json, perms = excluded.perms`,
		a.ID, a.Name, a.Summary, a.Version, a.Port, a.ProxyPort, a.Status, string(fields), string(fields), string(perms), now())
	return err
}

// SetAppStatus updates just the status of an app.
func (s *Store) SetAppStatus(id, status string) error {
	_, err := s.db.Exec(`UPDATE apps SET status = ? WHERE id = ?`, status, id)
	return err
}

// SetAppProxyPort records an app's proxy listener port.
func (s *Store) SetAppProxyPort(id string, port int) error {
	_, err := s.db.Exec(`UPDATE apps SET proxy_port = ? WHERE id = ?`, port, id)
	return err
}

// ListApps returns all apps ordered by name.
func (s *Store) ListApps() ([]App, error) {
	rows, err := s.db.Query(`SELECT id, name, summary, version, port, proxy_port, status, fields, fields_json, perms, created_at FROM apps ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []App
	for rows.Next() {
		var a App
		var fields, effective, perms string
		if err := rows.Scan(&a.ID, &a.Name, &a.Summary, &a.Version, &a.Port, &a.ProxyPort, &a.Status, &fields, &effective, &perms, &a.CreatedAt); err != nil {
			return nil, err
		}
		if a.Fields, err = mergeFields(fields, effective); err != nil {
			return nil, err
		}
		a.Perms = []string{}
		if err := json.Unmarshal([]byte(perms), &a.Perms); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetApp returns one app.
func (s *Store) GetApp(id string) (*App, error) {
	var a App
	var fields, effective, perms string
	err := s.db.QueryRow(`SELECT id, name, summary, version, port, proxy_port, status, fields, fields_json, perms, created_at FROM apps WHERE id = ?`, id).
		Scan(&a.ID, &a.Name, &a.Summary, &a.Version, &a.Port, &a.ProxyPort, &a.Status, &fields, &effective, &perms, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if a.Fields, err = mergeFields(fields, effective); err != nil {
		return nil, err
	}
	a.Perms = []string{}
	if err := json.Unmarshal([]byte(perms), &a.Perms); err != nil {
		return nil, err
	}
	return &a, nil
}

// mergeFields layers the stored effective values over the submitted ones.
func mergeFields(submitted, effective string) (map[string]string, error) {
	out := map[string]string{}
	if err := json.Unmarshal([]byte(submitted), &out); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(effective), &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]string{}
	}
	return out, nil
}

// DeleteApp removes an app row.
func (s *Store) DeleteApp(id string) error {
	_, err := s.db.Exec(`DELETE FROM apps WHERE id = ?`, id)
	return err
}

// UsedPorts returns ports already claimed by installed apps.
func (s *Store) UsedPorts() (map[int]bool, error) {
	rows, err := s.db.Query(`SELECT port FROM apps`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var p int
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out[p] = true
	}
	return out, rows.Err()
}

// CreateThread inserts a thread.
func (s *Store) CreateThread(id, title string) (*Thread, error) {
	t := &Thread{ID: id, Title: title, Status: "idle", CreatedAt: now(), UpdatedAt: now()}
	_, err := s.db.Exec(`INSERT INTO threads(id, title, status, created_at, updated_at) VALUES(?, ?, ?, ?, ?)`,
		t.ID, t.Title, t.Status, t.CreatedAt, t.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return t, nil
}

// ListThreads returns threads, newest first.
func (s *Store) ListThreads() ([]Thread, error) {
	rows, err := s.db.Query(`SELECT id, title, status, created_at, updated_at FROM threads ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Thread
	for rows.Next() {
		var t Thread
		if err := rows.Scan(&t.ID, &t.Title, &t.Status, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetThread returns one thread.
func (s *Store) GetThread(id string) (*Thread, error) {
	var t Thread
	err := s.db.QueryRow(`SELECT id, title, status, created_at, updated_at FROM threads WHERE id = ?`, id).
		Scan(&t.ID, &t.Title, &t.Status, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &t, err
}

// SetThreadStatus updates a thread status and bumps updated_at.
func (s *Store) SetThreadStatus(id, status string) error {
	_, err := s.db.Exec(`UPDATE threads SET status = ?, updated_at = ? WHERE id = ?`, status, now(), id)
	return err
}

// RunningThreads lists threads awaiting agent work.
func (s *Store) RunningThreads() ([]Thread, error) {
	rows, err := s.db.Query(`SELECT id, title, status, created_at, updated_at FROM threads WHERE status = 'running' ORDER BY updated_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Thread
	for rows.Next() {
		var t Thread
		if err := rows.Scan(&t.ID, &t.Title, &t.Status, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// AppendEvent writes an event and returns it with its seq.
func (s *Store) AppendEvent(threadID, typ string, data any) (*Event, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	at := now()
	res, err := s.db.Exec(`INSERT INTO events(thread_id, type, at, data) VALUES(?, ?, ?, ?)`, threadID, typ, at, string(raw))
	if err != nil {
		return nil, err
	}
	seq, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(`UPDATE threads SET updated_at = ? WHERE id = ?`, at, threadID); err != nil {
		return nil, err
	}
	return &Event{Seq: seq, ThreadID: threadID, Type: typ, At: at, Data: raw}, nil
}

// EventsSince returns events of a thread with seq > since, oldest first.
func (s *Store) EventsSince(threadID string, since int64, limit int) ([]Event, error) {
	rows, err := s.db.Query(`SELECT seq, type, at, data FROM events WHERE thread_id = ? AND seq > ? ORDER BY seq LIMIT ?`,
		threadID, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		e := Event{ThreadID: threadID}
		var data string
		if err := rows.Scan(&e.Seq, &e.Type, &e.At, &data); err != nil {
			return nil, err
		}
		e.Data = json.RawMessage(data)
		out = append(out, e)
	}
	return out, rows.Err()
}

// LastUserText returns the newest `text` event authored by the user.
func (s *Store) LastUserText(threadID string) (string, error) {
	var data string
	err := s.db.QueryRow(`SELECT data FROM events WHERE thread_id = ? AND type = 'text'
  AND json_extract(data, '$.role') = 'user' ORDER BY seq DESC LIMIT 1`, threadID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	var payload struct {
		Role string `json:"role"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(data), &payload); err != nil {
		return "", err
	}
	if payload.Role != "user" {
		return "", ErrNotFound
	}
	return payload.Text, nil
}
