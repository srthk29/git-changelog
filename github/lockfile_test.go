package github

import (
	"strings"
	"testing"
)

func TestIsLockfile(t *testing.T) {
	lockfiles := []string{
		"go.sum",
		"backend/go.sum",
		"package-lock.json",
		"web/package-lock.json",
		"yarn.lock",
		"pnpm-lock.yaml",
		"Cargo.lock",
		"poetry.lock",
		"Gemfile.lock",
		"composer.lock",
		"flake.lock",
		"packages.lock.json",
		"bun.lock",
		"bun.lockb",
	}

	for _, file := range lockfiles {
		if !IsLockfile(file) {
			t.Errorf("expected IsLockfile(%q) = true, got false", file)
		}
	}

	nonLockfiles := []string{
		"go.mod",
		"package.json",
		"Cargo.toml",
		"main.go",
		"README.md",
		"sum.go",
	}

	for _, file := range nonLockfiles {
		if IsLockfile(file) {
			t.Errorf("expected IsLockfile(%q) = false, got true", file)
		}
	}
}

func TestTruncatePatch(t *testing.T) {
	t.Run("short patch unchanged", func(t *testing.T) {
		patch := "@@ -1,3 +1,3 @@"
		if got := truncatePatch(patch, 100); got != patch {
			t.Errorf("expected %q, got %q", patch, got)
		}
	})

	t.Run("long patch truncated", func(t *testing.T) {
		patch := strings.Repeat("a", 100)
		got := truncatePatch(patch, 50)
		if len(got) <= 50 {
			t.Errorf("expected suffix appended beyond 50 bytes")
		}
		if !strings.HasSuffix(got, "\n... [patch truncated]") {
			t.Errorf("expected truncation suffix, got %q", got)
		}
	})

	t.Run("already truncated patch not truncated again", func(t *testing.T) {
		patch := "short\n... [patch truncated]"
		got := truncatePatch(patch, 5)
		if got != patch {
			t.Errorf("expected already truncated patch to remain identical, got %q", got)
		}
	})
}
