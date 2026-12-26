package exporter

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	_ "modernc.org/sqlite"

	"github.com/thristram/thristram-media-sync/agent/internal/config"
	"github.com/thristram/thristram-media-sync/agent/internal/hash"
	"github.com/thristram/thristram-media-sync/agent/internal/state"
)

func TestExportSnapshotContract(t *testing.T) {
	tmp := t.TempDir()
	db, err := state.Open(filepath.Join(tmp, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	profile := config.ProfileConfig{
		ProfileID: "22222222-2222-4222-8222-000000000001",
		Name:      "Anime",
		Side:      "SEA",
		RootID:    "33333333-3333-4333-8333-000000000001",
		MediaRoot: filepath.Join(tmp, "media"),
		Epoch:     1,
	}

	scanID := "44444444-4444-4444-8444-000000000001"
	if err := db.StartScanRun(scanID, profile.ProfileID, "scan", time.Now()); err != nil {
		t.Fatal(err)
	}
	entries := []state.Entry{
		{Path: "TV版/示例/第一季/E01.mkv", Size: 3, MtimeNs: 1798102800000000000, Hash: hash.BLAKE3Bytes([]byte("abc"))},
		{Path: "TV版/示例/第一季/E01.nfo", Size: 0, MtimeNs: 1798102800000000000, Hash: hash.BLAKE3Bytes([]byte(""))},
	}
	if err := db.InsertStagingBatch(scanID, entries); err != nil {
		t.Fatal(err)
	}
	if err := db.PromoteStagingToCurrent(profile.ProfileID, scanID); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishScanRun(state.ScanRun{ScanID: scanID, Status: "COMPLETE", EntryCount: 2, HashedCount: 2}); err != nil {
		t.Fatal(err)
	}

	exportDir := filepath.Join(tmp, "export")
	ptr, err := ExportSnapshot(db, exportDir, profile, 2)
	if err != nil {
		t.Fatalf("ExportSnapshot failed: %v", err)
	}

	// Verify latest.json matches contract fields and digests.
	latestBytes, err := os.ReadFile(filepath.Join(exportDir, profile.ProfileID, "latest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var gotLatest map[string]any
	if err := json.Unmarshal(latestBytes, &gotLatest); err != nil {
		t.Fatal(err)
	}
	if int(gotLatest["v"].(float64)) != 1 || gotLatest["entryCount"].(float64) != 2 {
		t.Fatalf("unexpected latest.json: %+v", gotLatest)
	}

	zstPath := filepath.Join(exportDir, profile.ProfileID, ptr.ScanID+".db.zst")
	zstBytes, err := os.ReadFile(zstPath)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(zstBytes)) != ptr.CompressedBytes {
		t.Fatalf("compressedBytes mismatch: %d != %d", len(zstBytes), ptr.CompressedBytes)
	}
	if gotB3 := hash.BLAKE3Hex(zstBytes); gotB3 != ptr.CompressedHash {
		t.Fatalf("compressedHash mismatch: %s != %s", gotB3, ptr.CompressedHash)
	}
	s256 := sha256.Sum256(zstBytes)
	if gotS256 := hex.EncodeToString(s256[:]); gotS256 != ptr.CompressedSHA256 {
		t.Fatalf("compressedSha256 mismatch: %s != %s", gotS256, ptr.CompressedSHA256)
	}

	// Decompress and verify SQLite schema, user_version, integrity_check, meta, entries.
	dec, err := zstd.NewReader(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	rawDB, err := dec.DecodeAll(zstBytes, nil)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(rawDB)) != ptr.RawBytes {
		t.Fatalf("rawBytes mismatch: %d != %d", len(rawDB), ptr.RawBytes)
	}
	unpacked := filepath.Join(tmp, "unpacked.db")
	if err := os.WriteFile(unpacked, rawDB, 0o600); err != nil {
		t.Fatal(err)
	}
	rdb, err := sql.Open("sqlite", unpacked)
	if err != nil {
		t.Fatal(err)
	}
	defer rdb.Close()

	var uv int
	if err := rdb.QueryRow("PRAGMA user_version;").Scan(&uv); err != nil || uv != 1 {
		t.Fatalf("expected user_version=1, got %d err=%v", uv, err)
	}
	var ic string
	if err := rdb.QueryRow("PRAGMA integrity_check;").Scan(&ic); err != nil || ic != "ok" {
		t.Fatalf("integrity_check failed: %q err=%v", ic, err)
	}
	requiredMeta := []string{"kind", "profileId", "epoch", "side", "rootId", "scanId", "observedAt", "complete", "algo", "ruleHash", "entryCount"}
	meta := map[string]string{}
	rows, err := rdb.Query("SELECT k, v FROM meta;")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatal(err)
		}
		meta[k] = v
	}
	rows.Close()
	for _, k := range requiredMeta {
		if _, ok := meta[k]; !ok {
			t.Fatalf("missing required meta key %q", k)
		}
	}
	var count int
	if err := rdb.QueryRow("SELECT COUNT(*) FROM entries WHERE rev = 0 AND deleted = 0 AND length(hash) = 32;").Scan(&count); err != nil || count != 2 {
		t.Fatalf("unexpected entries count=%d err=%v", count, err)
	}

	// Export twice more and verify keepExports=2 prunes the oldest .db.zst.
	ptr2, err := ExportSnapshot(db, exportDir, profile, 2)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	ptr3, err := ExportSnapshot(db, exportDir, profile, 2)
	if err != nil {
		t.Fatal(err)
	}
	if ptr2.ScanID == ptr.ScanID || ptr3.ScanID == ptr2.ScanID {
		t.Fatalf("re-export must assign unique scanIds")
	}
	des, err := os.ReadDir(filepath.Join(exportDir, profile.ProfileID))
	if err != nil {
		t.Fatal(err)
	}
	var zstCount int
	for _, de := range des {
		if strings.HasSuffix(de.Name(), ".db.zst") {
			zstCount++
		}
	}
	if zstCount != 2 {
		t.Fatalf("expected 2 kept .db.zst files, got %d", zstCount)
	}
}
