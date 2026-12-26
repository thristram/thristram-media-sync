package pathutil

import (
	"strings"
	"testing"
)

func TestValidateRelativePath(t *testing.T) {
	positives := []string{
		"TV版/咒术回战/咒术回战 S1/咒术回战 （2024） S01E01.mkv",
		"K: Return of Kings/E01.mkv",
		"K: Return of Kings/ep?.mkv",
		"a",
	}
	for _, p := range positives {
		if err := ValidateRelativePath(p); err != nil {
			t.Errorf("expected valid path %q, got err: %v", p, err)
		}
	}

	negatives := []string{
		"",
		"/abs/a.mkv",
		"../a.mkv",
		"a/../b.mkv",
		"./a.mkv",
		"a/./b.mkv",
		"a//b.mkv",
		`a\b.mkv`,
		"a/b/",
		"a\x00b",
		"a\nb",
		strings.Repeat("a", MaxRelativePathLength+1),
	}
	for _, p := range negatives {
		if err := ValidateRelativePath(p); err == nil {
			t.Errorf("expected invalid path %q to be rejected", p)
		}
	}
}

func TestIsExcluded(t *testing.T) {
	excluded := []struct{ rel, base string }{
		{".DS_Store", ".DS_Store"},
		{"TV/.DS_Store", ".DS_Store"},
		{"._E01.mkv", "._E01.mkv"},
		{"TV/E01.mkv.part", "E01.mkv.part"},
		{"TV/E01.tmp", "E01.tmp"},
		{"TV/E01.aria2", "E01.aria2"},
		{".mediasync-trash/abc/E01.mkv", "E01.mkv"},
		{"@eaDir/E01.mkv", "E01.mkv"},
		{"#recycle/old.mkv", "old.mkv"},
		{"TV/Thumbs.db", "Thumbs.db"},
		{"TV/E01.!qB", "E01.!qB"},
		{"TV/E01.crdownload", "E01.crdownload"},
	}
	for _, tc := range excluded {
		if !IsExcluded(tc.rel, tc.base, nil) {
			t.Errorf("expected excluded: rel=%q base=%q", tc.rel, tc.base)
		}
	}
	if IsExcluded("TV/E01.mkv", "E01.mkv", nil) {
		t.Error("expected TV/E01.mkv not excluded")
	}
	if !IsExcluded("TV/Sample/clip.mkv", "clip.mkv", []string{"Sample"}) {
		t.Error("expected custom pattern 'Sample' to exclude TV/Sample/clip.mkv")
	}
	if !IsExcluded("TV/foo.nfo", "foo.nfo", []string{"*.nfo"}) {
		t.Error("expected custom pattern '*.nfo' to exclude TV/foo.nfo")
	}
}

func TestCheckSMBUnsafe(t *testing.T) {
	if got := CheckSMBUnsafe("TV版/咒术回战/E01.mkv"); len(got) != 0 {
		t.Errorf("expected safe path, got reasons: %v", got)
	}
	reasons := CheckSMBUnsafe("K: Return of Kings/ep?.mkv")
	if len(reasons) != 2 {
		t.Errorf("expected 2 reasons (: and ?), got %v", reasons)
	}
	if got := CheckSMBUnsafe("Trailing /File."); len(got) != 2 {
		t.Errorf("expected 2 reasons (trailing space and trailing dot), got %v", got)
	}
}
