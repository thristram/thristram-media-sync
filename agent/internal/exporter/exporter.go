package exporter

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"

	"github.com/thristram/thristram-media-sync/agent/internal/config"
	"github.com/thristram/thristram-media-sync/agent/internal/hash"
	"github.com/thristram/thristram-media-sync/agent/internal/state"
)

const snapshotSchemaSQL = `
CREATE TABLE meta (
	k TEXT PRIMARY KEY NOT NULL,
	v TEXT NOT NULL
);

CREATE TABLE entries (
	item_key TEXT PRIMARY KEY NOT NULL,
	path     TEXT NOT NULL,
	size     INTEGER NOT NULL,
	mtime_ns INTEGER,
	hash     BLOB,
	rev      INTEGER NOT NULL,
	deleted  INTEGER NOT NULL CHECK (deleted IN (0, 1))
);

CREATE INDEX by_content ON entries (size, hash);
`

// LatestPointer matches docs/contracts/schemas/latest.schema.json (v: 1).
type LatestPointer struct {
	V               int    `json:"v"`
	ProfileID       string `json:"profileId"`
	Side            string `json:"side"`
	RootID          string `json:"rootId"`
	ScanID          string `json:"scanId"`
	Epoch           int64  `json:"epoch"`
	RuleHash        string `json:"ruleHash"`
	EntryCount      int64  `json:"entryCount"`
	ObservedAt      string `json:"observedAt"`
	RawBytes        int64  `json:"rawBytes"`
	CompressedBytes int64  `json:"compressedBytes"`
	CompressedHash  string `json:"compressedHash"`
	CompressedSHA256 string `json:"compressedSha256"`
}

// ExportSnapshot exports the latest COMPLETE entries for profile from db into
// exportDir/{profileId}/{scanId}.db.zst and atomically updates latest.json.
func ExportSnapshot(db *state.DB, exportDir string, profile config.ProfileConfig, keepExports int) (*LatestPointer, error) {
	lastRun, err := db.QueryLatestCompleteScan(profile.ProfileID)
	if err != nil {
		return nil, fmt.Errorf("query latest complete scan: %w", err)
	}
	if lastRun == nil {
		return nil, fmt.Errorf("no COMPLETE scan available for profile %s", profile.ProfileID)
	}
	ruleHash, err := config.RuleHash(profile)
	if err != nil {
		return nil, err
	}
	entries, err := db.QueryCurrentEntries(profile.ProfileID)
	if err != nil {
		return nil, fmt.Errorf("query current entries: %w", err)
	}

	profileExportDir := filepath.Join(exportDir, profile.ProfileID)
	if err := os.MkdirAll(profileExportDir, 0o755); err != nil {
		return nil, fmt.Errorf("create export dir %q: %w", profileExportDir, err)
	}

	// Ensure export scanId is unique per exported snapshot file (and valid UUID).
	exportScanID := lastRun.ScanID
	if _, err := uuid.Parse(exportScanID); err != nil {
		exportScanID = uuid.NewString()
	}
	finalZstPath := filepath.Join(profileExportDir, exportScanID+".db.zst")
	if _, err := os.Stat(finalZstPath); err == nil {
		// Re-exporting produces a new unique scanId so existing snapshots stay immutable.
		exportScanID = uuid.NewString()
		finalZstPath = filepath.Join(profileExportDir, exportScanID+".db.zst")
	}

	observedAt := lastRun.FinishedAt
	if observedAt == "" {
		observedAt = time.Now().UTC().Format(time.RFC3339)
	}

	tmpDBPath := filepath.Join(profileExportDir, "."+exportScanID+".db.tmp")
	tmpZstPath := filepath.Join(profileExportDir, "."+exportScanID+".db.zst.tmp")
	tmpLatestPath := filepath.Join(profileExportDir, "latest.json.tmp")
	finalLatestPath := filepath.Join(profileExportDir, "latest.json")

	defer func() {
		_ = os.Remove(tmpDBPath)
		_ = os.Remove(tmpZstPath)
		_ = os.Remove(tmpLatestPath)
	}()

	if err := buildCleanSnapshotDB(tmpDBPath, profile, exportScanID, observedAt, ruleHash, entries); err != nil {
		return nil, err
	}

	rawBytes, compBytes, b3Hex, sha256Hex, err := hash.CompressZstdAndHash(tmpDBPath, tmpZstPath)
	if err != nil {
		return nil, err
	}
	_ = os.Remove(tmpDBPath)

	if err := os.Rename(tmpZstPath, finalZstPath); err != nil {
		return nil, fmt.Errorf("atomic rename snapshot zst: %w", err)
	}

	ptr := &LatestPointer{
		V:                1,
		ProfileID:        profile.ProfileID,
		Side:             profile.Side,
		RootID:           profile.RootID,
		ScanID:           exportScanID,
		Epoch:            profile.Epoch,
		RuleHash:         ruleHash,
		EntryCount:       int64(len(entries)),
		ObservedAt:       observedAt,
		RawBytes:         rawBytes,
		CompressedBytes:  compBytes,
		CompressedHash:   b3Hex,
		CompressedSHA256: sha256Hex,
	}

	rawJSON, err := json.MarshalIndent(ptr, "", "  ")
	if err != nil {
		return nil, err
	}
	rawJSON = append(rawJSON, '\n')
	if err := writeFileAtomic(tmpLatestPath, finalLatestPath, rawJSON); err != nil {
		return nil, fmt.Errorf("write latest.json: %w", err)
	}

	if keepExports > 0 {
		_ = pruneOldExports(profileExportDir, exportScanID+".db.zst", keepExports)
	}

	return ptr, nil
}

// ReadLatest reads latest.json for profileID if it exists.
func ReadLatest(exportDir, profileID string) (*LatestPointer, error) {
	p := filepath.Join(exportDir, profileID, "latest.json")
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var ptr LatestPointer
	if err := json.Unmarshal(raw, &ptr); err != nil {
		return nil, err
	}
	return &ptr, nil
}

func buildCleanSnapshotDB(dbPath string, profile config.ProfileConfig, scanID, observedAt, ruleHash string, entries []state.Entry) error {
	_ = os.Remove(dbPath)
	sqlDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return fmt.Errorf("create temp snapshot db: %w", err)
	}
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(1)

	setup := []string{
		"PRAGMA page_size = 4096;",
		"PRAGMA journal_mode = DELETE;",
		"PRAGMA user_version = 1;",
		snapshotSchemaSQL,
	}
	for _, stmt := range setup {
		if _, err := sqlDB.Exec(stmt); err != nil {
			return fmt.Errorf("snapshot setup %q: %w", stmt, err)
		}
	}

	tx, err := sqlDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	metaKV := [][2]string{
		{"kind", "HEAD"},
		{"profileId", profile.ProfileID},
		{"epoch", strconv.FormatInt(profile.Epoch, 10)},
		{"side", profile.Side},
		{"rootId", profile.RootID},
		{"scanId", scanID},
		{"observedAt", observedAt},
		{"complete", "1"},
		{"algo", "blake3-256"},
		{"ruleHash", ruleHash},
		{"entryCount", strconv.Itoa(len(entries))},
	}
	metaStmt, err := tx.Prepare(`INSERT INTO meta (k, v) VALUES (?, ?)`)
	if err != nil {
		return err
	}
	for _, kv := range metaKV {
		if _, err := metaStmt.Exec(kv[0], kv[1]); err != nil {
			metaStmt.Close()
			return err
		}
	}
	metaStmt.Close()

	entryStmt, err := tx.Prepare(`
		INSERT INTO entries (item_key, path, size, mtime_ns, hash, rev, deleted)
		VALUES (?, ?, ?, ?, ?, 0, 0)
	`)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if _, err := entryStmt.Exec(e.Path, e.Path, e.Size, e.MtimeNs, e.Hash[:]); err != nil {
			entryStmt.Close()
			return err
		}
	}
	entryStmt.Close()

	if err := tx.Commit(); err != nil {
		return err
	}

	var check string
	if err := sqlDB.QueryRow(`PRAGMA integrity_check;`).Scan(&check); err != nil {
		return fmt.Errorf("integrity_check failed: %w", err)
	}
	if check != "ok" {
		return fmt.Errorf("integrity_check returned %q", check)
	}
	return sqlDB.Close()
}

func writeFileAtomic(tmpPath, finalPath string, data []byte) error {
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, finalPath)
}

func pruneOldExports(dir, activeName string, keep int) error {
	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	type fileItem struct {
		name    string
		modTime time.Time
	}
	var items []fileItem
	for _, de := range dirEntries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".db.zst") {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		items = append(items, fileItem{name: de.Name(), modTime: info.ModTime()})
	}
	if len(items) <= keep {
		return nil
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].name == activeName {
			return true
		}
		if items[j].name == activeName {
			return false
		}
		return items[i].modTime.After(items[j].modTime)
	})
	for _, it := range items[keep:] {
		if it.name == activeName {
			continue
		}
		_ = os.Remove(filepath.Join(dir, it.name))
	}
	return nil
}
