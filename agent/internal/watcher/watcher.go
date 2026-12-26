package watcher

import (
	"context"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/robfig/cron/v3"

	"github.com/thristram/thristram-media-sync/agent/internal/config"
	"github.com/thristram/thristram-media-sync/agent/internal/pathutil"
)

// ScanFunc is invoked when a profile needs an incremental scan + export.
type ScanFunc func(ctx context.Context, p config.ProfileConfig)

// Watcher combines recursive fsnotify watching with optional cron scheduling.
type Watcher struct {
	cfg      *config.Config
	debounce time.Duration
	onScan   ScanFunc
	logger   *log.Logger
}

// New creates a Watcher for cfg.
func New(cfg *config.Config, debounce time.Duration, onScan ScanFunc, logger *log.Logger) *Watcher {
	if debounce <= 0 {
		debounce = 5 * time.Second
	}
	if logger == nil {
		logger = log.Default()
	}
	return &Watcher{cfg: cfg, debounce: debounce, onScan: onScan, logger: logger}
}

// Run blocks until ctx is canceled, triggering debounced rescans on filesystem events
// and full incremental reconciles on cfg.ScheduleCron.
func (w *Watcher) Run(ctx context.Context) error {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer fsw.Close()

	// Map watched directory -> matching profile index.
	var (
		mu       sync.Mutex
		dirOwner = make(map[string]int)
		timers   = make(map[int]*time.Timer)
		running  = make(map[int]bool)
		pending  = make(map[int]bool)
	)

	var trigger func(idx int)
	trigger = func(idx int) {
		p := w.cfg.Profiles[idx]
		mu.Lock()
		if running[idx] {
			pending[idx] = true
			mu.Unlock()
			return
		}
		running[idx] = true
		mu.Unlock()

		go func() {
			defer func() {
				mu.Lock()
				running[idx] = false
				rerun := pending[idx]
				pending[idx] = false
				mu.Unlock()
				if rerun && ctx.Err() == nil {
					trigger(idx)
				}
			}()
			w.onScan(ctx, p)
		}()
	}

	schedule := func(idx int) {
		mu.Lock()
		defer mu.Unlock()
		if t, ok := timers[idx]; ok {
			t.Reset(w.debounce)
			return
		}
		timers[idx] = time.AfterFunc(w.debounce, func() {
			mu.Lock()
			delete(timers, idx)
			mu.Unlock()
			if ctx.Err() == nil {
				trigger(idx)
			}
		})
	}

	addTree := func(idx int, root string) {
		p := w.cfg.Profiles[idx]
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			if path != p.MediaRoot {
				relOS, rerr := filepath.Rel(p.MediaRoot, path)
				if rerr == nil && pathutil.IsExcluded(filepath.ToSlash(relOS), d.Name(), p.ExcludePatterns) {
					return filepath.SkipDir
				}
			}
			if err := fsw.Add(path); err != nil {
				w.logger.Printf("watcher: skip dir %q: %v", path, err)
				return nil
			}
			mu.Lock()
			dirOwner[path] = idx
			mu.Unlock()
			return nil
		})
	}

	for i, p := range w.cfg.Profiles {
		addTree(i, p.MediaRoot)
	}

	var cronScheduler *cron.Cron
	if w.cfg.ScheduleCron != "" {
		cronScheduler = cron.New()
		_, err := cronScheduler.AddFunc(w.cfg.ScheduleCron, func() {
			w.logger.Printf("watcher: scheduled cron reconcile triggered (%s)", w.cfg.ScheduleCron)
			for i := range w.cfg.Profiles {
				trigger(i)
			}
		})
		if err != nil {
			return err
		}
		cronScheduler.Start()
		defer cronScheduler.Stop()
	}

	for {
		select {
		case <-ctx.Done():
			mu.Lock()
			for _, t := range timers {
				t.Stop()
			}
			mu.Unlock()
			return nil
		case ev, ok := <-fsw.Events:
			if !ok {
				return nil
			}
			const triggerOps = fsnotify.Create | fsnotify.Write | fsnotify.Remove | fsnotify.Rename
			if ev.Op&triggerOps == 0 {
				continue
			}
			idx, found := findOwner(&mu, dirOwner, ev.Name)
			if !found {
				continue
			}
			p := w.cfg.Profiles[idx]
			if relOS, err := filepath.Rel(p.MediaRoot, ev.Name); err == nil {
				if pathutil.IsExcluded(filepath.ToSlash(relOS), filepath.Base(ev.Name), p.ExcludePatterns) {
					continue
				}
			}
			if ev.Has(fsnotify.Create) {
				if fi, err := os.Stat(ev.Name); err == nil && fi.IsDir() {
					addTree(idx, ev.Name)
				}
			}
			schedule(idx)
		case err, ok := <-fsw.Errors:
			if !ok {
				return nil
			}
			w.logger.Printf("watcher: fsnotify error: %v", err)
			// On overflow or watch error, schedule a full reconcile for all profiles.
			for i := range w.cfg.Profiles {
				schedule(i)
			}
		}
	}
}

func findOwner(mu *sync.Mutex, dirOwner map[string]int, name string) (int, bool) {
	mu.Lock()
	defer mu.Unlock()
	if idx, ok := dirOwner[name]; ok {
		return idx, true
	}
	dir := filepath.Dir(name)
	for {
		if idx, ok := dirOwner[dir]; ok {
			return idx, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return 0, false
		}
		dir = parent
	}
}
