package github

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidateGitDir(t *testing.T) {
	tempDir := t.TempDir()

	t.Run("empty path", func(t *testing.T) {
		_, err := ValidateGitDir("")
		if err == nil || !strings.Contains(err.Error(), "directory path cannot be empty") {
			t.Errorf("expected empty path error, got %v", err)
		}
	})

	t.Run("non-existent path", func(t *testing.T) {
		_, err := ValidateGitDir(filepath.Join(tempDir, "does-not-exist"))
		if err == nil || !strings.Contains(err.Error(), "directory does not exist") {
			t.Errorf("expected non-existent error, got %v", err)
		}
	})

	t.Run("path is a regular file", func(t *testing.T) {
		filePath := filepath.Join(tempDir, "regular_file.txt")
		if err := os.WriteFile(filePath, []byte("content"), 0644); err != nil {
			t.Fatalf("failed to create regular file: %v", err)
		}
		_, err := ValidateGitDir(filePath)
		if err == nil || !strings.Contains(err.Error(), "path is not a directory") {
			t.Errorf("expected not a directory error, got %v", err)
		}
	})

	t.Run("directory missing .git", func(t *testing.T) {
		noGitDir := filepath.Join(tempDir, "not_git")
		if err := os.Mkdir(noGitDir, 0755); err != nil {
			t.Fatalf("failed to create directory: %v", err)
		}
		_, err := ValidateGitDir(noGitDir)
		if err == nil || !strings.Contains(err.Error(), "not a git repository (missing .git directory)") {
			t.Errorf("expected missing .git error, got %v", err)
		}
	})

	t.Run("valid git directory", func(t *testing.T) {
		gitDir := filepath.Join(tempDir, "valid_git")
		if err := os.MkdirAll(filepath.Join(gitDir, ".git"), 0755); err != nil {
			t.Fatalf("failed to create .git directory: %v", err)
		}
		cleanPath, err := ValidateGitDir(gitDir)
		if err != nil {
			t.Fatalf("unexpected error for valid git dir: %v", err)
		}
		expectedAbs, _ := filepath.Abs(gitDir)
		if cleanPath != expectedAbs {
			t.Errorf("expected %q, got %q", expectedAbs, cleanPath)
		}
	})
}

func TestLocalGitRepository_Mocked(t *testing.T) {
	tempDir := t.TempDir()
	gitDir := filepath.Join(tempDir, "mock_repo")
	if err := os.MkdirAll(filepath.Join(gitDir, ".git"), 0755); err != nil {
		t.Fatalf("failed to setup mock git dir: %v", err)
	}

	t.Run("ListCommits with valid commits", func(t *testing.T) {
		mockLogOutput := "\x1e1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567\x1fAlice Engineer\x1f2026-10-15T10:00:00Z\x1fImplement new feature\n\x1e2e4bf7a8b9c0d1e2f3a4b5c6d7e8f901234568\x1fBob Developer\x1f2026-10-15T12:00:00Z\x1fFix bug"

		runner := func(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
			if args[0] == "log" {
				return []byte(mockLogOutput), nil
			}
			return nil, errors.New("unhandled command")
		}

		repo := NewLocalRepositoryWithRunner(runner)
		since := time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC)
		until := time.Date(2026, 10, 15, 23, 59, 59, 0, time.UTC)

		commits, err := repo.ListCommits(context.Background(), gitDir, "main", since, until)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(commits) != 2 {
			t.Fatalf("expected 2 commits, got %d", len(commits))
		}
		if commits[0].SHA != "1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567" {
			t.Errorf("expected first commit SHA, got %s", commits[0].SHA)
		}
		if commits[0].Author.Name != "Alice Engineer" {
			t.Errorf("expected author Alice Engineer, got %s", commits[0].Author.Name)
		}
		if commits[0].Message != "Implement new feature" {
			t.Errorf("expected message, got %s", commits[0].Message)
		}
	})

	t.Run("ListCommits zero commits", func(t *testing.T) {
		runner := func(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
			return []byte(""), nil
		}

		repo := NewLocalRepositoryWithRunner(runner)
		since := time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC)
		until := time.Date(2026, 10, 15, 23, 59, 59, 0, time.UTC)

		commits, err := repo.ListCommits(context.Background(), gitDir, "", since, until)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(commits) != 0 {
			t.Errorf("expected 0 commits, got %d", len(commits))
		}
	})

	t.Run("GetCommit with files and diff patch", func(t *testing.T) {
		runner := func(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
			if args[0] == "log" {
				return []byte("1d3ae6f\x1fAlice\x1f2026-10-15T10:00:00Z\x1fCommit message"), nil
			}
			if args[0] == "diff-tree" && contains(args, "--name-status") {
				return []byte("M\tmain.go\nA\tutil.go\n"), nil
			}
			if args[0] == "diff-tree" && contains(args, "--numstat") {
				return []byte("10\t2\tmain.go\n5\t0\tutil.go\n"), nil
			}
			if args[0] == "show" {
				file := args[len(args)-1]
				return []byte(fmt.Sprintf("diff of %s", file)), nil
			}
			return nil, fmt.Errorf("unexpected command: %v", args)
		}

		repo := NewLocalRepositoryWithRunner(runner)
		detail, err := repo.GetCommit(context.Background(), gitDir, "1d3ae6f")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if detail.SHA != "1d3ae6f" {
			t.Errorf("expected SHA 1d3ae6f, got %s", detail.SHA)
		}
		if len(detail.Files) != 2 {
			t.Fatalf("expected 2 files, got %d", len(detail.Files))
		}
		if detail.Files[0].Filename != "main.go" || detail.Files[0].Status != "modified" || detail.Files[0].Additions != 10 || detail.Files[0].Deletions != 2 {
			t.Errorf("unexpected file 0 change: %+v", detail.Files[0])
		}
		if detail.Files[1].Filename != "util.go" || detail.Files[1].Status != "added" || detail.Files[1].Additions != 5 {
			t.Errorf("unexpected file 1 change: %+v", detail.Files[1])
		}
	})

	t.Run("GetCommitsWithChangesInRange end-to-end", func(t *testing.T) {
		runner := func(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
			if args[0] == "log" && contains(args, "--date=iso-strict") {
				return []byte("\x1ecommit1\x1fAlice\x1f2026-10-15T10:00:00Z\x1fFirst commit"), nil
			}
			if args[0] == "log" && contains(args, "-n") {
				return []byte("commit1\x1fAlice\x1f2026-10-15T10:00:00Z\x1fFirst commit"), nil
			}
			if args[0] == "diff-tree" && contains(args, "--name-status") {
				return []byte("M\tREADME.md\n"), nil
			}
			if args[0] == "diff-tree" && contains(args, "--numstat") {
				return []byte("1\t1\tREADME.md\n"), nil
			}
			if args[0] == "show" {
				return []byte("diff content"), nil
			}
			return nil, nil
		}

		repo := NewLocalRepositoryWithRunner(runner)
		since := time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC)
		until := time.Date(2026, 10, 15, 23, 59, 59, 0, time.UTC)

		details, err := repo.GetCommitsWithChangesInRange(context.Background(), gitDir, "main", since, until)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(details) != 1 {
			t.Fatalf("expected 1 commit detail, got %d", len(details))
		}
		if details[0].SHA != "commit1" || len(details[0].Files) != 1 {
			t.Errorf("unexpected commit details: %+v", details[0])
		}
	})
}

func contains(slice []string, val string) bool {
	for _, item := range slice {
		if item == val {
			return true
		}
	}
	return false
}
