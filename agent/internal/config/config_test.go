package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func validYAML(stateDir, exportDir, mediaRoot string) string {
	return `
deviceId: "11111111-1111-4111-8111-000000000001"
stateDir: "` + stateDir + `"
exportDir: "` + exportDir + `"
profiles:
  - profileId: "22222222-2222-4222-8222-000000000001"
    name: "Anime"
    side: "SEA"
    rootId: "33333333-3333-4333-8333-000000000001"
    mediaRoot: "` + mediaRoot + `"
`
}

func TestParseDefaultsAndRuleHash(t *testing.T) {
	tmp := t.TempDir()
	cfg, err := Parse([]byte(validYAML(
		filepath.Join(tmp, "state"),
		filepath.Join(tmp, "export"),
		filepath.Join(tmp, "media"),
	)))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if cfg.Workers != 1 || cfg.StabilityWaitSeconds != 10 || cfg.KeepExports != 3 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.Profiles[0].CloudPolicy != "localOnly" || cfg.Profiles[0].Epoch != 1 {
		t.Fatalf("unexpected profile defaults: %+v", cfg.Profiles[0])
	}
	gotHash, err := RuleHash(cfg.Profiles[0])
	if err != nil {
		t.Fatalf("RuleHash failed: %v", err)
	}
	const wantDefault = "6e46dd10defc9b56c29a6ec56b508c21f54c08192194e4df25bf36f0c9c3c279"
	if gotHash != wantDefault {
		t.Fatalf("RuleHash mismatch: got %s want %s", gotHash, wantDefault)
	}

	rulePath := filepath.Join(tmp, "rule.json")
	if err := os.WriteFile(rulePath, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.Profiles[0].RuleFile = rulePath
	gotCustom, err := RuleHash(cfg.Profiles[0])
	if err != nil {
		t.Fatalf("RuleHash custom failed: %v", err)
	}
	const wantABC = "6437b3ac38465133ffb63b75273a8db548c558465d79db03fd359c6cd5bd9d85"
	if gotCustom != wantABC {
		t.Fatalf("RuleHash custom mismatch: got %s want %s", gotCustom, wantABC)
	}
}

func TestValidateRejectsOverlapsAndInvalidFields(t *testing.T) {
	tmp := t.TempDir()
	media := filepath.Join(tmp, "media")
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "state inside media",
			yaml: validYAML(filepath.Join(media, "state"), filepath.Join(tmp, "export"), media),
			want: "overlaps",
		},
		{
			name: "export inside media",
			yaml: validYAML(filepath.Join(tmp, "state"), filepath.Join(media, "export"), media),
			want: "overlaps",
		},
		{
			name: "overlapping media roots",
			yaml: `
deviceId: "11111111-1111-4111-8111-000000000001"
stateDir: "` + filepath.Join(tmp, "state") + `"
exportDir: "` + filepath.Join(tmp, "export") + `"
profiles:
  - profileId: "22222222-2222-4222-8222-000000000001"
    name: "A"
    side: "SEA"
    rootId: "33333333-3333-4333-8333-000000000001"
    mediaRoot: "` + media + `"
  - profileId: "22222222-2222-4222-8222-000000000002"
    name: "B"
    side: "SEA"
    rootId: "33333333-3333-4333-8333-000000000002"
    mediaRoot: "` + filepath.Join(media, "sub") + `"
`,
			want: "overlaps",
		},
		{
			name: "invalid side",
			yaml: strings.Replace(validYAML(filepath.Join(tmp, "state"), filepath.Join(tmp, "export"), media), `"SEA"`, `"NYC"`, 1),
			want: "side",
		},
		{
			name: "invalid cron",
			yaml: validYAML(filepath.Join(tmp, "state"), filepath.Join(tmp, "export"), media) + "scheduleCron: \"not-a-cron\"\n",
			want: "scheduleCron",
		},
		{
			name: "invalid workers",
			yaml: validYAML(filepath.Join(tmp, "state"), filepath.Join(tmp, "export"), media) + "workers: 16\n",
			want: "workers",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %q", tc.want, err.Error())
			}
		})
	}
}
