package watcher

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/thristram/thristram-media-sync/agent/internal/config"
)

func TestWatcherDebounceAndNewSubdir(t *testing.T) {
	tmp := t.TempDir()
	media := filepath.Join(tmp, "media")
	if err := os.MkdirAll(media, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		DeviceID:             "11111111-1111-4111-8111-000000000001",
		StateDir:             filepath.Join(tmp, "state"),
		ExportDir:            filepath.Join(tmp, "export"),
		Workers:              1,
		StabilityWaitSeconds: 0,
		KeepExports:          2,
		Profiles: []config.ProfileConfig{{
			ProfileID:   "22222222-2222-4222-8222-000000000001",
			Name:        "Anime",
			Side:        "SEA",
			RootID:      "33333333-3333-4333-8333-000000000001",
			MediaRoot:   media,
			Epoch:       1,
			CloudPolicy: "localOnly",
		}},
	}

	var calls atomic.Int32
	w := New(cfg, 100*time.Millisecond, func(ctx context.Context, p config.ProfileConfig) {
		calls.Add(1)
	}, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()

	time.Sleep(100 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(media, "a.mkv"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(media, "b.mkv"), []byte("2"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	cancel()
	<-done

	if calls.Load() != 1 {
		t.Fatalf("expected debounced single scan call, got %d", calls.Load())
	}
}

func TestWatcherIgnoresExcludedAndChmod(t *testing.T) {
	tmp := t.TempDir()
	media := filepath.Join(tmp, "media")
	if err := os.MkdirAll(media, 0o755); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(media, "existing.mkv")
	if err := os.WriteFile(existing, []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		DeviceID:             "11111111-1111-4111-8111-000000000001",
		StateDir:             filepath.Join(tmp, "state"),
		ExportDir:            filepath.Join(tmp, "export"),
		Workers:              1,
		StabilityWaitSeconds: 0,
		KeepExports:          2,
		Profiles: []config.ProfileConfig{{
			ProfileID:   "22222222-2222-4222-8222-000000000001",
			Name:        "Anime",
			Side:        "SEA",
			RootID:      "33333333-3333-4333-8333-000000000001",
			MediaRoot:   media,
			Epoch:       1,
			CloudPolicy: "localOnly",
		}},
	}

	var calls atomic.Int32
	w := New(cfg, 80*time.Millisecond, func(ctx context.Context, p config.ProfileConfig) {
		calls.Add(1)
	}, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()

	time.Sleep(100 * time.Millisecond)
	for _, name := range []string{".DS_Store", "._appledouble", "download.mkv.part"} {
		if err := os.WriteFile(filepath.Join(media, name), []byte("noise"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(existing, 0o600); err != nil {
		t.Fatal(err)
	}

	time.Sleep(260 * time.Millisecond)
	if got := calls.Load(); got != 0 {
		cancel()
		<-done
		t.Fatalf("expected 0 scan calls for excluded files and chmod, got %d", got)
	}

	if err := os.WriteFile(filepath.Join(media, "real.mkv"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	cancel()
	<-done

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 scan call after real file write, got %d", got)
	}
}
