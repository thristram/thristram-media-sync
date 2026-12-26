package pathutil

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"
)

const MaxRelativePathLength = 4096

var defaultExcludedExact = map[string]struct{}{
	".mediasync":       {},
	".mediasync-trash": {},
	".mediasync-stage": {},
	".mediasync-root":  {},
	"@eaDir":           {},
	"#recycle":         {},
	".DS_Store":        {},
	"Thumbs.db":        {},
}

var defaultExcludedGlobs = []string{
	"._*",
	"*.part",
	"*.tmp",
	"*.aria2",
	"*.!qB",
	"*.crdownload",
}

// ValidateRelativePath enforces security invariants for slash-separated relative paths.
// It intentionally does NOT reject drive-letter-like prefixes (e.g. "K: Return of Kings/E01.mkv");
// SMB compatibility issues are reported separately via CheckSMBUnsafe.
func ValidateRelativePath(rel string) error {
	if rel == "" {
		return errors.New("relative path is empty")
	}
	if !utf8.ValidString(rel) {
		return errors.New("relative path is not valid UTF-8")
	}
	if len(rel) > MaxRelativePathLength || utf8.RuneCountInString(rel) > MaxRelativePathLength {
		return fmt.Errorf("relative path exceeds max length %d", MaxRelativePathLength)
	}
	if strings.HasPrefix(rel, "/") {
		return errors.New("relative path must not start with '/'")
	}
	if strings.HasSuffix(rel, "/") {
		return errors.New("relative path must not end with '/'")
	}
	if strings.ContainsRune(rel, '\\') {
		return errors.New("relative path must not contain backslash")
	}
	for _, r := range rel {
		if r < 0x20 || r == 0x7F {
			return fmt.Errorf("relative path contains control character 0x%02x", r)
		}
	}
	segs := strings.Split(rel, "/")
	for _, seg := range segs {
		if seg == "" {
			return errors.New("relative path contains empty segment")
		}
		if seg == "." || seg == ".." {
			return fmt.Errorf("relative path contains forbidden segment %q", seg)
		}
	}
	return nil
}

// IsExcluded returns true when any segment or full relative path matches built-in
// or user-configured exclusion rules.
func IsExcluded(relPath string, baseName string, extraPatterns []string) bool {
	if _, ok := defaultExcludedExact[baseName]; ok {
		return true
	}
	for _, g := range defaultExcludedGlobs {
		if matched, _ := path.Match(g, baseName); matched {
			return true
		}
	}
	// Also check ancestor segments in case a caller passes a nested relative path.
	if relPath != "" && strings.Contains(relPath, "/") {
		for _, seg := range strings.Split(relPath, "/") {
			if _, ok := defaultExcludedExact[seg]; ok {
				return true
			}
			for _, g := range defaultExcludedGlobs {
				if matched, _ := path.Match(g, seg); matched {
					return true
				}
			}
		}
	}
	for _, pat := range extraPatterns {
		if pat == "" {
			continue
		}
		if matched, _ := path.Match(pat, baseName); matched {
			return true
		}
		if relPath != "" {
			if matched, _ := path.Match(pat, relPath); matched {
				return true
			}
			if strings.Contains(relPath, "/") {
				for _, seg := range strings.Split(relPath, "/") {
					if matched, _ := path.Match(pat, seg); matched {
						return true
					}
				}
			}
		}
	}
	return false
}

// CheckSMBUnsafe checks a validated relative path for characters or segment endings
// that may cause Samba 8.3 mangling or open failures on macOS SMB mounts.
func CheckSMBUnsafe(relPath string) []string {
	var reasons []string
	seen := make(map[string]struct{})
	add := func(msg string) {
		if _, exists := seen[msg]; !exists {
			seen[msg] = struct{}{}
			reasons = append(reasons, msg)
		}
	}

	for _, seg := range strings.Split(relPath, "/") {
		if strings.HasSuffix(seg, " ") {
			add("segment ends with space")
		}
		if strings.HasSuffix(seg, ".") {
			add("segment ends with dot")
		}
		for _, r := range seg {
			switch r {
			case ':', '*', '?', '"', '<', '>', '|':
				add(fmt.Sprintf("contains SMB reserved character %q", r))
			default:
				if r < 0x20 || r == 0x7F {
					add(fmt.Sprintf("contains control character 0x%02x", r))
				}
			}
		}
	}
	return reasons
}
