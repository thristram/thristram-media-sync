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
