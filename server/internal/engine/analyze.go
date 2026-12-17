package engine

import (
	"io/fs"
	"path/filepath"
	"strings"
)

// AnalyzePattern inspects the filenames in a folder and guesses a common
// pattern: the longest prefix shared by all files, plus whether the suffix
// looks like a number sequence. Returns a human-readable hint.
//
// Example: files "photo001.jpg", "photo002.jpg" -> "photo{###}".
func AnalyzePattern(dir string) (string, error) {
	var names []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		base, _ := splitExt(filepath.Base(path))
		names = append(names, base)
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(names) == 0 {
		return "", nil
	}

	// Common prefix across all bases.
	prefix := names[0]
	for _, n := range names[1:] {
		prefix = commonPrefix(prefix, n)
	}

	// Detect a trailing number sequence after the common prefix.
	if len(prefix) == 0 {
		return "{###}", nil
	}
	// Check if remaining parts are all digits of consistent width.
	sample := strings.TrimPrefix(names[0], prefix)
	if isDigits(sample) {
		return prefix + "{" + strings.Repeat("#", len([]rune(sample))) + "}", nil
	}
	return prefix + "{…}", nil
}

func commonPrefix(a, b string) string {
	r1, r2 := []rune(a), []rune(b)
	n := len(r1)
	if len(r2) < n {
		n = len(r2)
	}
	i := 0
	for i < n && r1[i] == r2[i] {
		i++
	}
	return string(r1[:i])
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
