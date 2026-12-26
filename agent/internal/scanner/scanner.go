package scanner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/thristram/thristram-media-sync/agent/internal/config"
	"github.com/thristram/thristram-media-sync/agent/internal/hash"
	"github.com/thristram/thristram-media-sync/agent/internal/pathutil"
	"github.com/thristram/thristram-media-sync/agent/internal/state"
)

// Mode selects incremental vs full verification scanning.
type Mode string

const (
	ModeScan   Mode = "scan"
	ModeVerify Mode = "verify"
)

// Options controls runtime scanning parameters.
type Options struct {
	Mode             Mode
	Workers          int
	StabilityWait    time.Duration
	BatchSize        int
	ProgressInterval time.Duration
	Logger           *log.Logger
	LogPrefix        string
	Now              func() time.Time
}

// Result summarizes one completed, partial, or interrupted scan run.
type Result struct {
	ScanID      string
	ProfileID   string
	Mode        Mode
	Status      string // COMPLETE, PARTIAL, INTERRUPTED
	EntryCount  int64
	HashedCount int64
	ReusedCount int64
	IssueCount  int64
	HasError    bool
}

type hashJob struct {
	relPath string
	absPath string
	preID   hash.StatIdentity
}

type hashOutcome struct {
	relPath  string
	id       hash.StatIdentity
	sum      [32]byte
	unstable bool
	err      error
}

// Run executes a read-only scan of profile.MediaRoot and persists results in db.
func Run(ctx context.Context, db *state.DB, profile config.ProfileConfig, opts Options) (Result, error) {
	if opts.Mode == "" {
		opts.Mode = ModeScan
	}
	if opts.Workers < 1 {
		opts.Workers = 1
	}
	if opts.BatchSize < 1 {
		opts.BatchSize = 32
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}

	res := Result{
		ScanID:    uuid.NewString(),
		ProfileID: profile.ProfileID,
		Mode:      opts.Mode,
		Status:    "PARTIAL",
	}

	startedAt := opts.Now().UTC()
	if err := db.StartScanRun(res.ScanID, profile.ProfileID, string(opts.Mode), startedAt); err != nil {
		return res, err
	}

	rootStartID, err := verifyRootIdentity(profile)
	if err != nil {
		iss := state.Issue{Path: ".", Code: "ROOT_ERROR", Severity: "ERROR", Detail: err.Error()}
		_ = db.RecordIssuesBatch(res.ScanID, []state.Issue{iss})
		_ = db.FinishScanRun(state.ScanRun{
			ScanID:     res.ScanID,
			Status:     "PARTIAL",
			IssueCount: 1,
			FinishedAt: opts.Now().UTC().Format(time.RFC3339),
		})
		res.IssueCount = 1
		res.HasError = true
		return res, nil
	}

	var cache map[string]state.CacheEntry
	if opts.Mode == ModeScan {
		cache, err = db.LoadHashCache(profile.ProfileID)
		if err != nil {
			return res, err
		}
	}

	var (
		mu             sync.Mutex
		cacheBuf       = make([]state.CacheEntry, 0, opts.BatchSize)
		stageBuf       = make([]state.Entry, 0, opts.BatchSize)
		issueBuf       = make([]state.Issue, 0, opts.BatchSize)
		recentPending  []hashJob
		hashQueue      []hashJob
		issueCount     int64
		hasError       bool
		reusedCount    int64
		hashedCount    int64
		hashedBytes    int64
		entryCount     int64
		persistErr     error
	)

	flushLocked := func() error {
		if len(cacheBuf) > 0 {
			if err := db.UpsertHashCacheBatch(profile.ProfileID, cacheBuf); err != nil {
				return err
			}
			cacheBuf = cacheBuf[:0]
		}
		if len(stageBuf) > 0 {
			if err := db.InsertStagingBatch(res.ScanID, stageBuf); err != nil {
				return err
			}
			stageBuf = stageBuf[:0]
		}
		if len(issueBuf) > 0 {
			if err := db.RecordIssuesBatch(res.ScanID, issueBuf); err != nil {
				return err
			}
			issueBuf = issueBuf[:0]
		}
		return nil
	}

	addIssue := func(path, code, severity, detail string) {
		mu.Lock()
		issueBuf = append(issueBuf, state.Issue{Path: path, Code: code, Severity: severity, Detail: detail})
		issueCount++
		if severity == "ERROR" {
			hasError = true
		}
		if len(issueBuf) >= opts.BatchSize && persistErr == nil {
			persistErr = flushLocked()
		}
		mu.Unlock()
	}

	addEntry := func(rel string, id hash.StatIdentity, sum [32]byte, fromHash bool) {
		mu.Lock()
		nowStr := opts.Now().UTC().Format(time.RFC3339)
		if fromHash {
			cacheBuf = append(cacheBuf, state.CacheEntry{
				Path:       rel,
				Size:       id.Size,
				MtimeNs:    id.MtimeNs,
				Dev:        id.Dev,
				Inode:      id.Inode,
				Hash:       sum,
				VerifiedAt: nowStr,
			})
			hashedCount++
			hashedBytes += id.Size
		} else {
			reusedCount++
		}
		stageBuf = append(stageBuf, state.Entry{
			Path:    rel,
			Size:    id.Size,
			MtimeNs: id.MtimeNs,
			Hash:    sum,
			ScanID:  res.ScanID,
		})
		entryCount++
		if (len(cacheBuf) >= opts.BatchSize || len(stageBuf) >= opts.BatchSize) && persistErr == nil {
			persistErr = flushLocked()
		}
		mu.Unlock()
	}

	walkErr := filepath.WalkDir(profile.MediaRoot, func(absPath string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if absPath == profile.MediaRoot {
			if walkErr != nil {
				addIssue(".", "READ_ERROR", "ERROR", walkErr.Error())
				return filepath.SkipDir
			}
			return nil
		}

		relOS, err := filepath.Rel(profile.MediaRoot, absPath)
		if err != nil {
			addIssue(absPath, "PATH_ERROR", "ERROR", err.Error())
			return nil
		}
		rel := filepath.ToSlash(relOS)

		if walkErr != nil {
			code := "READ_ERROR"
			if errors.Is(walkErr, fs.ErrPermission) {
				code = "PERMISSION_DENIED"
			}
			addIssue(rel, code, "ERROR", walkErr.Error())
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if pathutil.IsExcluded(rel, d.Name(), profile.ExcludePatterns) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if err := pathutil.ValidateRelativePath(rel); err != nil {
			addIssue(rel, "INVALID_PATH", "ERROR", err.Error())
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		// Record SMB compatibility warnings without excluding or rewriting the path.
		if reasons := pathutil.CheckSMBUnsafe(rel); len(reasons) > 0 {
			addIssue(rel, "SMB_UNSAFE_CHAR", "WARN", strings.Join(reasons, "; "))
		}

		typ := d.Type()
		if typ&fs.ModeSymlink != 0 {
			addIssue(rel, "SYMLINK_SKIPPED", "WARN", "symbolic link skipped")
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !typ.IsRegular() {
			addIssue(rel, "SPECIAL_FILE_SKIPPED", "WARN", "non-regular file skipped")
			return nil
		}

		fi, err := os.Lstat(absPath)
		if err != nil {
			code := "READ_ERROR"
			if errors.Is(err, fs.ErrPermission) {
				code = "PERMISSION_DENIED"
			}
			addIssue(rel, code, "ERROR", err.Error())
			return nil
		}
		if !fi.Mode().IsRegular() {
			addIssue(rel, "SPECIAL_FILE_SKIPPED", "WARN", "file changed to non-regular during scan")
			return nil
		}
		id, err := hash.IdentityFromFileInfo(fi)
		if err != nil {
			addIssue(rel, "STAT_ERROR", "ERROR", err.Error())
			return nil
		}

		if opts.Mode == ModeScan {
			if cached, ok := cache[rel]; ok &&
				cached.Size == id.Size &&
				cached.MtimeNs == id.MtimeNs &&
				cached.Dev == id.Dev &&
				cached.Inode == id.Inode {
				addEntry(rel, id, cached.Hash, false)
				return nil
			}
		}

		job := hashJob{relPath: rel, absPath: absPath, preID: id}
		if opts.StabilityWait > 0 && opts.Now().Sub(fi.ModTime()) < opts.StabilityWait {
			recentPending = append(recentPending, job)
			return nil
		}
		hashQueue = append(hashQueue, job)
		return nil
	})

	// Wait once for newly modified files and re-stat before hashing.
	if walkErr == nil && ctx.Err() == nil && len(recentPending) > 0 {
		var latestMod int64
		for _, job := range recentPending {
			if job.preID.MtimeNs > latestMod {
				latestMod = job.preID.MtimeNs
			}
		}
		remaining := opts.StabilityWait - opts.Now().Sub(time.Unix(0, latestMod))
		if remaining > 0 {
			timer := time.NewTimer(remaining)
			select {
			case <-ctx.Done():
				timer.Stop()
			case <-timer.C:
			}
		}
		if ctx.Err() == nil {
			for _, job := range recentPending {
				fi, err := os.Lstat(job.absPath)
				if err != nil {
					addIssue(job.relPath, "UNSTABLE", "ERROR", "file vanished or unreadable during stability wait")
					continue
				}
				curID, err := hash.IdentityFromFileInfo(fi)
				if err != nil || curID != job.preID {
					addIssue(job.relPath, "UNSTABLE", "ERROR", "file changed during stability wait")
					continue
				}
				hashQueue = append(hashQueue, job)
			}
		}
	}

	// Process hashing queue with bounded worker pool.
	if ctx.Err() == nil && len(hashQueue) > 0 {
		jobsCh := make(chan hashJob, len(hashQueue))
		resultsCh := make(chan hashOutcome, opts.Workers*2)
		var wg sync.WaitGroup

		for w := 0; w < opts.Workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for job := range jobsCh {
					if ctx.Err() != nil {
						return
					}
					sum, id, unstable, err := hash.HashFileVerified(job.absPath)
					resultsCh <- hashOutcome{
						relPath:  job.relPath,
						id:       id,
						sum:      sum,
						unstable: unstable,
						err:      err,
					}
				}
			}()
		}

		for _, job := range hashQueue {
			jobsCh <- job
		}
		close(jobsCh)

		go func() {
			wg.Wait()
			close(resultsCh)
		}()

		hashStart := opts.Now()
		prefix := opts.LogPrefix
		if prefix == "" {
			prefix = fmt.Sprintf("[%s/%s]", profile.Side, profile.Name)
		}
		var tickCh <-chan time.Time
		if opts.Logger != nil && opts.ProgressInterval > 0 {
			ticker := time.NewTicker(opts.ProgressInterval)
			defer ticker.Stop()
			tickCh = ticker.C
		}

		handleOutcome := func(out hashOutcome) {
			if out.err != nil {
				code := "READ_ERROR"
				if errors.Is(out.err, fs.ErrPermission) {
					code = "PERMISSION_DENIED"
				}
				addIssue(out.relPath, code, "ERROR", out.err.Error())
				return
			}
			if out.unstable {
				addIssue(out.relPath, "UNSTABLE", "ERROR", "file changed while hashing")
				return
			}
			addEntry(out.relPath, out.id, out.sum, true)
		}

		for {
			select {
			case out, ok := <-resultsCh:
				if !ok {
					goto hashDone
				}
				handleOutcome(out)
			case <-tickCh:
				mu.Lock()
				hc, rc, hb := hashedCount, reusedCount, hashedBytes
				mu.Unlock()
				elapsed := opts.Now().Sub(hashStart).Seconds()
				var mbps float64
				if elapsed > 0 {
					mbps = float64(hb) / 1e6 / elapsed
				}
				opts.Logger.Printf("%s progress: hashed=%d reused=%d read=%.2f GB (%.1f MB/s)",
					prefix, hc, rc, float64(hb)/1e9, mbps)
			}
		}
	hashDone:
	}

	// Re-verify root identity before promoting.
	if ctx.Err() == nil {
		if rootEndID, err := verifyRootIdentity(profile); err != nil {
			addIssue(".", "ROOT_ERROR", "ERROR", err.Error())
		} else if rootEndID != rootStartID {
			addIssue(".", "ROOT_CHANGED", "ERROR", "mediaRoot device or inode changed during scan")
		}
	}

	mu.Lock()
	if persistErr == nil {
		persistErr = flushLocked()
	}
	res.EntryCount = entryCount
	res.HashedCount = hashedCount
	res.ReusedCount = reusedCount
	res.IssueCount = issueCount
	res.HasError = hasError
	mu.Unlock()

	if persistErr != nil {
		_ = db.FinishScanRun(state.ScanRun{
			ScanID:      res.ScanID,
			Status:      "FAILED",
			EntryCount:  res.EntryCount,
			HashedCount: res.HashedCount,
			ReusedCount: res.ReusedCount,
			IssueCount:  res.IssueCount,
			FinishedAt:  opts.Now().UTC().Format(time.RFC3339),
		})
		res.Status = "FAILED"
		return res, persistErr
	}

	finishedAt := opts.Now().UTC().Format(time.RFC3339)
	switch {
	case ctx.Err() != nil:
		res.Status = "INTERRUPTED"
		_ = db.CleanupStaging(res.ScanID)
	case res.HasError:
		res.Status = "PARTIAL"
		_ = db.CleanupStaging(res.ScanID)
	default:
		if err := db.PromoteStagingToCurrent(profile.ProfileID, res.ScanID); err != nil {
			res.Status = "FAILED"
			return res, err
		}
		res.Status = "COMPLETE"
	}

	if err := db.FinishScanRun(state.ScanRun{
		ScanID:      res.ScanID,
		Status:      res.Status,
		EntryCount:  res.EntryCount,
		HashedCount: res.HashedCount,
		ReusedCount: res.ReusedCount,
		IssueCount:  res.IssueCount,
		FinishedAt:  finishedAt,
	}); err != nil {
		return res, err
	}

	return res, nil
}

type rootMarker struct {
	RootID string `json:"rootId"`
}

func verifyRootIdentity(profile config.ProfileConfig) (hash.StatIdentity, error) {
	fi, err := os.Stat(profile.MediaRoot)
	if err != nil {
		return hash.StatIdentity{}, err
	}
	if !fi.IsDir() {
		return hash.StatIdentity{}, errors.New("mediaRoot is not a directory")
	}
	id, err := hash.IdentityFromFileInfo(fi)
	if err != nil {
		return hash.StatIdentity{}, err
	}
	markerPath := filepath.Join(profile.MediaRoot, ".mediasync-root")
	raw, err := os.ReadFile(markerPath)
	if err == nil {
		trimmed := strings.TrimSpace(string(raw))
		var m rootMarker
		if jsonErr := json.Unmarshal([]byte(trimmed), &m); jsonErr == nil && m.RootID != "" {
			if m.RootID != profile.RootID {
				return id, errors.New("mediaRoot .mediasync-root rootId mismatch")
			}
		} else if trimmed != profile.RootID {
			return id, errors.New("mediaRoot .mediasync-root content mismatch")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return id, err
	}
	return id, nil
}
