package scanner

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/thristram/thristram-media-sync/agent/internal/config"
	"github.com/thristram/thristram-media-sync/agent/internal/hash"
	"github.com/thristram/thristram-media-sync/agent/internal/state"
)

func testProfile(mediaRoot string) config.ProfileConfig {
	return config.ProfileConfig{
		ProfileID: "22222222-2222-4222-8222-000000000001",
		Name:      "Anime",
		Side:      "SEA",
		RootID:    "33333333-3333-4333-8333-000000000001",
		MediaRoot: mediaRoot,
		Epoch:     1,
	}
}

func TestIncrementalCacheAndVerify_A02(t *testing.T) {
	tmp := t.TempDir()
	media := filepath.Join(tmp, "media")
	if err := os.MkdirAll(media, 0o755); err != nil {
		t.Fatal(err)
	}
	const total = 1000
	oldTime := time.Now().Add(-1 * time.Hour)
	for i := 0; i < total; i++ {
		p := filepath.Join(media, fmt.Sprintf("ep_%04d.mkv", i))
		if err := os.WriteFile(p, []byte(fmt.Sprintf("content-%04d", i)), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, oldTime, oldTime)
	}

	db, err := state.Open(filepath.Join(tmp, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	profile := testProfile(media)
	r1, err := Run(context.Background(), db, profile, Options{Mode: ModeScan, Workers: 2, StabilityWait: 0})
	if err != nil || r1.Status != "COMPLETE" || r1.HashedCount != total || r1.ReusedCount != 0 {
		t.Fatalf("initial scan unexpected: %+v err=%v", r1, err)
	}

	// Modify 5 files with new content & newer mtime.
	for i := 0; i < 5; i++ {
		p := filepath.Join(media, fmt.Sprintf("ep_%04d.mkv", i))
		if err := os.WriteFile(p, []byte(fmt.Sprintf("updated-%04d", i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r2, err := Run(context.Background(), db, profile, Options{Mode: ModeScan, Workers: 2, StabilityWait: 0})
	if err != nil || r2.Status != "COMPLETE" || r2.HashedCount != 5 || r2.ReusedCount != total-5 {
		t.Fatalf("incremental scan unexpected: %+v err=%v", r2, err)
	}

	// Mutate 1 file keeping identical size and mtime (silent corruption).
	victim := filepath.Join(media, "ep_0010.mkv")
	fi, err := os.Stat(victim)
	if err != nil {
		t.Fatal(err)
	}
	origMod := fi.ModTime()
	newData := []byte("CORRUPT-0010") // same 12 bytes as "content-0010"
	if err := os.WriteFile(victim, newData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(victim, origMod, origMod); err != nil {
		t.Fatal(err)
	}

	// Verify mode must bypass cache and detect the new BLAKE3 hash.
	r3, err := Run(context.Background(), db, profile, Options{Mode: ModeVerify, Workers: 1, StabilityWait: 0})
	if err != nil || r3.Status != "COMPLETE" || r3.HashedCount != total {
		t.Fatalf("verify scan unexpected: %+v err=%v", r3, err)
	}
	entries, err := db.QueryCurrentEntries(profile.ProfileID)
	if err != nil {
		t.Fatal(err)
	}
	wantHash := hash.BLAKE3Bytes(newData)
	found := false
	for _, e := range entries {
		if e.Path == "ep_0010.mkv" {
			found = true
			if e.Hash != wantHash {
				t.Fatalf("verify failed to detect silent change: got %x want %x", e.Hash, wantHash)
			}
		}
	}
	if !found {
		t.Fatal("ep_0010.mkv missing from current_entries")
	}
}

func TestStabilityWaitAndExclusions_A03(t *testing.T) {
	tmp := t.TempDir()
	media := filepath.Join(tmp, "media")
	if err := os.MkdirAll(filepath.Join(media, ".mediasync-trash"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(media, "@eaDir"), 0o755); err != nil {
		t.Fatal(err)
	}
	stable := filepath.Join(media, "ok.mkv")
	if err := os.WriteFile(stable, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-10 * time.Minute)
	_ = os.Chtimes(stable, oldTime, oldTime)
	_ = os.WriteFile(filepath.Join(media, ".DS_Store"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(media, "dl.mkv.part"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(media, ".mediasync-trash", "old.mkv"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(media, "@eaDir", "meta"), []byte("x"), 0o644)

	db, err := state.Open(filepath.Join(tmp, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	profile := testProfile(media)
	r1, err := Run(context.Background(), db, profile, Options{Mode: ModeScan, StabilityWait: 0})
	if err != nil || r1.Status != "COMPLETE" || r1.EntryCount != 1 {
		t.Fatalf("expected 1 stable entry, got %+v err=%v", r1, err)
	}

	// Add a brand-new file and modify it during the stability wait window.
	active := filepath.Join(media, "downloading.mkv")
	if err := os.WriteFile(active, []byte("part1"), 0o644); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		_ = os.WriteFile(active, []byte("part1+part2"), 0o644)
	}()

	r2, err := Run(context.Background(), db, profile, Options{Mode: ModeScan, StabilityWait: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if r2.Status != "PARTIAL" || !r2.HasError {
		t.Fatalf("expected PARTIAL due to active file, got %+v", r2)
	}
	// Previous complete snapshot must remain intact (still only ok.mkv).
	entries, err := db.QueryCurrentEntries(profile.ProfileID)
	if err != nil || len(entries) != 1 || entries[0].Path != "ok.mkv" {
		t.Fatalf("expected previous current_entries preserved, got %+v err=%v", entries, err)
	}
}

func TestSMBUnsafeCharWarning_A04(t *testing.T) {
	tmp := t.TempDir()
	media := filepath.Join(tmp, "media")
	unsafeDir := filepath.Join(media, "K: Return of Kings")
	if err := os.MkdirAll(unsafeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unsafeDir, "ep?.mkv"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(media, "trailing "), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := state.Open(filepath.Join(tmp, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	profile := testProfile(media)
	r, err := Run(context.Background(), db, profile, Options{Mode: ModeScan, StabilityWait: 0})
	if err != nil || r.Status != "COMPLETE" || r.EntryCount != 2 {
		t.Fatalf("expected COMPLETE with 2 entries, got %+v err=%v", r, err)
	}
	st, err := db.QueryProfileStatus(profile.ProfileID)
	if err != nil {
		t.Fatal(err)
	}
	if st.SMBWarnCount < 2 {
		t.Fatalf("expected SMB warnings recorded, got %+v", st)
	}
}

func TestInterruptedResumeAndReadOnlyMedia_A06(t *testing.T) {
	tmp := t.TempDir()
	media := filepath.Join(tmp, "media")
	if err := os.MkdirAll(media, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		if err := os.WriteFile(filepath.Join(media, fmt.Sprintf("f_%02d.mkv", i)), []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Make media dir read-only to confirm zero writes occur inside mediaRoot.
	if err := os.Chmod(media, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(media, 0o755)

	db, err := state.Open(filepath.Join(tmp, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	profile := testProfile(media)

	// Run a scan with pre-canceled context to confirm INTERRUPTED status and zero promotion.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rInt, err := Run(ctx, db, profile, Options{Mode: ModeScan, StabilityWait: 0})
	if err != nil || rInt.Status != "INTERRUPTED" {
		t.Fatalf("expected INTERRUPTED, got %+v err=%v", rInt, err)
	}

	// Simulate partial cache already flushed before interruption (first 32 files).
	cacheEntries := make([]state.CacheEntry, 0, 32)
	for i := 0; i < 32; i++ {
		rel := fmt.Sprintf("f_%02d.mkv", i)
		p := filepath.Join(media, rel)
		sum, id, _, err := hash.HashFileVerified(p)
		if err != nil {
			t.Fatal(err)
		}
		cacheEntries = append(cacheEntries, state.CacheEntry{
			Path: rel, Size: id.Size, MtimeNs: id.MtimeNs, Dev: id.Dev, Inode: id.Inode, Hash: sum, VerifiedAt: time.Now().UTC().Format(time.RFC3339),
		})
	}
	if err := db.UpsertHashCacheBatch(profile.ProfileID, cacheEntries); err != nil {
		t.Fatal(err)
	}

	// Resumed scan should reuse the 32 cached files and hash only the remaining 8.
	rRes, err := Run(context.Background(), db, profile, Options{Mode: ModeScan, StabilityWait: 0})
	if err != nil || rRes.Status != "COMPLETE" || rRes.ReusedCount != 32 || rRes.HashedCount != 8 {
		t.Fatalf("expected resumed scan reused=32 hashed=8, got %+v err=%v", rRes, err)
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func TestProgressLogging(t *testing.T) {
	tmp := t.TempDir()
	media := filepath.Join(tmp, "media")
	if err := os.MkdirAll(media, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("a"), 1024*1024)
	for i := 0; i < 60; i++ {
		if err := os.WriteFile(filepath.Join(media, fmt.Sprintf("p_%02d.bin", i)), payload, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	db, err := state.Open(filepath.Join(tmp, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var out syncBuffer
	logger := log.New(&out, "", 0)
	res, err := Run(context.Background(), db, testProfile(media), Options{
		Mode:             ModeScan,
		Workers:          1,
		StabilityWait:    0,
		ProgressInterval: 1 * time.Millisecond,
		Logger:           logger,
		LogPrefix:        "[SEA/Anime]",
	})
	if err != nil || res.Status != "COMPLETE" || res.HashedCount != 60 {
		t.Fatalf("unexpected scan result: %+v err=%v", res, err)
	}
	if !strings.Contains(out.String(), "[SEA/Anime] progress:") {
		t.Fatalf("expected progress log line, got %q", out.String())
	}
}
