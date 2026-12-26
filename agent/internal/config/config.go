package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
	"gopkg.in/yaml.v3"

	"github.com/thristram/thristram-media-sync/agent/internal/hash"
)

// DefaultRuleBytes is the canonical 2-byte rule representation when RuleFile is empty.
var DefaultRuleBytes = []byte("{}")

// Config represents the top-level YAML configuration for mediasync-agent.
type Config struct {
	DeviceID             string          `yaml:"deviceId"`
	StateDir             string          `yaml:"stateDir"`
	ExportDir            string          `yaml:"exportDir"`
	Workers              int             `yaml:"workers"`
	StabilityWaitSeconds int             `yaml:"stabilityWaitSeconds"`
	ScheduleCron         string          `yaml:"scheduleCron"`
	KeepExports          int             `yaml:"keepExports"`
	Profiles             []ProfileConfig `yaml:"profiles"`
}

// ProfileConfig represents a single media library profile monitored by the agent.
type ProfileConfig struct {
	ProfileID       string   `yaml:"profileId"`
	Name            string   `yaml:"name"`
	Side            string   `yaml:"side"`
	RootID          string   `yaml:"rootId"`
	MediaRoot       string   `yaml:"mediaRoot"`
	Epoch           int64    `yaml:"epoch"`
	RuleFile        string   `yaml:"ruleFile"`
	ExcludePatterns []string `yaml:"excludePatterns"`
	CloudPolicy     string   `yaml:"cloudPolicy"`
}

// Load reads, applies defaults to, and validates a YAML config file.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	return Parse(raw)
}

// Parse decodes YAML bytes, applies defaults, and validates all fields.
func Parse(raw []byte) (*Config, error) {
	var cfg Config
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse config yaml: %w", err)
	}
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) applyDefaults() {
	if c.Workers == 0 {
		c.Workers = 1
	}
	if c.StabilityWaitSeconds == 0 {
		// Distinguish omitted vs explicit negative; negative stays negative for validation.
		c.StabilityWaitSeconds = 10
	}
	if c.KeepExports == 0 {
		c.KeepExports = 3
	}
	for i := range c.Profiles {
		if c.Profiles[i].CloudPolicy == "" {
			c.Profiles[i].CloudPolicy = "localOnly"
		}
		if c.Profiles[i].Epoch == 0 {
			c.Profiles[i].Epoch = 1
		}
	}
}

// Validate checks all configuration constraints. Any error maps to CLI exit code 2.
func (c *Config) Validate() error {
	if _, err := uuid.Parse(c.DeviceID); err != nil {
		return fmt.Errorf("deviceId must be a valid UUID: %w", err)
	}
	if strings.TrimSpace(c.StateDir) == "" {
		return fmt.Errorf("stateDir is required")
	}
	if strings.TrimSpace(c.ExportDir) == "" {
		return fmt.Errorf("exportDir is required")
	}
	if c.Workers < 1 || c.Workers > 8 {
		return fmt.Errorf("workers must be between 1 and 8, got %d", c.Workers)
	}
	if c.StabilityWaitSeconds < 0 {
		return fmt.Errorf("stabilityWaitSeconds must be >= 0, got %d", c.StabilityWaitSeconds)
	}
	if c.KeepExports < 1 {
		return fmt.Errorf("keepExports must be >= 1, got %d", c.KeepExports)
	}
	if strings.TrimSpace(c.ScheduleCron) != "" {
		if _, err := cron.ParseStandard(c.ScheduleCron); err != nil {
			return fmt.Errorf("invalid scheduleCron %q: %w", c.ScheduleCron, err)
		}
	}
	if len(c.Profiles) == 0 {
		return fmt.Errorf("at least one profile is required")
	}

	stateClean, err := cleanAbs(c.StateDir)
	if err != nil {
		return fmt.Errorf("invalid stateDir: %w", err)
	}
	exportClean, err := cleanAbs(c.ExportDir)
	if err != nil {
		return fmt.Errorf("invalid exportDir: %w", err)
	}

	seenProfiles := make(map[string]struct{}, len(c.Profiles))
	mediaRoots := make([]string, 0, len(c.Profiles))

	for i := range c.Profiles {
		p := &c.Profiles[i]
		if _, err := uuid.Parse(p.ProfileID); err != nil {
			return fmt.Errorf("profiles[%d].profileId must be a valid UUID: %w", i, err)
		}
		if _, dup := seenProfiles[p.ProfileID]; dup {
			return fmt.Errorf("duplicate profileId %q", p.ProfileID)
		}
		seenProfiles[p.ProfileID] = struct{}{}

		if strings.TrimSpace(p.Name) == "" {
			return fmt.Errorf("profiles[%d].name is required", i)
		}
		if p.Side != "SEA" && p.Side != "ATL" {
			return fmt.Errorf("profiles[%d].side must be SEA or ATL, got %q", i, p.Side)
		}
		if _, err := uuid.Parse(p.RootID); err != nil {
			return fmt.Errorf("profiles[%d].rootId must be a valid UUID: %w", i, err)
		}
		if strings.TrimSpace(p.MediaRoot) == "" {
			return fmt.Errorf("profiles[%d].mediaRoot is required", i)
		}
		if p.Epoch < 1 {
			return fmt.Errorf("profiles[%d].epoch must be >= 1, got %d", i, p.Epoch)
		}
		if p.CloudPolicy != "localOnly" && p.CloudPolicy != "snapshot" {
			return fmt.Errorf("profiles[%d].cloudPolicy must be localOnly or snapshot, got %q", i, p.CloudPolicy)
		}

		rootClean, err := cleanAbs(p.MediaRoot)
		if err != nil {
			return fmt.Errorf("profiles[%d].mediaRoot invalid: %w", i, err)
		}

		for j, existing := range mediaRoots {
			if pathsOverlap(rootClean, existing) {
				return fmt.Errorf("profiles[%d].mediaRoot %q overlaps with profiles[%d].mediaRoot %q", i, rootClean, j, existing)
			}
		}
		if pathsOverlap(stateClean, rootClean) {
			return fmt.Errorf("stateDir %q overlaps with profiles[%d].mediaRoot %q", stateClean, i, rootClean)
		}
		if pathsOverlap(exportClean, rootClean) {
			return fmt.Errorf("exportDir %q overlaps with profiles[%d].mediaRoot %q", exportClean, i, rootClean)
		}
		mediaRoots = append(mediaRoots, rootClean)
	}

	return nil
}

// RuleHash returns the BLAKE3-256 hex digest of the raw rule file bytes,
// or of "{}" when RuleFile is empty.
func RuleHash(p ProfileConfig) (string, error) {
	if strings.TrimSpace(p.RuleFile) == "" {
		return hash.BLAKE3Hex(DefaultRuleBytes), nil
	}
	b, err := os.ReadFile(p.RuleFile)
	if err != nil {
		return "", fmt.Errorf("read ruleFile %q: %w", p.RuleFile, err)
	}
	return hash.BLAKE3Hex(b), nil
}

func cleanAbs(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}

func pathsOverlap(a, b string) bool {
	if a == b {
		return true
	}
	return isSubPath(a, b) || isSubPath(b, a)
}

func isSubPath(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
