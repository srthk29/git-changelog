package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"genkit-github-summary/github"
	"github.com/firebase/genkit/go/genkit"
)

// Backward-compatible adapters for existing tests targeting low-level HTTP and parsing helpers
var parseNextPageURL = github.ParseNextPageURL

func githubGet(ctx context.Context, url string) ([]byte, http.Header, error) {
	repo := github.NewHTTPRepository()
	return repo.Get(ctx, url)
}

// mockGithubRepository provides an in-memory test double satisfying github.Repository
type mockGithubRepository struct {
	commits    []github.CommitDetail
	err        error
	lastRepo   string
	lastBranch string
	lastDate   time.Time
	lastSince  time.Time
	lastUntil  time.Time
}

func (m *mockGithubRepository) ListCommits(ctx context.Context, repo string, branch string, since, until time.Time) ([]github.CommitItem, error) {
	if m.err != nil {
		return nil, m.err
	}
	var items []github.CommitItem
	for _, c := range m.commits {
		items = append(items, github.CommitItem{
			SHA:     c.SHA,
			Author:  c.Author,
			Message: c.Message,
		})
	}
	return items, nil
}

func (m *mockGithubRepository) GetCommit(ctx context.Context, repo string, sha string) (*github.CommitDetail, error) {
	if m.err != nil {
		return nil, m.err
	}
	for _, c := range m.commits {
		if c.SHA == sha {
			return &c, nil
		}
	}
	return nil, nil
}

func (m *mockGithubRepository) GetCommitsWithChanges(ctx context.Context, repo string, branch string, date time.Time) ([]github.CommitDetail, error) {
	m.lastRepo = repo
	m.lastBranch = branch
	m.lastDate = date
	since := date.UTC()
	until := date.UTC().Add(24*time.Hour - time.Second)
	return m.GetCommitsWithChangesInRange(ctx, repo, branch, since, until)
}

func (m *mockGithubRepository) GetCommitsWithChangesInRange(ctx context.Context, repo string, branch string, since, until time.Time) ([]github.CommitDetail, error) {
	m.lastRepo = repo
	m.lastBranch = branch
	m.lastSince = since
	m.lastUntil = until
	m.lastDate = since
	if m.err != nil {
		return nil, m.err
	}
	return m.commits, nil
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

func TestDefineSummarizeCommitsFlow_Validation(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)
	mockRepo := &mockGithubRepository{}
	flow := DefineSummarizeCommitsFlow(g, mockRepo)

	tests := []struct {
		name      string
		input     RepoCommitInput
		errSubstr string
	}{
		{
			name:      "empty repo",
			input:     RepoCommitInput{Repo: "", StartDate: "2026-03-10"},
			errSubstr: "compulsory input 'repo' must be in 'owner/repo' format",
		},
		{
			name:      "missing slash in repo",
			input:     RepoCommitInput{Repo: "invalid-repo", StartDate: "2026-03-10"},
			errSubstr: "compulsory input 'repo' must be in 'owner/repo' format",
		},
		{
			name:      "empty start date",
			input:     RepoCommitInput{Repo: "golang/go", StartDate: ""},
			errSubstr: "compulsory input 'startDate' cannot be empty",
		},
		{
			name:      "invalid start date format",
			input:     RepoCommitInput{Repo: "golang/go", StartDate: "not-a-date"},
			errSubstr: "compulsory input 'startDate' must be in YYYY-MM-DD format",
		},
		{
			name:      "invalid end date format",
			input:     RepoCommitInput{Repo: "golang/go", StartDate: "2026-03-10", EndDate: "invalid-end"},
			errSubstr: "input 'endDate' must be in YYYY-MM-DD format",
		},
		{
			name:      "startDate after endDate",
			input:     RepoCommitInput{Repo: "golang/go", StartDate: "2026-03-20", EndDate: "2026-03-10"},
			errSubstr: "startDate (2026-03-20) cannot be after endDate (2026-03-10)",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := flow.Run(ctx, tc.input)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.errSubstr)
			}
			if !strings.Contains(err.Error(), tc.errSubstr) {
				t.Errorf("expected error %q to contain %q", err.Error(), tc.errSubstr)
			}
		})
	}
}

func TestDefineSummarizeCommitsFlow_NoCommits(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)
	mockRepo := &mockGithubRepository{
		commits: nil, // 0 commits found
	}
	flow := DefineSummarizeCommitsFlow(g, mockRepo)

	output, err := flow.Run(ctx, RepoCommitInput{
		Repo:      "golang/go",
		StartDate: "2026-03-10",
		EndDate:   "2026-03-10",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if output.CommitCount != 0 {
		t.Errorf("expected CommitCount 0, got %d", output.CommitCount)
	}
	if output.Summary != "No commits found on this date." {
		t.Errorf("expected no commits summary message, got %q", output.Summary)
	}
	if output.Repo != "golang/go" {
		t.Errorf("expected repo 'golang/go', got %q", output.Repo)
	}
}

func TestDefineSummarizeCommitsFlow_WithBranch(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)
	mockRepo := &mockGithubRepository{
		commits: nil,
	}
	flow := DefineSummarizeCommitsFlow(g, mockRepo)

	output, err := flow.Run(ctx, RepoCommitInput{
		Repo:      "golang/go",
		Branch:    "dev.boringcrypto",
		StartDate: "2026-03-10",
		EndDate:   "2026-03-10",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if mockRepo.lastRepo != "golang/go" {
		t.Errorf("expected repo 'golang/go', got %q", mockRepo.lastRepo)
	}
	if mockRepo.lastBranch != "dev.boringcrypto" {
		t.Errorf("expected branch 'dev.boringcrypto', got %q", mockRepo.lastBranch)
	}
	if output.Branch != "dev.boringcrypto" {
		t.Errorf("expected output branch 'dev.boringcrypto', got %q", output.Branch)
	}
	if output.CommitCount != 0 {
		t.Errorf("expected CommitCount 0, got %d", output.CommitCount)
	}
}

func TestDefineSummarizeCommitsFlow_DateRange(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)
	mockRepo := &mockGithubRepository{
		commits: nil,
	}
	flow := DefineSummarizeCommitsFlow(g, mockRepo)

	output, err := flow.Run(ctx, RepoCommitInput{
		Repo:      "golang/go",
		StartDate: "2026-03-10",
		EndDate:   "2026-03-15",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if mockRepo.lastRepo != "golang/go" {
		t.Errorf("expected repo 'golang/go', got %q", mockRepo.lastRepo)
	}
	expectedSince, _ := time.Parse(time.RFC3339, "2026-03-10T00:00:00Z")
	expectedUntil, _ := time.Parse(time.RFC3339, "2026-03-15T23:59:59Z")
	if !mockRepo.lastSince.Equal(expectedSince) {
		t.Errorf("expected since %v, got %v", expectedSince, mockRepo.lastSince)
	}
	if !mockRepo.lastUntil.Equal(expectedUntil) {
		t.Errorf("expected until %v, got %v", expectedUntil, mockRepo.lastUntil)
	}
	if output.StartDate != "2026-03-10" {
		t.Errorf("expected StartDate '2026-03-10', got %q", output.StartDate)
	}
	if output.EndDate != "2026-03-15" {
		t.Errorf("expected EndDate '2026-03-15', got %q", output.EndDate)
	}
	if output.CommitCount != 0 {
		t.Errorf("expected CommitCount 0, got %d", output.CommitCount)
	}
	if output.Summary != "No commits found in the date range 2026-03-10 to 2026-03-15." {
		t.Errorf("expected range no-commits summary, got %q", output.Summary)
	}
}

func TestDefineSummarizeCommitsFlow_DefaultEndDate(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)
	mockRepo := &mockGithubRepository{
		commits: nil,
	}
	flow := DefineSummarizeCommitsFlow(g, mockRepo)

	output, err := flow.Run(ctx, RepoCommitInput{
		Repo:      "golang/go",
		StartDate: "2026-03-10",
		EndDate:   "", // empty end date should default to current date
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expectedEndDate := time.Now().Format("2006-01-02")
	if output.EndDate != expectedEndDate {
		t.Errorf("expected EndDate to default to %q, got %q", expectedEndDate, output.EndDate)
	}
	if output.StartDate != "2026-03-10" {
		t.Errorf("expected StartDate '2026-03-10', got %q", output.StartDate)
	}
	expectedSince, _ := time.Parse(time.RFC3339, "2026-03-10T00:00:00Z")
	if !mockRepo.lastSince.Equal(expectedSince) {
		t.Errorf("expected since %v, got %v", expectedSince, mockRepo.lastSince)
	}
	parsedEnd, _ := time.Parse("2006-01-02", expectedEndDate)
	expectedUntil := parsedEnd.UTC().Add(24*time.Hour - time.Second)
	if !mockRepo.lastUntil.Equal(expectedUntil) {
		t.Errorf("expected until %v, got %v", expectedUntil, mockRepo.lastUntil)
	}
}

func TestDefineSummarizeCommitsFlow_DateRangeWithBranch(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)
	mockRepo := &mockGithubRepository{
		commits: nil,
	}
	flow := DefineSummarizeCommitsFlow(g, mockRepo)

	output, err := flow.Run(ctx, RepoCommitInput{
		Repo:      "golang/go",
		Branch:    "dev.boringcrypto",
		StartDate: "2026-03-10",
		EndDate:   "2026-03-15",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if mockRepo.lastRepo != "golang/go" {
		t.Errorf("expected repo 'golang/go', got %q", mockRepo.lastRepo)
	}
	if mockRepo.lastBranch != "dev.boringcrypto" {
		t.Errorf("expected branch 'dev.boringcrypto', got %q", mockRepo.lastBranch)
	}
	if output.Branch != "dev.boringcrypto" {
		t.Errorf("expected output branch 'dev.boringcrypto', got %q", output.Branch)
	}
}

func TestBuildSummaryPrompt(t *testing.T) {
	commits := []github.CommitDetail{
		{
			SHA:     "1d3ae6f7a8b9",
			Author:  github.CommitAuthor{Name: "Alice"},
			Message: "Refactor prompt logic",
			Files: []github.FileChange{
				{
					Filename:  "main.go",
					Status:    "modified",
					Additions: 15,
					Deletions: 3,
					Patch:     "@@ -1,3 +1,15 @@\n+func NewFeature() {}",
				},
			},
		},
	}

	t.Run("detailed mode with all 4 change request requirements", func(t *testing.T) {
		prompt := BuildSummaryPrompt("srthk29/RSSGenkitWorkflow", "main", "2026-10-12", "2026-10-14", "detailed", commits)

		// 1. Must include 3-4 bullet point TLDR at the top
		if !strings.Contains(prompt, "### TL;DR") {
			t.Errorf("expected prompt to require '### TL;DR' at top, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "3 to 4") && !strings.Contains(prompt, "3-4") {
			t.Errorf("expected prompt to specify 3-4 bullet points for TLDR, got:\n%s", prompt)
		}

		// 2. Must include code changes
		if !strings.Contains(prompt, "MANDATORY CODE CHANGES") && !strings.Contains(prompt, "CODE CHANGES") {
			t.Errorf("expected prompt to require code changes, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "code snippets or diff blocks") {
			t.Errorf("expected prompt to specify code snippets or diff blocks, got:\n%s", prompt)
		}

		// 3. Must link commit IDs to GitHub page
		if !strings.Contains(prompt, "https://github.com/srthk29/RSSGenkitWorkflow/commit/<sha>") {
			t.Errorf("expected prompt to specify exact commit URL pattern, got:\n%s", prompt)
		}

		// 4. Must include resume bullet points section reflecting senior engineer criteria
		if !strings.Contains(prompt, "### Resume Bullet Points (Senior Engineer Impact)") {
			t.Errorf("expected prompt to require resume section, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "Google X-Y-Z formula") {
			t.Errorf("expected prompt to specify Google X-Y-Z formula for resume bullet points, got:\n%s", prompt)
		}

		// Context details: repo, branch, dates
		if !strings.Contains(prompt, "srthk29/RSSGenkitWorkflow (branch: main)") {
			t.Errorf("expected repo and branch in prompt, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "from 2026-10-12 to 2026-10-14") {
			t.Errorf("expected date range in prompt, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "Commit URL: https://github.com/srthk29/RSSGenkitWorkflow/commit/1d3ae6f7a8b9") {
			t.Errorf("expected commit URL in commits digest, got:\n%s", prompt)
		}
	})

	t.Run("short mode includes commit link requirement", func(t *testing.T) {
		prompt := BuildSummaryPrompt("srthk29/RSSGenkitWorkflow", "", "2026-10-12", "2026-10-12", "short", commits)

		if !strings.Contains(prompt, "executive summary") {
			t.Errorf("expected executive summary instruction in short mode, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "https://github.com/srthk29/RSSGenkitWorkflow/commit/<sha>") {
			t.Errorf("expected commit link requirement in short mode, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "on 2026-10-12") {
			t.Errorf("expected single date formatting, got:\n%s", prompt)
		}
	})
}

