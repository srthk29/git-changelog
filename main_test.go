package main

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/srthk29/git-changelog/github"
)

// Backward-compatible adapters for existing tests targeting low-level HTTP and parsing helpers
var parseNextPageURL = github.ParseNextPageURL

func githubGet(ctx context.Context, url string) ([]byte, http.Header, error) {
	repo := github.NewHTTPRepository()
	return repo.Get(ctx, url)
}

func TestParseNextPageURL(t *testing.T) {
	tests := []struct {
		name       string
		linkHeader string
		expected   string
	}{
		{
			name:       "empty link header",
			linkHeader: "",
			expected:   "",
		},
		{
			name:       "single next link",
			linkHeader: `<https://api.github.com/repositories/123/commits?page=2>; rel="next"`,
			expected:   "https://api.github.com/repositories/123/commits?page=2",
		},
		{
			name: "multiple links including next",
			linkHeader: `<https://api.github.com/repositories/123/commits?page=1>; rel="prev", ` +
				`<https://api.github.com/repositories/123/commits?page=3>; rel="next", ` +
				`<https://api.github.com/repositories/123/commits?page=10>; rel="last"`,
			expected: "https://api.github.com/repositories/123/commits?page=3",
		},
		{
			name: "last page with no next link",
			linkHeader: `<https://api.github.com/repositories/123/commits?page=9>; rel="prev", ` +
				`<https://api.github.com/repositories/123/commits?page=10>; rel="last"`,
			expected: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			actual := parseNextPageURL(tc.linkHeader)
			if actual != tc.expected {
				t.Errorf("expected %q, got %q", tc.expected, actual)
			}
		})
	}
}

func TestGithubGetHeaders(t *testing.T) {
	var receivedAccept, receivedVersion, receivedUA, receivedAuth string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAccept = r.Header.Get("Accept")
		receivedVersion = r.Header.Get("X-GitHub-Api-Version")
		receivedUA = r.Header.Get("User-Agent")
		receivedAuth = r.Header.Get("Authorization")

		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ok"}`))
	}))
	defer ts.Close()

	t.Setenv("GITHUB_TOKEN", "ghp_testtoken123")
	t.Setenv("GITHUB_USER_AGENT", "TestUserAgent/1.0")

	ctx := context.Background()
	body, headers, err := githubGet(ctx, ts.URL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if headers == nil {
		t.Fatalf("expected non-nil headers")
	}
	if string(body) != `{"status":"ok"}` {
		t.Errorf("unexpected body: %s", string(body))
	}

	if receivedAccept != "application/vnd.github+json" {
		t.Errorf("expected Accept application/vnd.github+json, got %q", receivedAccept)
	}
	if receivedVersion != "2026-03-10" {
		t.Errorf("expected X-GitHub-Api-Version 2026-03-10, got %q", receivedVersion)
	}
	if receivedUA != "TestUserAgent/1.0" {
		t.Errorf("expected User-Agent TestUserAgent/1.0, got %q", receivedUA)
	}
	if receivedAuth != "Bearer ghp_testtoken123" {
		t.Errorf("expected Authorization Bearer ghp_testtoken123, got %q", receivedAuth)
	}
}

func TestGithubGetRateLimitError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Ratelimit-Remaining", "0")
		w.Header().Set("X-Ratelimit-Reset", fmt.Sprintf("%d", time.Now().Add(10*time.Minute).Unix()))
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"message":"API rate limit exceeded"}`))
	}))
	defer ts.Close()

	ctx := context.Background()
	_, _, err := githubGet(ctx, ts.URL)
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	errMsg := err.Error()
	if !strings.Contains(errMsg, "GitHub API rate limit exceeded (429)") {
		t.Errorf("expected rate limit error message, got: %s", errMsg)
	}
	if !strings.Contains(errMsg, "retry after 60 seconds") {
		t.Errorf("expected retry-after in error message, got: %s", errMsg)
	}
}

func TestResolvePreferences(t *testing.T) {
	ctx := context.Background()

	t.Run("programmatic input without prompter", func(t *testing.T) {
		input := RepoCommitInput{
			Repo:        "owner/repo",
			StartDate:   "2026-10-12",
			EndDate:     "2026-10-12",
			SummaryMode: "detailed",
			WriteToFile: true,
		}
		prefs, err := ResolvePreferences(ctx, input, 5, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if prefs.SummaryMode != "detailed" {
			t.Errorf("expected 'detailed', got %q", prefs.SummaryMode)
		}
		if !prefs.WriteToFile {
			t.Errorf("expected writeToFile true")
		}
		expectedFilename := "summary_owner_repo_2026-10-12.md"
		if prefs.Filename != expectedFilename {
			t.Errorf("expected filename %q, got %q", expectedFilename, prefs.Filename)
		}
	})

	t.Run("programmatic input with custom filename", func(t *testing.T) {
		input := RepoCommitInput{
			Repo:        "owner/repo",
			StartDate:   "2026-10-12",
			EndDate:     "2026-10-12",
			SummaryMode: "short",
			WriteToFile: true,
			Filename:    "custom_report.md",
		}
		prefs, err := ResolvePreferences(ctx, input, 3, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if prefs.Filename != "custom_report.md" {
			t.Errorf("expected filename 'custom_report.md', got %q", prefs.Filename)
		}
	})

	t.Run("delegates to prompter when SummaryMode is empty", func(t *testing.T) {
		input := RepoCommitInput{
			Repo:      "owner/repo",
			Branch:    "develop",
			StartDate: "2026-10-12",
			EndDate:   "2026-10-14",
		}
		prompterCalled := false
		customPrompter := func(repo, branch, startDate, endDate string, commitCount int) (UserPreferences, error) {
			prompterCalled = true
			if repo != "owner/repo" || branch != "develop" {
				t.Errorf("unexpected repo/branch: %s/%s", repo, branch)
			}
			return UserPreferences{
				SummaryMode: "short",
				WriteToFile: false,
			}, nil
		}

		prefs, err := ResolvePreferences(ctx, input, 2, customPrompter)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !prompterCalled {
			t.Errorf("expected prompter to be called")
		}
		if prefs.SummaryMode != "short" {
			t.Errorf("expected 'short', got %q", prefs.SummaryMode)
		}
	})
}

func TestReadLine(t *testing.T) {
	t.Run("successful line reading", func(t *testing.T) {
		reader := bufio.NewReader(strings.NewReader("hello world\n"))
		got := readLine(reader, "Prompt: ")
		if got != "hello world" {
			t.Errorf("expected 'hello world', got %q", got)
		}
	})

	t.Run("EOF triggers exitFunc(0)", func(t *testing.T) {
		origExit := exitFunc
		defer func() { exitFunc = origExit }()

		var exitedCode int
		called := false
		exitFunc = func(code int) {
			called = true
			exitedCode = code
		}

		reader := bufio.NewReader(strings.NewReader(""))
		got := readLine(reader, "Prompt: ")
		if !called {
			t.Error("expected exitFunc to be called on EOF")
		}
		if exitedCode != 0 {
			t.Errorf("expected exit code 0, got %d", exitedCode)
		}
		if got != "" {
			t.Errorf("expected empty string on EOF exit, got %q", got)
		}
	})
}

func TestPromptNonEmpty(t *testing.T) {
	t.Run("skips empty lines until valid value", func(t *testing.T) {
		reader := bufio.NewReader(strings.NewReader("\n   \nvalid-input\n"))
		got := promptNonEmpty(reader, "Prompt: ", "Error!")
		if got != "valid-input" {
			t.Errorf("expected 'valid-input', got %q", got)
		}
	})
}


