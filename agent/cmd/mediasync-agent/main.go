package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/thristram/thristram-media-sync/agent/internal/config"
	"github.com/thristram/thristram-media-sync/agent/internal/exporter"
	"github.com/thristram/thristram-media-sync/agent/internal/scanner"
	"github.com/thristram/thristram-media-sync/agent/internal/state"
	"github.com/thristram/thristram-media-sync/agent/internal/watcher"
)

const (
	exitOK      = 0
	exitConfig  = 2
	exitPartial = 3
	exitIO      = 4
	// exitCloudRetry = 5 (reserved for Phase 3 cloud snapshot upload retries)
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		printUsage()
		return exitConfig
	}

	sub := args[0]
	subArgs := args[1:]

	switch sub {
	case "scan":
		return cmdScan(subArgs, scanner.ModeScan)
	case "verify":
		return cmdScan(subArgs, scanner.ModeVerify)
	case "export":
		return cmdExport(subArgs)
	case "watch":
		return cmdWatch(subArgs)
	case "status":
		return cmdStatus(subArgs)
	case "-h", "--help", "help":
		printUsage()
		return exitOK
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n\n", sub)
		printUsage()
		return exitConfig
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `Usage: mediasync-agent <command> [flags]

Commands:
  scan    Incremental BLAKE3 scan and export snapshot on COMPLETE
  verify  Full scan bypassing hash cache and export snapshot on COMPLETE
  export  Re-export snapshot from the latest COMPLETE scan
  watch   Run initial scan, watch filesystem changes, and run cron reconciles
  status  Show profile scan status and SMB unsafe character warnings

Flags:
  --config <path>   Path to config YAML (default: /config/config.yaml)
  --profile <id>    Filter to a single profileId (scan/verify/export/status)
  --json            Output status as JSON (status only)

Exit codes:
  0  Success
  2  Configuration or CLI error
  3  Partial scan (incomplete or unstable files; prior snapshot preserved)
  4  I/O or database error`)
}

func loadConfigAndDB(configPath string, markStale bool) (*config.Config, *state.DB, int) {
	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		return nil, nil, exitConfig
	}
	db, err := state.Open(cfg.StateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "state db error: %v\n", err)
		return nil, nil, exitIO
	}
	if markStale {
		if err := db.MarkStaleRunningInterrupted(); err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not mark stale runs: %v\n", err)
		}
	}
	return cfg, db, exitOK
}

func loadConfigAndReadOnlyDB(configPath string) (*config.Config, *state.DB, int) {
	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		return nil, nil, exitConfig
	}
	db, err := state.OpenReadOnly(cfg.StateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "state db error: %v\n", err)
		return nil, nil, exitIO
	}
	return cfg, db, exitOK
}

func selectProfiles(cfg *config.Config, profileID string) ([]config.ProfileConfig, error) {
	if strings.TrimSpace(profileID) == "" {
		return cfg.Profiles, nil
	}
	for _, p := range cfg.Profiles {
		if p.ProfileID == profileID {
			return []config.ProfileConfig{p}, nil
		}
	}
	return nil, fmt.Errorf("profileId %q not found in config", profileID)
}

func cmdScan(args []string, mode scanner.Mode) int {
	fs := flag.NewFlagSet(string(mode), flag.ContinueOnError)
	configPath := fs.String("config", "/config/config.yaml", "path to config yaml")
	profileID := fs.String("profile", "", "optional profileId filter")
	if err := fs.Parse(args); err != nil {
		return exitConfig
	}

	cfg, db, code := loadConfigAndDB(*configPath, true)
	if code != exitOK {
		return code
	}
	defer db.Close()

	profiles, err := selectProfiles(cfg, *profileID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		return exitConfig
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	logger := log.New(os.Stdout, "", log.LstdFlags)
	exitCode := exitOK
	for _, p := range profiles {
		c := scanAndExportOne(ctx, db, cfg, p, mode, logger)
		if c > exitCode {
			exitCode = c
		}
		if ctx.Err() != nil {
			break
		}
	}
	return exitCode
}

func scanAndExportOne(ctx context.Context, db *state.DB, cfg *config.Config, p config.ProfileConfig, mode scanner.Mode, logger *log.Logger) int {
	start := time.Now()
	logger.Printf("[%s/%s] starting %s scan on %s", p.Side, p.Name, mode, p.MediaRoot)
	res, err := scanner.Run(ctx, db, p, scanner.Options{
		Mode:             mode,
		Workers:          cfg.Workers,
		StabilityWait:    time.Duration(cfg.StabilityWaitSeconds) * time.Second,
		ProgressInterval: 30 * time.Second,
		Logger:           logger,
		LogPrefix:        fmt.Sprintf("[%s/%s]", p.Side, p.Name),
	})
	if err != nil {
		logger.Printf("[%s/%s] scan error: %v", p.Side, p.Name, err)
		return exitIO
	}
	logger.Printf("[%s/%s] scan %s in %s: entries=%d hashed=%d reused=%d issues=%d",
		p.Side, p.Name, res.Status, time.Since(start).Round(time.Millisecond),
		res.EntryCount, res.HashedCount, res.ReusedCount, res.IssueCount)

	if res.Status == "COMPLETE" {
		expRes, err := exporter.ExportSnapshotWithOptions(db, cfg.ExportDir, p, cfg.KeepExports, exporter.ExportOptions{})
		if err != nil {
			logger.Printf("[%s/%s] export error: %v", p.Side, p.Name, err)
			return exitIO
		}
		ptr := expRes.Pointer
		if expRes.ReusedSnapshot {
			logger.Printf("[%s/%s] snapshot unchanged (%s); refreshed latest.json observedAt=%s",
				p.Side, p.Name, ptr.ScanID, ptr.ObservedAt)
		} else {
			logger.Printf("[%s/%s] exported snapshot %s (entries=%d raw=%dB zst=%dB blake3=%s)",
				p.Side, p.Name, ptr.ScanID, ptr.EntryCount, ptr.RawBytes, ptr.CompressedBytes, ptr.CompressedHash[:12])
		}
		return exitOK
	}
	if res.Status == "PARTIAL" || res.Status == "INTERRUPTED" {
		logger.Printf("[%s/%s] prior complete snapshot preserved", p.Side, p.Name)
		return exitPartial
	}
	return exitIO
}

func cmdExport(args []string) int {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	configPath := fs.String("config", "/config/config.yaml", "path to config yaml")
	profileID := fs.String("profile", "", "optional profileId filter")
	force := fs.Bool("force", false, "force rebuilding .db.zst even when entries are unchanged")
	if err := fs.Parse(args); err != nil {
		return exitConfig
	}

	cfg, db, code := loadConfigAndReadOnlyDB(*configPath)
	if code != exitOK {
		return code
	}
	defer db.Close()

	profiles, err := selectProfiles(cfg, *profileID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		return exitConfig
	}

	logger := log.New(os.Stdout, "", log.LstdFlags)
	for _, p := range profiles {
		expRes, err := exporter.ExportSnapshotWithOptions(db, cfg.ExportDir, p, cfg.KeepExports, exporter.ExportOptions{ForceRebuild: *force})
		if err != nil {
			logger.Printf("[%s/%s] export failed: %v", p.Side, p.Name, err)
			return exitIO
		}
		ptr := expRes.Pointer
		if expRes.ReusedSnapshot {
			logger.Printf("[%s/%s] snapshot unchanged (%s); refreshed latest.json observedAt=%s",
				p.Side, p.Name, ptr.ScanID, ptr.ObservedAt)
		} else {
			logger.Printf("[%s/%s] exported snapshot %s (entries=%d raw=%dB zst=%dB)",
				p.Side, p.Name, ptr.ScanID, ptr.EntryCount, ptr.RawBytes, ptr.CompressedBytes)
		}
	}
	return exitOK
}

func cmdWatch(args []string) int {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	configPath := fs.String("config", "/config/config.yaml", "path to config yaml")
	if err := fs.Parse(args); err != nil {
		return exitConfig
	}

	cfg, db, code := loadConfigAndDB(*configPath, true)
	if code != exitOK {
		return code
	}
	defer db.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	logger := log.New(os.Stdout, "", log.LstdFlags)
	logger.Printf("mediasync-agent watch started (device=%s profiles=%d workers=%d cron=%q)",
		cfg.DeviceID, len(cfg.Profiles), cfg.Workers, cfg.ScheduleCron)

	// Initial incremental scan on startup.
	for _, p := range cfg.Profiles {
		if ctx.Err() != nil {
			return exitOK
		}
		_ = scanAndExportOne(ctx, db, cfg, p, scanner.ModeScan, logger)
	}

	w := watcher.New(cfg, 5*time.Second, func(wctx context.Context, p config.ProfileConfig) {
		_ = scanAndExportOne(wctx, db, cfg, p, scanner.ModeScan, logger)
	}, logger)
	if err := w.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		logger.Printf("watcher error: %v", err)
		return exitIO
	}
	logger.Printf("mediasync-agent stopped cleanly")
	return exitOK
}

type statusOutput struct {
	DeviceID string                 `json:"deviceId"`
	Profiles []profileStatusPayload `json:"profiles"`
}

type profileStatusPayload struct {
	ProfileID        string                  `json:"profileId"`
	Name             string                  `json:"name"`
	Side             string                  `json:"side"`
	RootID           string                  `json:"rootId"`
	CloudPolicy      string                  `json:"cloudPolicy"`
	LatestExport     *exporter.LatestPointer `json:"latestExport,omitempty"`
	State            state.ProfileStatus     `json:"state"`
}

func cmdStatus(args []string) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	configPath := fs.String("config", "/config/config.yaml", "path to config yaml")
	profileID := fs.String("profile", "", "optional profileId filter")
	asJSON := fs.Bool("json", false, "output as JSON")
	if err := fs.Parse(args); err != nil {
		return exitConfig
	}

	cfg, db, code := loadConfigAndReadOnlyDB(*configPath)
	if code != exitOK {
		return code
	}
	defer db.Close()

	profiles, err := selectProfiles(cfg, *profileID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		return exitConfig
	}

	out := statusOutput{DeviceID: cfg.DeviceID}
	for _, p := range profiles {
		st, err := db.QueryProfileStatus(p.ProfileID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "status error for %s: %v\n", p.ProfileID, err)
			return exitIO
		}
		ptr, _ := exporter.ReadLatest(cfg.ExportDir, p.ProfileID)
		out.Profiles = append(out.Profiles, profileStatusPayload{
			ProfileID:    p.ProfileID,
			Name:         p.Name,
			Side:         p.Side,
			RootID:       p.RootID,
			CloudPolicy:  p.CloudPolicy,
			LatestExport: ptr,
			State:        st,
		})
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			fmt.Fprintf(os.Stderr, "encode json error: %v\n", err)
			return exitIO
		}
		return exitOK
	}

	fmt.Printf("Device: %s\n", out.DeviceID)
	for _, p := range out.Profiles {
		fmt.Printf("\n[%s/%s] profileId=%s rootId=%s cloud=%s\n", p.Side, p.Name, p.ProfileID, p.RootID, p.CloudPolicy)
		fmt.Printf("  Entries: %d  TotalBytes: %d\n", p.State.EntryCount, p.State.TotalBytes)
		if p.State.LastCompleteScan != nil {
			fmt.Printf("  LastCompleteScan: %s (%s, hashed=%d, reused=%d)\n",
				p.State.LastCompleteScan.FinishedAt, p.State.LastCompleteScan.ScanID,
				p.State.LastCompleteScan.HashedCount, p.State.LastCompleteScan.ReusedCount)
		} else {
			fmt.Printf("  LastCompleteScan: (none)\n")
		}
		if p.State.LatestScan != nil && (p.State.LastCompleteScan == nil || p.State.LatestScan.ScanID != p.State.LastCompleteScan.ScanID) {
			fmt.Printf("  LatestScan: %s status=%s issues=%d\n",
				p.State.LatestScan.ScanID, p.State.LatestScan.Status, p.State.LatestScan.IssueCount)
		}
		if p.State.LatestScan != nil && p.State.LatestScan.Status == "RUNNING" {
			fmt.Printf("  InProgress (cached): %d files (%.2f GB)\n",
				p.State.CachedCount, float64(p.State.CachedBytes)/1e9)
		}
		if p.LatestExport != nil {
			fmt.Printf("  LatestExport: %s.db.zst (zst=%dB, blake3=%s)\n",
				p.LatestExport.ScanID, p.LatestExport.CompressedBytes, p.LatestExport.CompressedHash[:12])
		} else {
			fmt.Printf("  LatestExport: (none)\n")
		}
		if p.State.SMBWarnCount > 0 {
			fmt.Printf("  SMB Warnings: %d\n", p.State.SMBWarnCount)
			for _, w := range p.State.SMBWarnSamples {
				fmt.Printf("    - [WARN] %s (%s)\n", w.Path, w.Detail)
			}
		}
		if len(p.State.RecentErrors) > 0 {
			fmt.Printf("  Recent Errors: %d\n", len(p.State.RecentErrors))
			for _, e := range p.State.RecentErrors {
				fmt.Printf("    - [ERROR:%s] %s (%s)\n", e.Code, e.Path, e.Detail)
			}
		}
	}
	return exitOK
}
