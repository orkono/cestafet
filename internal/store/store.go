// Package store keeps cestafet's shared state in a local SQLite database.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver
)

// Store is a handle on the cestafet database.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

const schema = `
CREATE TABLE IF NOT EXISTS sessions (
	id          TEXT PRIMARY KEY,
	claude_pid  INTEGER NOT NULL DEFAULT 0,
	profile     TEXT NOT NULL,
	project     TEXT NOT NULL,
	repo        TEXT NOT NULL DEFAULT '',
	cwd         TEXT NOT NULL,
	branch      TEXT NOT NULL DEFAULT '',
	summary     TEXT NOT NULL DEFAULT '',
	role        TEXT NOT NULL DEFAULT 'member',
	status      TEXT NOT NULL DEFAULT 'live',
	started_at  INTEGER NOT NULL,
	last_seen   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS sessions_project ON sessions(project, status);
CREATE INDEX IF NOT EXISTS sessions_pid ON sessions(claude_pid, status);

CREATE TABLE IF NOT EXISTS prompts (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id  TEXT NOT NULL,
	text        TEXT NOT NULL,
	at          INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS prompts_session ON prompts(session_id, id);

CREATE TABLE IF NOT EXISTS notices (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	project       TEXT NOT NULL,
	from_session  TEXT NOT NULL,
	from_profile  TEXT NOT NULL,
	from_role     TEXT NOT NULL,
	origin        TEXT NOT NULL,
	prompt_id     INTEGER,
	body          TEXT NOT NULL,
	created_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS notices_project ON notices(project, created_at);

CREATE TABLE IF NOT EXISTS deliveries (
	notice_id     INTEGER NOT NULL,
	to_session    TEXT NOT NULL,
	delivered_at  INTEGER,
	acked_at      INTEGER,
	reply         TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (notice_id, to_session)
);
CREATE INDEX IF NOT EXISTS deliveries_pending ON deliveries(to_session, delivered_at);
`

// migrations upgrade a database step by step; PRAGMA user_version records the
// last step applied. Index i is the step from version i to i+1. The base schema
// above stays the v0.1.0 one, so new and old databases take the same path.
var migrations = []string{
	// v0.2: standing rules.
	`ALTER TABLE notices ADD COLUMN kind TEXT NOT NULL DEFAULT 'info';
	ALTER TABLE notices ADD COLUMN expires_at INTEGER;
	ALTER TABLE notices ADD COLUMN lifted_at INTEGER;
	ALTER TABLE notices ADD COLUMN lifted_by TEXT;
	ALTER TABLE notices ADD COLUMN lifts INTEGER;
	CREATE INDEX IF NOT EXISTS notices_rules ON notices(project, kind, lifted_at);`,
	// v0.2: guard patterns on rules, newline-separated.
	`ALTER TABLE notices ADD COLUMN guards TEXT NOT NULL DEFAULT '';`,
	// Windows support: the owning claude process's creation time (unix ms, 0 = unknown), so a
	// reused pid is not taken for the same process.
	`ALTER TABLE sessions ADD COLUMN claude_started INTEGER NOT NULL DEFAULT 0;`,
	// v0.4: who a notice was sent to: 'all' (the project) or 'to' (named sessions); NULL for
	// info notices sent before this step, whose audience is unknown and which are never
	// backfilled. Rules were always project-wide (orientation, guards, lifts), so they get 'all'.
	`ALTER TABLE notices ADD COLUMN audience TEXT;
	UPDATE notices SET audience = 'all' WHERE kind = 'rule';`,
}

// migrate applies the pending steps one transaction at a time. Each step reads
// the version again under the write lock (transactions are immediate), so when
// several processes open an older database at once, a step one of them has just
// applied is skipped by the others instead of failing. An up-to-date database,
// the usual case, is recognised by a plain read without waiting for the write
// lock, so a hook is never held up behind another writer.
func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if version >= len(migrations) {
		return nil
	}
	for {
		done, err := migrateStep(db)
		if err != nil || done {
			return err
		}
	}
}

// migrateStep applies the next pending step; done is true when none is left.
func migrateStep(db *sql.DB) (done bool, err error) {
	tx, err := db.Begin()
	if err != nil {
		return false, fmt.Errorf("migrate: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var v int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return false, fmt.Errorf("read schema version: %w", err)
	}
	if v >= len(migrations) {
		return true, nil
	}
	if _, err := tx.Exec(migrations[v]); err != nil {
		return false, fmt.Errorf("migrate to %d: %w", v+1, err)
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, v+1)); err != nil {
		return false, fmt.Errorf("migrate to %d: %w", v+1, err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("migrate to %d: %w", v+1, err)
	}
	return false, nil
}

// DefaultPath returns the database location: $CESTAFET_DB, else
// $XDG_DATA_HOME/cestafet/bus.db, else %USERPROFILE%\.cestafet\bus.db on
// Windows (outside AppData, which the Claude desktop app's package redirects)
// and ~/.local/share/cestafet/bus.db elsewhere.
func DefaultPath() (string, error) {
	if p := os.Getenv("CESTAFET_DB"); p != "" {
		return p, nil
	}
	if base := os.Getenv("XDG_DATA_HOME"); base != "" {
		return filepath.Join(base, "cestafet", "bus.db"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("locate home directory: %w", err)
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(home, ".cestafet", "bus.db"), nil
	}
	return filepath.Join(home, ".local", "share", "cestafet", "bus.db"), nil
}

// Open opens (and creates if needed) the database at path. The directory is
// created with mode 0700 and the file with mode 0600.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create database file: %w", err)
	}
	_ = f.Close()

	dsn, err := fileURI(path)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db, now: time.Now}, nil
}

// fileURI builds the SQLite URI for a database file. The path is made absolute
// and percent-encoded, so spaces, '#', '%' and '?' in a home directory (common
// on Windows) cannot cut the path short or be read as URI syntax.
func fileURI(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("database path: %w", err)
	}
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // C:/Users/... → /C:/Users/...
	}
	u := url.URL{Scheme: "file", Path: p,
		// _txlock=immediate: every transaction writes, so it takes the write lock at
		// BEGIN. Concurrent writers queue on busy_timeout instead of failing on a
		// stale snapshot, and a transaction's reads (Send's recipients, a new
		// session's backfill) cannot be outdated by a commit in between.
		RawQuery: "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_txlock=immediate"}
	return u.String(), nil
}

// OpenDefault opens the database at DefaultPath.
func OpenDefault() (*Store, error) {
	p, err := DefaultPath()
	if err != nil {
		return nil, err
	}
	return Open(p)
}

// Close releases the database handle.
func (s *Store) Close() error { return s.db.Close() }

// SetClock replaces the time source; used by tests.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

func (s *Store) unix() int64 { return s.now().Unix() }

// ErrNotFound is returned when a requested record does not exist.
var ErrNotFound = errors.New("not found")
