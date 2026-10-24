package github

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestGHCLIRepository_ListCommits(t *testing.T) {
	t.Run("single page commit list", func(t *testing.T) {
		mockJSON := `[
			{
				"sha": "1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567",
				"commit": {
					"author": {"name": "Test Author", "date": "2026-10-20T10:00:00Z"},
					"message": "feat: initial commit"
				}
			}
		]`

		runner := func(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
			if name != "gh" {
				t.Errorf("expected command 'gh', got %q", name)
			}
			if len(args) < 3 || args[0] != "api" || args[1] != "--paginate" {
				t.Errorf("expected gh api --paginate, got args %v", args)
			}
			if !strings.Contains(args[2], "repos/owner/repo/commits") {
				t.Errorf("expected endpoint to contain repos/owner/repo/commits, got %s", args[2])
			}
			return []byte(mockJSON), nil
		}

		repo := NewGHCLIRepositoryWithRunner(runner)
		since, _ := time.Parse(time.RFC3339, "2026-10-20T00:00:00Z")
		until, _ := time.Parse(time.RFC3339, "2026-10-20T23:59:59Z")

		items, err := repo.ListCommits(context.Background(), "owner/repo", "main", since, until)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(items) != 1 {
			t.Fatalf("expected 1 item, got %d", len(items))
		}
		if items[0].SHA != "1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567" {
			t.Errorf("expected SHA, got %s", items[0].SHA)
		}
		if items[0].Author.Name != "Test Author" {
			t.Errorf("expected Author Name, got %s", items[0].Author.Name)
		}
		if items[0].Message != "feat: initial commit" {
			t.Errorf("expected Message, got %s", items[0].Message)
		}
	})

	t.Run("multi-page paginated arrays", func(t *testing.T) {
		// gh api --paginate outputs multiple JSON arrays concatenated
		multiPageJSON := `[{"sha":"sha1","commit":{"author":{"name":"A","date":"2026-10-20T01:00:00Z"},"message":"msg1"}}]` +
			`[{"sha":"sha2","commit":{"author":{"name":"B","date":"2026-10-20T02:00:00Z"},"message":"msg2"}}]`

		runner := func(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
			return []byte(multiPageJSON), nil
		}

		repo := NewGHCLIRepositoryWithRunner(runner)
		items, err := repo.ListCommits(context.Background(), "owner/repo", "", time.Now(), time.Now())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(items) != 2 {
			t.Fatalf("expected 2 items, got %d", len(items))
		}
		if items[0].SHA != "sha1" || items[1].SHA != "sha2" {
			t.Errorf("unexpected SHAs: %s, %s", items[0].SHA, items[1].SHA)
		}
	})

	t.Run("empty output returns empty slice", func(t *testing.T) {
		runner := func(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
			return []byte(""), nil
		}
		repo := NewGHCLIRepositoryWithRunner(runner)
		items, err := repo.ListCommits(context.Background(), "owner/repo", "", time.Now(), time.Now())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(items) != 0 {
			t.Errorf("expected 0 items, got %d", len(items))
		}
	})

	t.Run("invalid repository format error", func(t *testing.T) {
		repo := NewGHCLIRepository()
		_, err := repo.ListCommits(context.Background(), "invalid-repo", "", time.Now(), time.Now())
		if err == nil || !strings.Contains(err.Error(), "must be 'owner/repo'") {
			t.Errorf("expected invalid repository format error, got %v", err)
		}
	})

	t.Run("runner error propagated", func(t *testing.T) {
		runner := func(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
			return nil, errors.New("command failed: gh not found")
		}
		repo := NewGHCLIRepositoryWithRunner(runner)
		_, err := repo.ListCommits(context.Background(), "owner/repo", "", time.Now(), time.Now())
		if err == nil || !strings.Contains(err.Error(), "gh api list commits failed") {
			t.Errorf("expected runner error, got %v", err)
		}
	})
}

func TestGHCLIRepository_GetCommit(t *testing.T) {
	t.Run("valid commit with files and patch", func(t *testing.T) {
		mockDetailJSON := `{
			"sha": "1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567",
			"commit": {
				"author": {"name": "Author One", "date": "2026-10-20T12:00:00Z"},
				"message": "fix: resolve edge case"
			},
			"files": [
				{
					"filename": "pkg/fix.go",
					"status": "modified",
					"additions": 10,
					"deletions": 2,
					"patch": "@@ -1,2 +1,10 @@\n+added line"
				},
				{
					"filename": "binary.bin",
					"status": "added",
					"additions": 0,
					"deletions": 0,
					"patch": ""
				}
			]
		}`

		runner := func(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
			if name != "gh" {
				t.Errorf("expected command 'gh', got %q", name)
			}
			if len(args) < 2 || args[0] != "api" || args[1] != "repos/owner/repo/commits/1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567" {
				t.Errorf("unexpected args: %v", args)
			}
			return []byte(mockDetailJSON), nil
		}

		repo := NewGHCLIRepositoryWithRunner(runner)
		detail, err := repo.GetCommit(context.Background(), "owner/repo", "1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if detail == nil {
			t.Fatal("expected non-nil detail")
		}
		if detail.SHA != "1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567" {
			t.Errorf("expected SHA match, got %s", detail.SHA)
		}
		if len(detail.Files) != 2 {
			t.Fatalf("expected 2 files, got %d", len(detail.Files))
		}
		if detail.Files[0].Patch != "@@ -1,2 +1,10 @@\n+added line" {
			t.Errorf("unexpected patch content: %s", detail.Files[0].Patch)
		}
		if detail.Files[1].Patch != "[no patch available - binary or unmodified]" {
			t.Errorf("expected fallback patch, got %s", detail.Files[1].Patch)
		}
	})

	t.Run("truncates patch exceeding 2000 characters", func(t *testing.T) {
		largePatch := strings.Repeat("A", 2500)
		mockDetailJSON := `{
			"sha": "large123",
			"commit": {"message": "large"},
			"files": [{"filename": "large.txt", "status": "modified", "patch": "` + largePatch + `"}]
		}`

		runner := func(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
			return []byte(mockDetailJSON), nil
		}

		repo := NewGHCLIRepositoryWithRunner(runner)
		detail, err := repo.GetCommit(context.Background(), "owner/repo", "large123")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.HasSuffix(detail.Files[0].Patch, "... [patch truncated]") {
			t.Errorf("expected patch truncation suffix, got:\n%s", detail.Files[0].Patch)
		}
	})

	t.Run("empty commit SHA error", func(t *testing.T) {
		repo := NewGHCLIRepository()
		_, err := repo.GetCommit(context.Background(), "owner/repo", "")
		if err == nil || !strings.Contains(err.Error(), "commit SHA cannot be empty") {
			t.Errorf("expected empty SHA error, got %v", err)
		}
	})
}

func TestGHCLIRepository_GetCommitsWithChangesInRange(t *testing.T) {
	t.Run("full range retrieval", func(t *testing.T) {
		listJSON := `[{"sha": "c1", "commit": {"message": "m1"}}]`
		detailJSON := `{
			"sha": "c1",
			"commit": {"message": "m1"},
			"files": [{"filename": "main.go", "status": "modified", "patch": "+line"}]
		}`

		runner := func(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
			if len(args) >= 2 && args[1] == "--paginate" {
				return []byte(listJSON), nil
			}
			return []byte(detailJSON), nil
		}

		repo := NewGHCLIRepositoryWithRunner(runner)
		details, err := repo.GetCommitsWithChangesInRange(context.Background(), "owner/repo", "main", time.Now(), time.Now())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(details) != 1 {
			t.Fatalf("expected 1 detail, got %d", len(details))
		}
		if details[0].SHA != "c1" || len(details[0].Files) != 1 {
			t.Errorf("unexpected detail content: %+v", details[0])
		}
	})

	t.Run("empty range returns nil", func(t *testing.T) {
		runner := func(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
			return []byte(""), nil
		}
		repo := NewGHCLIRepositoryWithRunner(runner)
		details, err := repo.GetCommitsWithChanges(context.Background(), "owner/repo", "main", time.Now())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if details != nil {
			t.Errorf("expected nil details, got %v", details)
		}
	})
}

func TestIsGHInstalled(t *testing.T) {
	installed := IsGHInstalled()
	// Just verify the call executes safely and returns a boolean
	t.Logf("IsGHInstalled() = %v", installed)
}
