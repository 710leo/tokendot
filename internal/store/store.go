// Package store keeps TokenDot's data in SQLite: schema, writes, rollups and
// the queries behind the HTTP API.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	//go:embed schema.sql
	schemaSQL string
	//go:embed migrate_002.sql
	migrate002SQL string
	//go:embed migrate_003.sql
	migrate003SQL string
	//go:embed migrate_004.sql
	migrate004SQL string
	//go:embed migrate_005.sql
	migrate005SQL string
	//go:embed migrate_006.sql
	migrate006SQL string
	//go:embed migrate_007.sql
	migrate007SQL string
	//go:embed migrate_008.sql
	migrate008SQL string
	//go:embed migrate_009.sql
	migrate009SQL string
	//go:embed migrate_010.sql
	migrate010SQL string
	//go:embed migrate_011.sql
	migrate011SQL string
	//go:embed migrate_012.sql
	migrate012SQL string
)

// migrations[i] takes a database from version i to version i+1; version 0 is
// an empty file.
var migrations = []string{schemaSQL, migrate002SQL, migrate003SQL, migrate004SQL, migrate005SQL, migrate006SQL, migrate007SQL, migrate008SQL, migrate009SQL, migrate010SQL, migrate011SQL, migrate012SQL}

// schemaVersion is the PRAGMA user_version this build reads and writes.
var schemaVersion = len(migrations)

// Sentinel errors, so the HTTP layer can map them to status codes.
var (
	// ErrBadQuery is returned for invalid query parameters: an unknown
	// measure, group, bucket, token type or time zone, or a bad range or cursor.
	ErrBadQuery = errors.New("store: bad query")
	// ErrNotFound is returned when the requested object does not exist.
	ErrNotFound = errors.New("store: not found")
)

func badQuery(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadQuery, fmt.Sprintf(format, args...))
}

// retentionKey holds the retention cutoff in settings. Names starting with
// reservedPrefix are hidden from Setting and SetSetting so the HTTP layer
// cannot read or move the cutoff by accident.
const (
	reservedPrefix = "_store."
	retentionKey   = reservedPrefix + "retention_cutoff"
	// derivedKey holds the version of the rules the stored unrecorded rows
	// were derived under; see Rederive.
	derivedKey = reservedPrefix + "derived_version"
)

// derivedVersion is the version of the reconciliation rules. 1: a session's
// unrecorded usage is spread over the hours of its parsed usage.
const derivedVersion = 1

const hourMS = int64(time.Hour / time.Millisecond)

// readConns sizes the reader pool. Pure-Go SQLite is bound by CPU, so
// beyond a few queries at once they mostly take turns on the cores: a
// statistics page's burst of requests costs about a quarter more CPU on 8
// connections than on 4, for a small gain in time. No query holds a
// connection while waiting for another, so a small pool cannot deadlock.
const readConns = 4

// Store is the SQLite-backed implementation of API.
type Store struct {
	// w has a single connection; every write goes through it under wmu, so
	// SQLite never sees two writers. r is a pool of read-only connections that
	// WAL lets run alongside the writer.
	w   *sql.DB
	r   *sql.DB
	wmu sync.Mutex

	pmu    sync.RWMutex
	pricer Pricer
}

var _ API = (*Store)(nil)

// Open opens or creates the database at path and applies the schema when the
// database is new.
func Open(ctx context.Context, path string) (*Store, error) {
	w, err := openDB(path, "_txlock=immediate", "_pragma=journal_mode(WAL)", "_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)
	if err := migrate(ctx, w); err != nil {
		w.Close()
		return nil, err
	}
	// mode=ro makes the reader pool read-only at the file level, so even a
	// detector that turned query_only off could not write through Reader.
	//
	// mmap_size: a connection's page cache holds a few megabytes, far less
	// than the requests table, so without a map every statistics query reads
	// its pages again with pread, and the interface sends a page's queries
	// at once, whose reads then contend in the kernel. The map shares the
	// operating system's file cache between connections instead; the value is
	// SQLite's ceiling, which it caps silently anyway. A map is unsafe only
	// when the file shrinks under it, and nothing shrinks it: there is no
	// VACUUM.
	r, err := openDB(path, "mode=ro", "_pragma=query_only(1)", "_pragma=mmap_size(2147418112)")
	if err != nil {
		w.Close()
		return nil, err
	}
	r.SetMaxOpenConns(readConns)
	r.SetMaxIdleConns(readConns)
	if err := r.PingContext(ctx); err != nil {
		w.Close()
		r.Close()
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	return &Store{w: w, r: r}, nil
}

func openDB(path string, params ...string) (*sql.DB, error) {
	// temp_store(MEMORY): a GROUP BY or ORDER BY over the requests table sorts
	// in a temporary B-tree, which otherwise spills to a temp file on every
	// query (megabytes per call, refreshed every few seconds by the interface).
	q := append([]string{"_pragma=busy_timeout(10000)", "_pragma=foreign_keys(1)", "_pragma=temp_store(MEMORY)"}, params...)
	dsn := "file:" + uriPath(path) + "?" + strings.Join(q, "&")
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	return db, nil
}

// uriPath turns a file path into the path part of an SQLite URI. The URI form
// is used because a plain DSN is split at the first '?', which would break
// paths that contain one; SQLite ignores the driver's _-prefixed parameters.
// SQLite decodes %HH in the path and ends it at '?' or '#', so those three
// are escaped; spaces and non-ASCII letters pass as they are.
func uriPath(path string) string {
	p := filepath.ToSlash(path)
	switch {
	case strings.HasPrefix(p, "//"):
		// A UNC path (\\host\share\...) on Windows. Behind "file:" a leading
		// "//" opens an authority, and SQLite accepts only an empty one or
		// "localhost", so give it an empty one: file:////host/share/...
		p = "//" + p
	case filepath.VolumeName(path) != "":
		p = "/" + p // file:/C:/... on Windows
	}
	return strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(p)
}

func migrate(ctx context.Context, db *sql.DB) error {
	var v int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return fmt.Errorf("store: read schema version: %w", err)
	}
	if v > schemaVersion {
		return fmt.Errorf("store: database schema version %d is newer than this build supports (%d); refusing to open it", v, schemaVersion)
	}
	if v < 0 {
		return fmt.Errorf("store: unknown database schema version %d", v)
	}
	for ; v < schemaVersion; v++ {
		if err := migrateStep(ctx, db, v); err != nil {
			return fmt.Errorf("store: migrate schema from version %d to %d: %w", v, v+1, err)
		}
	}
	return nil
}

// migrateStep runs one migration and the version bump in one transaction:
// SQLite DDL and user_version are transactional, so a failure leaves the
// database at its old version, unchanged.
func migrateStep(ctx context.Context, db *sql.DB, from int) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, migrations[from]); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "PRAGMA user_version = "+strconv.Itoa(from+1)); err != nil {
		return err
	}
	return tx.Commit()
}

// Close closes the database.
func (s *Store) Close() error {
	return errors.Join(s.r.Close(), s.w.Close())
}

// SetPricer installs the function used to price derived rows and to reprice.
func (s *Store) SetPricer(p Pricer) {
	s.pmu.Lock()
	s.pricer = p
	s.pmu.Unlock()
}

func (s *Store) getPricer() Pricer {
	s.pmu.RLock()
	defer s.pmu.RUnlock()
	return s.pricer
}

// write runs fn in a write transaction. Writes are serialized by wmu as well
// as by the single writer connection, so a long Reprice cannot interleave
// with an Apply.
func (s *Store) write(ctx context.Context, fn func(tx *sql.Tx) error) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// querier is satisfied by *sql.DB and *sql.Tx. Code that runs inside a write
// transaction must read through that transaction, never the reader pool,
// whose snapshot does not see the uncommitted changes.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func retentionCutoff(ctx context.Context, q querier) (int64, error) {
	var v string
	err := q.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", retentionKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(v, 10, 64)
}

// Reader returns the read-only pool, for the detectors' own queries. It reads
// committed data through WAL and cannot write.
func (s *Store) Reader() *sql.DB { return s.r }

// ---------------------------------------------------------------- findings

// Finding states.
const (
	findingAdopted = "adopted"
	findingIgnored = "ignored"
)

// FindingStates returns every stored decision, ordered by detector.
func (s *Store) FindingStates(ctx context.Context) ([]FindingState, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT detector, state, adopted_at, baseline, reason, updated_at
		FROM finding_states ORDER BY detector`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FindingState{}
	for rows.Next() {
		var f FindingState
		var baseline sql.NullFloat64
		if err := rows.Scan(&f.Detector, &f.State, &f.AdoptedAt, &baseline, &f.Reason, &f.UpdatedAt); err != nil {
			return nil, err
		}
		if baseline.Valid {
			f.Baseline = &baseline.Float64
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// SetFindingState stores a decision by detector. An empty State deletes the
// row; a zero UpdatedAt means now.
func (s *Store) SetFindingState(ctx context.Context, f FindingState) error {
	if f.Detector == "" {
		return badQuery("finding state needs a detector")
	}
	switch f.State {
	case "", findingAdopted, findingIgnored:
	default:
		return badQuery("unknown finding state %q", f.State)
	}
	if f.UpdatedAt == 0 {
		f.UpdatedAt = time.Now().UnixMilli()
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		if f.State == "" {
			_, err := tx.ExecContext(ctx, "DELETE FROM finding_states WHERE detector = ?", f.Detector)
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO finding_states(detector, state, adopted_at, baseline, reason, updated_at)
			VALUES(?, ?, ?, ?, ?, ?)
			ON CONFLICT(detector) DO UPDATE SET state = excluded.state, adopted_at = excluded.adopted_at,
				baseline = excluded.baseline, reason = excluded.reason, updated_at = excluded.updated_at`,
			f.Detector, f.State, f.AdoptedAt, nullFloatPtr(f.Baseline), f.Reason, f.UpdatedAt)
		return err
	})
}

// ---------------------------------------------------------------- settings

// Setting returns the value stored under key.
func (s *Store) Setting(ctx context.Context, key string) (string, bool, error) {
	if strings.HasPrefix(key, reservedPrefix) {
		return "", false, nil
	}
	var v string
	err := s.r.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

// SetSetting stores value under key.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	if key == "" || strings.HasPrefix(key, reservedPrefix) {
		return badQuery("setting key %q is reserved", key)
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			"INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value",
			key, value)
		return err
	})
}

// ------------------------------------------------------------------ prices

// PriceOverrides returns the user's price overrides ordered by model.
func (s *Store) PriceOverrides(ctx context.Context) ([]PriceOverride, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT model, COALESCE(input,0), COALESCE(output,0),
		COALESCE(cache_read,0), COALESCE(cache_write_5m,0), COALESCE(cache_write_1h,0), updated_at
		FROM prices ORDER BY model`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PriceOverride{}
	for rows.Next() {
		var p PriceOverride
		if err := rows.Scan(&p.Model, &p.Input, &p.Output, &p.CacheRead, &p.CacheWrite5m, &p.CacheWrite1h, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetPriceOverride stores a price override. A zero UpdatedAt means now.
func (s *Store) SetPriceOverride(ctx context.Context, p PriceOverride) error {
	if p.Model == "" {
		return badQuery("price override needs a model")
	}
	if p.UpdatedAt == 0 {
		p.UpdatedAt = time.Now().UnixMilli()
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO prices(model, input, output, cache_read, cache_write_5m, cache_write_1h, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(model) DO UPDATE SET input = excluded.input, output = excluded.output,
				cache_read = excluded.cache_read, cache_write_5m = excluded.cache_write_5m,
				cache_write_1h = excluded.cache_write_1h, updated_at = excluded.updated_at`,
			p.Model, p.Input, p.Output, p.CacheRead, p.CacheWrite5m, p.CacheWrite1h, p.UpdatedAt)
		return err
	})
}

// DeletePriceOverride removes the override for model. Removing one that does
// not exist is not an error, so DELETE stays idempotent.
func (s *Store) DeletePriceOverride(ctx context.Context, model string) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM prices WHERE model = ?", model)
		return err
	})
}

// ----------------------------------------------------------------- helpers

func hourOf(ts int64) int64 {
	h := ts - ts%hourMS
	if ts < 0 && ts%hourMS != 0 {
		h -= hourMS
	}
	return h
}

// ceilHour is the first hour start at or after ts.
func ceilHour(ts int64) int64 {
	h := hourOf(ts)
	if h < ts {
		h += hourMS
	}
	return h
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

func nullIntPtr(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

// nullCountPtr is nullIntPtr for the counts the records keep as int.
func nullCountPtr(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullFloatPtr(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

// placeholders returns "?,?,...,?" with n marks.
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

func anys[T any](xs []T) []any {
	out := make([]any, len(xs))
	for i, x := range xs {
		out[i] = x
	}
	return out
}

// rawID is the part of a session ID after the first colon.
func rawID(sessionID string) string {
	if i := strings.IndexByte(sessionID, ':'); i >= 0 {
		return sessionID[i+1:]
	}
	return sessionID
}
