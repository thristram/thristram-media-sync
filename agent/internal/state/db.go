package state

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const schemaSQL = `
CREATE TABLE IF NOT EXISTS hash_cache (
	profile_id  TEXT NOT NULL,
	path        TEXT NOT NULL,
	size        INTEGER NOT NULL,
	mtime_ns    INTEGER NOT NULL,
	dev         INTEGER NOT NULL,
	inode       INTEGER NOT NULL,
	hash        BLOB NOT NULL,
	verified_at TEXT NOT NULL,
	PRIMARY KEY (profile_id, path)
);

CREATE TABLE IF NOT EXISTS scan_runs (
	scan_id      TEXT PRIMARY KEY,
	profile_id   TEXT NOT NULL,
	mode         TEXT NOT NULL,
	started_at   TEXT NOT NULL,
	finished_at  TEXT,
	status       TEXT NOT NULL,
	entry_count  INTEGER NOT NULL DEFAULT 0,
	hashed_count INTEGER NOT NULL DEFAULT 0,
	reused_count INTEGER NOT NULL DEFAULT 0,
	issue_count  INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_scan_runs_profile_started
	ON scan_runs (profile_id, started_at DESC);

CREATE TABLE IF NOT EXISTS current_entries (
	profile_id TEXT NOT NULL,
	path       TEXT NOT NULL,
	size       INTEGER NOT NULL,
	mtime_ns   INTEGER NOT NULL,
	hash       BLOB NOT NULL,
	scan_id    TEXT NOT NULL,
	PRIMARY KEY (profile_id, path)
);

CREATE TABLE IF NOT EXISTS staging_entries (
	scan_id  TEXT NOT NULL,
	path     TEXT NOT NULL,
	size     INTEGER NOT NULL,
	mtime_ns INTEGER NOT NULL,
	hash     BLOB NOT NULL,
	PRIMARY KEY (scan_id, path)
);

CREATE TABLE IF NOT EXISTS scan_issues (
	scan_id  TEXT NOT NULL,
	path     TEXT NOT NULL,
	code     TEXT NOT NULL,
	severity TEXT NOT NULL,
	detail   TEXT NOT NULL,
	PRIMARY KEY (scan_id, path, code)
);
`

// CacheEntry mirrors one row in hash_cache.
type CacheEntry struct {
	Path       string
	Size       int64
	MtimeNs    int64
	Dev        uint64
	Inode      uint64
	Hash       [32]byte
	VerifiedAt string
}

// Entry mirrors one row in current_entries / staging_entries.
type Entry struct {
	Path    string
	Size    int64
	MtimeNs int64
	Hash    [32]byte
	ScanID  string
}

// Issue mirrors one row in scan_issues.
type Issue struct {
	Path     string `json:"path"`
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Detail   string `json:"detail"`
}

// ScanRun mirrors one row in scan_runs.
type ScanRun struct {
	ScanID      string `json:"scanId"`
	ProfileID   string `json:"profileId"`
	Mode        string `json:"mode"`
	StartedAt   string `json:"startedAt"`
	FinishedAt  string `json:"finishedAt,omitempty"`
	Status      string `json:"status"`
	EntryCount  int64  `json:"entryCount"`
	HashedCount int64  `json:"hashedCount"`
	ReusedCount int64  `json:"reusedCount"`
	IssueCount  int64  `json:"issueCount"`
}

// ProfileStatus summarizes the stored state for one profile.
type ProfileStatus struct {
	LastCompleteScan *ScanRun `json:"lastCompleteScan,omitempty"`
	LatestScan       *ScanRun `json:"latestScan,omitempty"`
	EntryCount       int64    `json:"entryCount"`
	TotalBytes       int64    `json:"totalBytes"`
	CachedCount      int64    `json:"cachedCount"`
	CachedBytes      int64    `json:"cachedBytes"`
	SMBWarnCount     int64    `json:"smbWarnCount"`
	SMBWarnSamples   []Issue  `json:"smbWarnSamples,omitempty"`
	RecentErrors     []Issue  `json:"recentErrors,omitempty"`
}

// DB wraps the agent's local SQLite state database.
type DB struct {
	sql *sql.DB
}

// Open creates stateDir if needed, opens agent.db in WAL mode, and runs schema setup.
func Open(stateDir string) (*DB, error) {
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return nil, fmt.Errorf("create stateDir %q: %w", stateDir, err)
	}
	dbPath := filepath.Join(stateDir, "agent.db")
	sqlDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %q: %w", dbPath, err)
	}
	sqlDB.SetMaxOpenConns(1)

	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA foreign_keys=ON;",
	}
	for _, p := range pragmas {
		if _, err := sqlDB.Exec(p); err != nil {
			sqlDB.Close()
			return nil, fmt.Errorf("exec %q: %w", p, err)
		}
	}
	if _, err := sqlDB.Exec(schemaSQL); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}
	return &DB{sql: sqlDB}, nil
}

// OpenReadOnly opens an existing agent.db in read-only query mode without creating
// files, running schema DDL, or modifying scan state.
func OpenReadOnly(stateDir string) (*DB, error) {
	dbPath := filepath.Join(stateDir, "agent.db")
	if _, err := os.Stat(dbPath); err != nil {
		return nil, fmt.Errorf("state db not found at %q: %w", dbPath, err)
	}
	sqlDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite read-only %q: %w", dbPath, err)
	}
	sqlDB.SetMaxOpenConns(1)

	pragmas := []string{
		"PRAGMA busy_timeout=5000;",
		"PRAGMA query_only=ON;",
	}
	for _, p := range pragmas {
		if _, err := sqlDB.Exec(p); err != nil {
			sqlDB.Close()
			return nil, fmt.Errorf("exec %q: %w", p, err)
		}
	}
	return &DB{sql: sqlDB}, nil
}

// Close closes the underlying SQLite connection.
func (d *DB) Close() error {
	return d.sql.Close()
}

// MarkStaleRunningInterrupted marks any leftover RUNNING scan runs as INTERRUPTED on startup.
func (d *DB) MarkStaleRunningInterrupted() error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := d.sql.Exec(
		`UPDATE scan_runs SET status = 'INTERRUPTED', finished_at = ? WHERE status = 'RUNNING'`,
		now,
	)
	return err
}

// LoadHashCache loads all cached entries for profileID keyed by relative path.
func (d *DB) LoadHashCache(profileID string) (map[string]CacheEntry, error) {
	rows, err := d.sql.Query(
		`SELECT path, size, mtime_ns, dev, inode, hash, verified_at FROM hash_cache WHERE profile_id = ?`,
		profileID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]CacheEntry)
	for rows.Next() {
		var e CacheEntry
		var hashBlob []byte
		if err := rows.Scan(&e.Path, &e.Size, &e.MtimeNs, &e.Dev, &e.Inode, &hashBlob, &e.VerifiedAt); err != nil {
			return nil, err
		}
		if len(hashBlob) != 32 {
			continue
		}
		copy(e.Hash[:], hashBlob)
		out[e.Path] = e
	}
	return out, rows.Err()
}

// UpsertHashCacheBatch writes a batch of cache entries atomically.
func (d *DB) UpsertHashCacheBatch(profileID string, entries []CacheEntry) error {
	if len(entries) == 0 {
		return nil
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO hash_cache (profile_id, path, size, mtime_ns, dev, inode, hash, verified_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(profile_id, path) DO UPDATE SET
			size = excluded.size,
			mtime_ns = excluded.mtime_ns,
			dev = excluded.dev,
			inode = excluded.inode,
			hash = excluded.hash,
			verified_at = excluded.verified_at
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, e := range entries {
		if _, err := stmt.Exec(profileID, e.Path, e.Size, e.MtimeNs, int64(e.Dev), int64(e.Inode), e.Hash[:], e.VerifiedAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// StartScanRun inserts a new RUNNING scan_runs record.
func (d *DB) StartScanRun(scanID, profileID, mode string, startedAt time.Time) error {
	_, err := d.sql.Exec(
		`INSERT INTO scan_runs (scan_id, profile_id, mode, started_at, status) VALUES (?, ?, ?, ?, 'RUNNING')`,
		scanID, profileID, mode, startedAt.UTC().Format(time.RFC3339),
	)
	return err
}

// FinishScanRun updates a scan run with final status and counters.
func (d *DB) FinishScanRun(run ScanRun) error {
	finished := run.FinishedAt
	if finished == "" {
		finished = time.Now().UTC().Format(time.RFC3339)
	}
	_, err := d.sql.Exec(`
		UPDATE scan_runs
		SET finished_at = ?, status = ?, entry_count = ?, hashed_count = ?, reused_count = ?, issue_count = ?
		WHERE scan_id = ?
	`, finished, run.Status, run.EntryCount, run.HashedCount, run.ReusedCount, run.IssueCount, run.ScanID)
	return err
}

// InsertStagingBatch writes a batch of entries into staging_entries.
func (d *DB) InsertStagingBatch(scanID string, entries []Entry) error {
	if len(entries) == 0 {
		return nil
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO staging_entries (scan_id, path, size, mtime_ns, hash)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(scan_id, path) DO UPDATE SET
			size = excluded.size,
			mtime_ns = excluded.mtime_ns,
			hash = excluded.hash
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, e := range entries {
		if _, err := stmt.Exec(scanID, e.Path, e.Size, e.MtimeNs, e.Hash[:]); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RecordIssuesBatch records a batch of scan issues.
func (d *DB) RecordIssuesBatch(scanID string, issues []Issue) error {
	if len(issues) == 0 {
		return nil
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO scan_issues (scan_id, path, code, severity, detail)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(scan_id, path, code) DO UPDATE SET
			severity = excluded.severity,
			detail = excluded.detail
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, iss := range issues {
		if _, err := stmt.Exec(scanID, iss.Path, iss.Code, iss.Severity, iss.Detail); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PromoteStagingToCurrent atomically replaces current_entries for profileID with
// the contents of staging_entries for scanID, then cleans up staging rows for scanID.
func (d *DB) PromoteStagingToCurrent(profileID, scanID string) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM current_entries WHERE profile_id = ?`, profileID); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO current_entries (profile_id, path, size, mtime_ns, hash, scan_id)
		SELECT ?, path, size, mtime_ns, hash, scan_id
		FROM staging_entries
		WHERE scan_id = ?
	`, profileID, scanID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM staging_entries WHERE scan_id = ?`, scanID); err != nil {
		return err
	}
	// Prune cache rows that are no longer present in the completed scan.
	if _, err := tx.Exec(`
		DELETE FROM hash_cache
		WHERE profile_id = ?
		  AND path NOT IN (SELECT path FROM current_entries WHERE profile_id = ?)
	`, profileID, profileID); err != nil {
		return err
	}
	return tx.Commit()
}

// CleanupStaging removes staging rows for an abandoned/partial scan run.
func (d *DB) CleanupStaging(scanID string) error {
	_, err := d.sql.Exec(`DELETE FROM staging_entries WHERE scan_id = ?`, scanID)
	return err
}

// QueryCurrentEntries returns all entries in current_entries for profileID ordered by path.
func (d *DB) QueryCurrentEntries(profileID string) ([]Entry, error) {
	rows, err := d.sql.Query(
		`SELECT path, size, mtime_ns, hash, scan_id FROM current_entries WHERE profile_id = ? ORDER BY path ASC`,
		profileID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Entry
	for rows.Next() {
		var e Entry
		var hashBlob []byte
		if err := rows.Scan(&e.Path, &e.Size, &e.MtimeNs, &hashBlob, &e.ScanID); err != nil {
			return nil, err
		}
		if len(hashBlob) != 32 {
			return nil, fmt.Errorf("invalid hash length %d for path %q", len(hashBlob), e.Path)
		}
		copy(e.Hash[:], hashBlob)
		out = append(out, e)
	}
	return out, rows.Err()
}

// QueryLatestCompleteScan returns the most recent COMPLETE scan run for profileID, or nil.
func (d *DB) QueryLatestCompleteScan(profileID string) (*ScanRun, error) {
	return d.queryOneRun(
		`SELECT scan_id, profile_id, mode, started_at, COALESCE(finished_at, ''), status, entry_count, hashed_count, reused_count, issue_count
		 FROM scan_runs WHERE profile_id = ? AND status = 'COMPLETE' ORDER BY started_at DESC, rowid DESC LIMIT 1`,
		profileID,
	)
}

// QueryProfileStatus collects status metrics and recent warnings/errors for profileID.
func (d *DB) QueryProfileStatus(profileID string) (ProfileStatus, error) {
	var st ProfileStatus
	var err error

	st.LastCompleteScan, err = d.QueryLatestCompleteScan(profileID)
	if err != nil {
		return st, err
	}
	st.LatestScan, err = d.queryOneRun(
		`SELECT scan_id, profile_id, mode, started_at, COALESCE(finished_at, ''), status, entry_count, hashed_count, reused_count, issue_count
		 FROM scan_runs WHERE profile_id = ? ORDER BY started_at DESC, rowid DESC LIMIT 1`,
		profileID,
	)
	if err != nil {
		return st, err
	}

	if err := d.sql.QueryRow(
		`SELECT COUNT(*), COALESCE(SUM(size), 0) FROM current_entries WHERE profile_id = ?`,
		profileID,
	).Scan(&st.EntryCount, &st.TotalBytes); err != nil {
		return st, err
	}
	if err := d.sql.QueryRow(
		`SELECT COUNT(*), COALESCE(SUM(size), 0) FROM hash_cache WHERE profile_id = ?`,
		profileID,
	).Scan(&st.CachedCount, &st.CachedBytes); err != nil {
		return st, err
	}

	if st.LatestScan != nil {
		if err := d.sql.QueryRow(
			`SELECT COUNT(*) FROM scan_issues WHERE scan_id = ? AND code = 'SMB_UNSAFE_CHAR'`,
			st.LatestScan.ScanID,
		).Scan(&st.SMBWarnCount); err != nil {
			return st, err
		}
		st.SMBWarnSamples, err = d.queryIssues(
			`SELECT path, code, severity, detail FROM scan_issues WHERE scan_id = ? AND code = 'SMB_UNSAFE_CHAR' ORDER BY path ASC LIMIT 20`,
			st.LatestScan.ScanID,
		)
		if err != nil {
			return st, err
		}
		st.RecentErrors, err = d.queryIssues(
			`SELECT path, code, severity, detail FROM scan_issues WHERE scan_id = ? AND severity = 'ERROR' ORDER BY path ASC LIMIT 20`,
			st.LatestScan.ScanID,
		)
		if err != nil {
			return st, err
		}
	}

	return st, nil
}

func (d *DB) queryOneRun(query string, args ...any) (*ScanRun, error) {
	var r ScanRun
	err := d.sql.QueryRow(query, args...).Scan(
		&r.ScanID, &r.ProfileID, &r.Mode, &r.StartedAt, &r.FinishedAt,
		&r.Status, &r.EntryCount, &r.HashedCount, &r.ReusedCount, &r.IssueCount,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (d *DB) queryIssues(query string, args ...any) ([]Issue, error) {
	rows, err := d.sql.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Issue
	for rows.Next() {
		var iss Issue
		if err := rows.Scan(&iss.Path, &iss.Code, &iss.Severity, &iss.Detail); err != nil {
			return nil, err
		}
		out = append(out, iss)
	}
	return out, rows.Err()
}
