package state

import (
	"testing"
	"time"
)

func TestDBPromoteAndStatus(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	profileID := "22222222-2222-4222-8222-000000000001"
	scan1 := "scan-1"
	if err := db.StartScanRun(scan1, profileID, "scan", time.Now()); err != nil {
		t.Fatal(err)
	}
	var h [32]byte
	h[0] = 0xab
	if err := db.InsertStagingBatch(scan1, []Entry{{Path: "a.mkv", Size: 10, MtimeNs: 100, Hash: h}}); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordIssuesBatch(scan1, []Issue{{Path: "K: a/b?.mkv", Code: "SMB_UNSAFE_CHAR", Severity: "WARN", Detail: ":"}}); err != nil {
		t.Fatal(err)
	}
	if err := db.PromoteStagingToCurrent(profileID, scan1); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishScanRun(ScanRun{ScanID: scan1, Status: "COMPLETE", EntryCount: 1, HashedCount: 1, IssueCount: 1}); err != nil {
		t.Fatal(err)
	}

	entries, err := db.QueryCurrentEntries(profileID)
	if err != nil || len(entries) != 1 || entries[0].Path != "a.mkv" {
		t.Fatalf("unexpected current entries: %+v err=%v", entries, err)
	}
	st, err := db.QueryProfileStatus(profileID)
	if err != nil {
		t.Fatal(err)
	}
	if st.EntryCount != 1 || st.TotalBytes != 10 || st.SMBWarnCount != 1 {
		t.Fatalf("unexpected status: %+v", st)
	}

	// Simulate leftover RUNNING scan on restart.
	if err := db.StartScanRun("scan-stale", profileID, "scan", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := db.MarkStaleRunningInterrupted(); err != nil {
		t.Fatal(err)
	}
	st2, err := db.QueryProfileStatus(profileID)
	if err != nil || st2.LatestScan == nil || st2.LatestScan.Status != "INTERRUPTED" {
		t.Fatalf("expected INTERRUPTED latest scan, got %+v err=%v", st2.LatestScan, err)
	}
}

func TestOpenReadOnlyPreservesRunningScan(t *testing.T) {
	dir := t.TempDir()
	rw, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer rw.Close()

	profileID := "22222222-2222-4222-8222-000000000001"
	if err := rw.StartScanRun("scan-running", profileID, "scan", time.Now()); err != nil {
		t.Fatal(err)
	}
	var h [32]byte
	h[0] = 0xcd
	if err := rw.UpsertHashCacheBatch(profileID, []CacheEntry{
		{Path: "ep1.mkv", Size: 1000, MtimeNs: 1, Dev: 1, Inode: 1, Hash: h, VerifiedAt: time.Now().UTC().Format(time.RFC3339)},
		{Path: "ep2.mkv", Size: 2500, MtimeNs: 2, Dev: 1, Inode: 2, Hash: h, VerifiedAt: time.Now().UTC().Format(time.RFC3339)},
	}); err != nil {
		t.Fatal(err)
	}

	ro, err := OpenReadOnly(dir)
	if err != nil {
		t.Fatalf("OpenReadOnly failed: %v", err)
	}
	defer ro.Close()

	st, err := ro.QueryProfileStatus(profileID)
	if err != nil {
		t.Fatalf("ro QueryProfileStatus failed: %v", err)
	}
	if st.LatestScan == nil || st.LatestScan.Status != "RUNNING" {
		t.Fatalf("expected RUNNING status preserved, got %+v", st.LatestScan)
	}
	if st.CachedCount != 2 || st.CachedBytes != 3500 {
		t.Fatalf("expected cachedCount=2 cachedBytes=3500, got count=%d bytes=%d", st.CachedCount, st.CachedBytes)
	}

	if err := ro.MarkStaleRunningInterrupted(); err == nil {
		t.Fatal("expected write via OpenReadOnly to fail")
	}

	stAfter, err := rw.QueryProfileStatus(profileID)
	if err != nil || stAfter.LatestScan == nil || stAfter.LatestScan.Status != "RUNNING" {
		t.Fatalf("expected RUNNING status unchanged after read-only attempt, got %+v err=%v", stAfter.LatestScan, err)
	}
}
