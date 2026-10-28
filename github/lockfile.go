package github

import (
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// IsLockfile reports whether the given filename is a known package dependency lockfile.
func IsLockfile(filename string) bool {
	base := strings.ToLower(filepath.Base(filename))
	switch base {
	case "go.sum",
		"package-lock.json",
		"yarn.lock",
		"pnpm-lock.yaml",
		"bun.lockb",
		"bun.lock",
		"cargo.lock",
		"poetry.lock",
		"gemfile.lock",
		"composer.lock",
		"flake.lock",
		"packages.lock.json":
		return true
	default:
		return false
	}
}

// truncatePatch safely truncates a patch to maxBytes ensuring valid UTF-8 and avoiding double truncation.
func truncatePatch(patch string, maxBytes int) string {
	const suffix = "\n... [patch truncated]"
	if strings.HasSuffix(patch, suffix) {
		return patch
	}
	if len(patch) <= maxBytes {
		return patch
	}
	b := []byte(patch[:maxBytes])
	for len(b) > 0 && !utf8.Valid(b) {
		b = b[:len(b)-1]
	}
	return string(b) + suffix
}
