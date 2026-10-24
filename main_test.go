package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/srthk29/git-changelog/github"
	"github.com/srthk29/git-changelog/scanner"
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
	loc := GetTimezoneLocation("")
	parsedStart, _ := time.ParseInLocation("2006-01-02", "2026-03-10", loc)
	parsedEnd, _ := time.ParseInLocation("2006-01-02", "2026-03-15", loc)
	expectedSince := parsedStart.UTC()
	expectedUntil := parsedEnd.Add(24*time.Hour - time.Second).UTC()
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

	loc := GetTimezoneLocation("")
	expectedEndDate := time.Now().In(loc).Format("2006-01-02")
	if output.EndDate != expectedEndDate {
		t.Errorf("expected EndDate to default to %q, got %q", expectedEndDate, output.EndDate)
	}
	if output.StartDate != "2026-03-10" {
		t.Errorf("expected StartDate '2026-03-10', got %q", output.StartDate)
	}
	parsedStart, _ := time.ParseInLocation("2006-01-02", "2026-03-10", loc)
	expectedSince := parsedStart.UTC()
	if !mockRepo.lastSince.Equal(expectedSince) {
		t.Errorf("expected since %v, got %v", expectedSince, mockRepo.lastSince)
	}
	parsedEnd, _ := time.ParseInLocation("2006-01-02", expectedEndDate, loc)
	expectedUntil := parsedEnd.Add(24*time.Hour - time.Second).UTC()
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

func TestValidateAndNormalizeInput(t *testing.T) {
	t.Run("valid input with dates and whitespace", func(t *testing.T) {
		input := RepoCommitInput{
			Repo:        "  golang/go  ",
			Branch:      "  dev.boringcrypto  ",
			StartDate:   " 2026-03-10 ",
			EndDate:     " 2026-03-15 ",
			SummaryMode: " detailed ",
		}
		dates, err := ValidateAndNormalizeInput(&input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if input.Repo != "golang/go" {
			t.Errorf("expected repo trimmed, got %q", input.Repo)
		}
		if input.Branch != "dev.boringcrypto" {
			t.Errorf("expected branch trimmed, got %q", input.Branch)
		}
		if input.StartDate != "2026-03-10" {
			t.Errorf("expected startDate trimmed, got %q", input.StartDate)
		}
		if input.EndDate != "2026-03-15" {
			t.Errorf("expected endDate trimmed, got %q", input.EndDate)
		}
		if input.SummaryMode != "detailed" {
			t.Errorf("expected summaryMode trimmed, got %q", input.SummaryMode)
		}
		loc := GetTimezoneLocation("")
		parsedStart, _ := time.ParseInLocation("2006-01-02", "2026-03-10", loc)
		parsedEnd, _ := time.ParseInLocation("2006-01-02", "2026-03-15", loc)
		expectedSince := parsedStart.UTC()
		expectedUntil := parsedEnd.Add(24*time.Hour - time.Second).UTC()
		if !dates.Since.Equal(expectedSince) {
			t.Errorf("expected since %v, got %v", expectedSince, dates.Since)
		}
		if !dates.Until.Equal(expectedUntil) {
			t.Errorf("expected until %v, got %v", expectedUntil, dates.Until)
		}
		if input.DayWindow != DayWindowStandard {
			t.Errorf("expected dayWindow %q, got %q", DayWindowStandard, input.DayWindow)
		}
	})

	t.Run("default end date to today", func(t *testing.T) {
		input := RepoCommitInput{
			Repo:      "golang/go",
			StartDate: "2026-03-10",
		}
		dates, err := ValidateAndNormalizeInput(&input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		loc := GetTimezoneLocation("")
		expectedEndDate := time.Now().In(loc).Format("2006-01-02")
		if input.EndDate != expectedEndDate {
			t.Errorf("expected endDate to default to %q, got %q", expectedEndDate, input.EndDate)
		}
		if dates.Since.IsZero() || dates.Until.IsZero() {
			t.Errorf("expected non-zero since/until dates")
		}
	})

	t.Run("late night 6am day window", func(t *testing.T) {
		input := RepoCommitInput{
			Repo:      "golang/go",
			StartDate: "2026-10-20",
			EndDate:   "2026-10-20",
			DayWindow: "6am",
		}
		dates, err := ValidateAndNormalizeInput(&input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if input.DayWindow != DayWindow6AM {
			t.Errorf("expected dayWindow %q, got %q", DayWindow6AM, input.DayWindow)
		}
		loc := GetTimezoneLocation("")
		parsedStart, _ := time.ParseInLocation("2006-01-02", "2026-10-20", loc)
		expectedSince := parsedStart.Add(6 * time.Hour).UTC()
		expectedUntil := parsedStart.Add(24*time.Hour + 6*time.Hour - time.Second).UTC()
		if !dates.Since.Equal(expectedSince) {
			t.Errorf("expected since %v, got %v", expectedSince, dates.Since)
		}
		if !dates.Until.Equal(expectedUntil) {
			t.Errorf("expected until %v, got %v", expectedUntil, dates.Until)
		}
	})

	t.Run("explicit UTC timezone toggle", func(t *testing.T) {
		input := RepoCommitInput{
			Repo:      "golang/go",
			StartDate: "2026-03-10",
			EndDate:   "2026-03-15",
			Timezone:  "UTC",
		}
		dates, err := ValidateAndNormalizeInput(&input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		expectedSince, _ := time.Parse(time.RFC3339, "2026-03-10T00:00:00Z")
		expectedUntil, _ := time.Parse(time.RFC3339, "2026-03-15T23:59:59Z")
		if !dates.Since.Equal(expectedSince) {
			t.Errorf("expected since %v, got %v", expectedSince, dates.Since)
		}
		if !dates.Until.Equal(expectedUntil) {
			t.Errorf("expected until %v, got %v", expectedUntil, dates.Until)
		}
	})

	t.Run("GetTimezoneLocation resolver", func(t *testing.T) {
		if loc := GetTimezoneLocation("UTC"); loc != time.UTC {
			t.Errorf("expected UTC location, got %v", loc)
		}
		istLoc := GetTimezoneLocation("IST")
		_, offset := time.Now().In(istLoc).Zone()
		if offset != 5*3600+30*60 {
			t.Errorf("expected IST offset 19800, got %d", offset)
		}
		kolkataLoc := GetTimezoneLocation("Asia/Kolkata")
		_, kOffset := time.Now().In(kolkataLoc).Zone()
		if kOffset != 5*3600+30*60 {
			t.Errorf("expected Asia/Kolkata offset 19800, got %d", kOffset)
		}
		defaultLoc := GetTimezoneLocation("")
		_, dOffset := time.Now().In(defaultLoc).Zone()
		if dOffset != 5*3600+30*60 {
			t.Errorf("expected default offset 19800, got %d", dOffset)
		}
	})
}

func TestWorkflowHelpers(t *testing.T) {
	t.Run("FormatRepoDesc", func(t *testing.T) {
		if got := FormatRepoDesc("golang/go", ""); got != "golang/go" {
			t.Errorf("expected 'golang/go', got %q", got)
		}
		if got := FormatRepoDesc("golang/go", "release-branch.go1.26"); got != "golang/go (branch: release-branch.go1.26)" {
			t.Errorf("expected with branch, got %q", got)
		}
	})

	t.Run("FormatDateDesc", func(t *testing.T) {
		if got := FormatDateDesc("2026-10-12", "2026-10-12"); got != "on 2026-10-12" {
			t.Errorf("expected 'on 2026-10-12', got %q", got)
		}
		if got := FormatDateDesc("2026-10-12", "2026-10-15"); got != "from 2026-10-12 to 2026-10-15" {
			t.Errorf("expected 'from 2026-10-12 to 2026-10-15', got %q", got)
		}
	})

	t.Run("FormatDateTag", func(t *testing.T) {
		if got := FormatDateTag("2026-10-12", "2026-10-12"); got != "2026-10-12" {
			t.Errorf("expected '2026-10-12', got %q", got)
		}
		if got := FormatDateTag("2026-10-12", "2026-10-15"); got != "2026-10-12_to_2026-10-15" {
			t.Errorf("expected '2026-10-12_to_2026-10-15', got %q", got)
		}
	})

	t.Run("GenerateSummaryFilename", func(t *testing.T) {
		if got := GenerateSummaryFilename("golang/go", "", "2026-10-12", "2026-10-12"); got != "summary_golang_go_2026-10-12.md" {
			t.Errorf("expected 'summary_golang_go_2026-10-12.md', got %q", got)
		}
		if got := GenerateSummaryFilename("golang/go", "feature/fast-gc", "2026-10-12", "2026-10-15"); got != "summary_golang_go_feature_fast-gc_2026-10-12_to_2026-10-15.md" {
			t.Errorf("expected 'summary_golang_go_feature_fast-gc_2026-10-12_to_2026-10-15.md', got %q", got)
		}
	})

	t.Run("GenerateEmptyCommitsSummary", func(t *testing.T) {
		if got := GenerateEmptyCommitsSummary("2026-10-12", "2026-10-12"); got != "No commits found on this date." {
			t.Errorf("expected single date message, got %q", got)
		}
		if got := GenerateEmptyCommitsSummary("2026-10-12", "2026-10-15"); got != "No commits found in the date range 2026-10-12 to 2026-10-15." {
			t.Errorf("expected range message, got %q", got)
		}
	})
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

func TestDefineSummarizeCommitsFlow_WithCommits_Programmatic(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)

	mockRepo := &mockGithubRepository{
		commits: []github.CommitDetail{
			{
				SHA:     "1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567",
				Author:  github.CommitAuthor{Name: "Developer", Date: time.Now()},
				Message: "Implement new feature",
			},
		},
	}

	var capturedWrittenFile string
	var capturedWrittenData []byte
	mockWriter := func(filename string, data []byte, perm os.FileMode) error {
		capturedWrittenFile = filename
		capturedWrittenData = data
		return nil
	}

	mockGenerator := func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
		// Return text with bare SHA to verify EnsureCommitLinks runs
		return "Summary: Commit 1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567 implemented the feature.", nil
	}

	flow := DefineSummarizeCommitsFlow(g, mockRepo,
		WithSummaryGenerator(mockGenerator),
		WithFileWriter(mockWriter),
	)

	output, err := flow.Run(ctx, RepoCommitInput{
		Repo:        "owner/repo",
		Branch:      "main",
		StartDate:   "2026-10-15",
		EndDate:     "2026-10-15",
		SummaryMode: "detailed",
		WriteToFile: true,
	})
	if err != nil {
		t.Fatalf("unexpected flow error: %v", err)
	}

	if output.CommitCount != 1 {
		t.Errorf("expected CommitCount 1, got %d", output.CommitCount)
	}
	if output.SummaryType != "detailed" {
		t.Errorf("expected SummaryType detailed, got %q", output.SummaryType)
	}
	expectedLink := "[`1d3ae6f`](https://github.com/owner/repo/commit/1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567)"
	if !strings.Contains(output.Summary, expectedLink) {
		t.Errorf("expected output.Summary to contain %q, got: %s", expectedLink, output.Summary)
	}
	expectedFilename := "summary_owner_repo_main_2026-10-15.md"
	if output.SavedFilePath != expectedFilename {
		t.Errorf("expected SavedFilePath %q, got %q", expectedFilename, output.SavedFilePath)
	}
	if capturedWrittenFile != expectedFilename {
		t.Errorf("expected written file %q, got %q", expectedFilename, capturedWrittenFile)
	}
	if string(capturedWrittenData) != output.Summary {
		t.Errorf("expected written data to match output.Summary")
	}
}

func TestDefineSummarizeCommitsFlow_WithCommits_Prompter(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)

	mockRepo := &mockGithubRepository{
		commits: []github.CommitDetail{
			{
				SHA:     "abcdef1234567890abcdef1234567890abcdef12",
				Author:  github.CommitAuthor{Name: "Tester", Date: time.Now()},
				Message: "Fix issue",
			},
		},
	}

	prompterCalled := false
	mockPrompter := func(repo, branch, startDate, endDate string, commitCount int) (UserPreferences, error) {
		prompterCalled = true
		if commitCount != 1 {
			t.Errorf("expected commitCount 1, got %d", commitCount)
		}
		return UserPreferences{
			SummaryMode: "short",
			WriteToFile: false,
		}, nil
	}

	mockGenerator := func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
		return "Short summary: fixed issue.", nil
	}

	flow := DefineSummarizeCommitsFlow(g, mockRepo,
		WithPreferencePrompter(mockPrompter),
		WithSummaryGenerator(mockGenerator),
	)

	output, err := flow.Run(ctx, RepoCommitInput{
		Repo:      "owner/repo",
		StartDate: "2026-10-15",
	})
	if err != nil {
		t.Fatalf("unexpected flow error: %v", err)
	}

	if !prompterCalled {
		t.Errorf("expected prompter to be called when SummaryMode is empty")
	}
	if output.SummaryType != "short" {
		t.Errorf("expected SummaryType 'short', got %q", output.SummaryType)
	}
	if output.SavedFilePath != "" {
		t.Errorf("expected empty SavedFilePath, got %q", output.SavedFilePath)
	}
}

func TestDefineSummarizeCommitsFlow_GeneratorError(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)

	mockRepo := &mockGithubRepository{
		commits: []github.CommitDetail{
			{SHA: "1234567", Message: "Test"},
		},
	}

	mockGenerator := func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
		return "", errors.New("ai service unavailable")
	}

	flow := DefineSummarizeCommitsFlow(g, mockRepo,
		WithSummaryGenerator(mockGenerator),
	)

	_, err := flow.Run(ctx, RepoCommitInput{
		Repo:        "owner/repo",
		StartDate:   "2026-10-15",
		SummaryMode: "short",
	})
	if err == nil {
		t.Fatal("expected generator error, got nil")
	}
	if !strings.Contains(err.Error(), "ai service unavailable") {
		t.Errorf("expected error to contain 'ai service unavailable', got: %v", err)
	}
}

func TestDefineSummarizeCommitsFlow_FileWriterError(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)

	mockRepo := &mockGithubRepository{
		commits: []github.CommitDetail{
			{SHA: "1234567", Message: "Test"},
		},
	}

	mockWriter := func(filename string, data []byte, perm os.FileMode) error {
		return errors.New("disk permission denied")
	}

	mockGenerator := func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
		return "Summary ok", nil
	}

	flow := DefineSummarizeCommitsFlow(g, mockRepo,
		WithSummaryGenerator(mockGenerator),
		WithFileWriter(mockWriter),
	)

	_, err := flow.Run(ctx, RepoCommitInput{
		Repo:        "owner/repo",
		StartDate:   "2026-10-15",
		SummaryMode: "short",
		WriteToFile: true,
	})
	if err == nil {
		t.Fatal("expected file writer error, got nil")
	}
	if !strings.Contains(err.Error(), "failed to write summary file: disk permission denied") {
		t.Errorf("expected error to contain disk permission denied, got: %v", err)
	}
}

func TestValidateAndNormalizeInput_LocalRepo(t *testing.T) {
	tempDir := t.TempDir()

	t.Run("empty directory input", func(t *testing.T) {
		input := RepoCommitInput{
			Repo:       "",
			SourceType: "local",
			StartDate:  "2026-10-15",
		}
		_, err := ValidateAndNormalizeInput(&input)
		if err == nil || !strings.Contains(err.Error(), "compulsory input 'repo' (directory path) cannot be empty") {
			t.Errorf("expected empty dir error, got %v", err)
		}
	})

	t.Run("non-existent directory", func(t *testing.T) {
		input := RepoCommitInput{
			Repo:       tempDir + "/does-not-exist",
			SourceType: "local",
			StartDate:  "2026-10-15",
		}
		_, err := ValidateAndNormalizeInput(&input)
		if err == nil || !strings.Contains(err.Error(), "directory does not exist") {
			t.Errorf("expected directory does not exist error, got %v", err)
		}
	})

	t.Run("directory missing .git", func(t *testing.T) {
		noGitDir := tempDir + "/no_git"
		_ = os.Mkdir(noGitDir, 0755)
		input := RepoCommitInput{
			Repo:       noGitDir,
			SourceType: "local",
			StartDate:  "2026-10-15",
		}
		_, err := ValidateAndNormalizeInput(&input)
		if err == nil || !strings.Contains(err.Error(), "not a git repository (missing .git directory)") {
			t.Errorf("expected missing .git error, got %v", err)
		}
	})

	t.Run("valid git directory", func(t *testing.T) {
		validGitDir := tempDir + "/valid_git"
		_ = os.MkdirAll(validGitDir+"/.git", 0755)
		input := RepoCommitInput{
			Repo:       validGitDir,
			SourceType: "local",
			StartDate:  "2026-10-15",
		}
		dates, err := ValidateAndNormalizeInput(&input)
		if err != nil {
			t.Fatalf("unexpected validation error: %v", err)
		}
		if dates.Since.IsZero() || dates.Until.IsZero() {
			t.Errorf("expected non-zero dates")
		}
		if input.Repo != validGitDir {
			t.Errorf("expected repo normalized to %s, got %s", validGitDir, input.Repo)
		}
	})
}

func TestDefineSummarizeCommitsFlow_LocalMode(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)
	tempDir := t.TempDir()
	validGitDir := tempDir + "/my_awesome_project"
	_ = os.MkdirAll(validGitDir+"/.git", 0755)

	mockLocalRepo := &mockGithubRepository{
		commits: []github.CommitDetail{
			{
				SHA:     "9876543210abcdef9876543210abcdef98765432",
				Author:  github.CommitAuthor{Name: "Local Dev", Date: time.Now()},
				Message: "Initial local commit",
			},
		},
	}

	var writtenFile string
	var writtenData []byte
	mockWriter := func(filename string, data []byte, perm os.FileMode) error {
		writtenFile = filename
		writtenData = data
		return nil
	}

	mockGenerator := func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
		// Generator outputs summary mentioning commit SHA
		return "Detailed summary: commit `9876543` initialized the local repository architecture.", nil
	}

	flow := DefineSummarizeCommitsFlow(g, nil,
		WithLocalRepository(mockLocalRepo),
		WithSummaryGenerator(mockGenerator),
		WithFileWriter(mockWriter),
	)

	output, err := flow.Run(ctx, RepoCommitInput{
		Repo:        validGitDir,
		SourceType:  "local",
		Branch:      "feature/local-fetch",
		StartDate:   "2026-10-15",
		EndDate:     "2026-10-15",
		SummaryMode: "detailed",
		WriteToFile: true,
	})
	if err != nil {
		t.Fatalf("unexpected flow error: %v", err)
	}

	if output.CommitCount != 1 {
		t.Errorf("expected CommitCount 1, got %d", output.CommitCount)
	}

	// Verify that clickable GitHub markdown links are NOT generated for local git repository
	if strings.Contains(output.Summary, "https://github.com/") {
		t.Errorf("expected NO GitHub commit links in local mode, got: %s", output.Summary)
	}
	if !strings.Contains(output.Summary, "`9876543`") {
		t.Errorf("expected backticked commit SHA in summary, got: %s", output.Summary)
	}

	// Verify filename uses directory basename
	expectedFilename := "summary_my_awesome_project_feature_local-fetch_2026-10-15.md"
	if output.SavedFilePath != expectedFilename {
		t.Errorf("expected SavedFilePath %q, got %q", expectedFilename, output.SavedFilePath)
	}
	if writtenFile != expectedFilename {
		t.Errorf("expected written filename %q, got %q", expectedFilename, writtenFile)
	}
	if string(writtenData) != output.Summary {
		t.Errorf("expected written data to match output.Summary")
	}
}

func TestBuildSummaryPrompt_LocalMode(t *testing.T) {
	commits := []github.CommitDetail{
		{
			SHA:     "1d3ae6f7a8b9",
			Author:  github.CommitAuthor{Name: "Alice"},
			Message: "Local changes",
		},
	}

	t.Run("detailed mode local", func(t *testing.T) {
		prompt := BuildSummaryPrompt("/Users/test/workspace/myrepo", "main", "2026-10-15", "2026-10-15", "detailed", commits, true)

		if !strings.Contains(prompt, "Do NOT generate URLs or markdown links for commit hashes") {
			t.Errorf("expected prompt to instruct no URLs for commit hashes, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "Any commit ID or hash mentioned anywhere throughout the summary should be formatted as inline code") {
			t.Errorf("expected inline code instruction for commits, got:\n%s", prompt)
		}
		if strings.Contains(prompt, "Commit URL: https://github.com/") {
			t.Errorf("expected NO Commit URL in digest for local mode, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "myrepo (branch: main)") {
			t.Errorf("expected basename formatted repo in prompt, got:\n%s", prompt)
		}
	})

	t.Run("short mode local", func(t *testing.T) {
		prompt := BuildSummaryPrompt("/Users/test/workspace/myrepo", "", "2026-10-15", "2026-10-15", "short", commits, true)

		if !strings.Contains(prompt, "Do not create hyperlinks or URLs") {
			t.Errorf("expected prompt to instruct no hyperlinks in short local mode, got:\n%s", prompt)
		}
		if strings.Contains(prompt, "https://github.com/") {
			t.Errorf("expected no github URL in short local prompt, got:\n%s", prompt)
		}
	})
}

func TestWorkflowHelpers_LocalPaths(t *testing.T) {
	t.Run("FormatRepoDesc with absolute path", func(t *testing.T) {
		got := FormatRepoDesc("/Users/sarthak/code/golang/MyProject", "main")
		expected := "MyProject (branch: main)"
		if got != expected {
			t.Errorf("expected %q, got %q", expected, got)
		}
	})

	t.Run("GenerateSummaryFilename with absolute path", func(t *testing.T) {
		got := GenerateSummaryFilename("/Users/sarthak/code/golang/MyProject", "dev", "2026-10-15", "2026-10-15")
		expected := "summary_MyProject_dev_2026-10-15.md"
		if got != expected {
			t.Errorf("expected %q, got %q", expected, got)
		}
	})
}

func TestDefineSummarizeCommitsFlow_SecretScanner_RedactsBeforeLLM(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)

	rawGithubKey := "ghp_1234567890abcdef1234567890abcdef1234"
	rawGoogleKey := "AIzaSyD-1234567890abcdef1234567890abcde"

	mockRepo := &mockGithubRepository{
		commits: []github.CommitDetail{
			{
				SHA:     "1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567",
				Author:  github.CommitAuthor{Name: "Developer", Date: time.Now()},
				Message: "Accidental commit with secret " + rawGithubKey,
				Files: []github.FileChange{
					{
						Filename: "keys.go",
						Status:   "modified",
						Patch:    "+const APIKey = \"" + rawGoogleKey + "\"",
					},
				},
			},
		},
	}

	var capturedPrompt string
	mockGenerator := func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
		capturedPrompt = prompt
		return "Summary of vetted commits without secrets.", nil
	}

	flow := DefineSummarizeCommitsFlow(g, mockRepo,
		WithSummaryGenerator(mockGenerator),
	)

	output, err := flow.Run(ctx, RepoCommitInput{
		Repo:        "owner/repo",
		StartDate:   "2026-10-15",
		EndDate:     "2026-10-15",
		SummaryMode: "short",
	})
	if err != nil {
		t.Fatalf("unexpected flow error: %v", err)
	}

	// 1. Verify secrets were detected
	if output.SecretsDetected < 2 {
		t.Errorf("expected at least 2 secrets detected, got %d", output.SecretsDetected)
	}
	if len(output.SecurityAudit) < 2 {
		t.Errorf("expected at least 2 security audit entries, got %d", len(output.SecurityAudit))
	}

	// 2. CRITICAL: Verify prompt passed to LLM NEVER contained raw secrets
	if strings.Contains(capturedPrompt, rawGithubKey) {
		t.Errorf("SECURITY LEAK: Captured LLM prompt contains raw GitHub secret %q!", rawGithubKey)
	}
	if strings.Contains(capturedPrompt, rawGoogleKey) {
		t.Errorf("SECURITY LEAK: Captured LLM prompt contains raw Google secret %q!", rawGoogleKey)
	}

	// 3. Verify redaction markers exist in prompt
	if !strings.Contains(capturedPrompt, "[REDACTED_API_KEY:") {
		t.Errorf("Expected prompt to contain redaction marker, got:\n%s", capturedPrompt)
	}
}

func TestDefineSummarizeCommitsFlow_SecretScanner_FailOnSecrets(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)

	mockRepo := &mockGithubRepository{
		commits: []github.CommitDetail{
			{
				SHA:     "1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567",
				Author:  github.CommitAuthor{Name: "Developer", Date: time.Now()},
				Message: "Added secret ghp_1234567890abcdef1234567890abcdef1234",
			},
		},
	}

	generatorCalled := false
	mockGenerator := func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
		generatorCalled = true
		return "Should not be called", nil
	}

	flow := DefineSummarizeCommitsFlow(g, mockRepo,
		WithSummaryGenerator(mockGenerator),
	)

	_, err := flow.Run(ctx, RepoCommitInput{
		Repo:          "owner/repo",
		StartDate:     "2026-10-15",
		EndDate:       "2026-10-15",
		SummaryMode:   "short",
		FailOnSecrets: true,
	})
	if err == nil {
		t.Fatal("expected error due to FailOnSecrets=true, got nil")
	}

	if !strings.Contains(err.Error(), "secret scanning failed") {
		t.Errorf("expected 'secret scanning failed' in error, got: %v", err)
	}

	if generatorCalled {
		t.Error("LLM generator was called despite FailOnSecrets triggering an error!")
	}
}

type mockCustomScanner struct {
	called bool
}

func (m *mockCustomScanner) ScanAndSanitize(ctx context.Context, commits []github.CommitDetail) ([]github.CommitDetail, scanner.ScanResult, error) {
	m.called = true
	return commits, scanner.ScanResult{TotalLeaks: 0}, nil
}

func TestDefineSummarizeCommitsFlow_WithSecretScanner_CustomMock(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)

	mockRepo := &mockGithubRepository{
		commits: []github.CommitDetail{
			{
				SHA:     "1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567",
				Author:  github.CommitAuthor{Name: "Developer", Date: time.Now()},
				Message: "Clean commit",
			},
		},
	}

	mockScanner := &mockCustomScanner{}
	flow := DefineSummarizeCommitsFlow(g, mockRepo,
		WithSummaryGenerator(func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
			return "Summary", nil
		}),
		WithSecretScanner(mockScanner),
	)

	_, err := flow.Run(ctx, RepoCommitInput{
		Repo:        "owner/repo",
		StartDate:   "2026-10-15",
		EndDate:     "2026-10-15",
		SummaryMode: "short",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !mockScanner.called {
		t.Error("custom secret scanner was not called during flow execution")
	}
}

func TestDefineSummarizeCommitsFlow_WithGHRepository(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)

	mockGHRepo := &mockGithubRepository{
		commits: []github.CommitDetail{
			{
				SHA:     "gh1234567890abcdef1234567890abcdef1234",
				Author:  github.CommitAuthor{Name: "GH Developer", Date: time.Now()},
				Message: "feat: implemented via github-cli",
				Files: []github.FileChange{
					{
						Filename: "cli.go",
						Status:   "modified",
						Patch:    "@@ -1,1 +1,2 @@\n+gh cli",
					},
				},
			},
		},
	}

	mockGenerator := func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
		return "Summary generated using GH CLI commits.", nil
	}

	flow := DefineSummarizeCommitsFlow(g, nil,
		WithGHRepository(mockGHRepo),
		WithSummaryGenerator(mockGenerator),
	)

	output, err := flow.Run(ctx, RepoCommitInput{
		Repo:        "owner/repo",
		SourceType:  "gh",
		Branch:      "main",
		StartDate:   "2026-10-20",
		EndDate:     "2026-10-20",
		SummaryMode: "short",
	})
	if err != nil {
		t.Fatalf("unexpected flow error: %v", err)
	}

	if output.CommitCount != 1 {
		t.Errorf("expected 1 commit, got %d", output.CommitCount)
	}
	if mockGHRepo.lastRepo != "owner/repo" {
		t.Errorf("expected repo owner/repo, got %q", mockGHRepo.lastRepo)
	}
}

func TestRepoCommitInput_IsGH(t *testing.T) {
	tests := []struct {
		sourceType string
		expected   bool
	}{
		{"gh", true},
		{"GH", true},
		{"cli", true},
		{"CLI", true},
		{"github-cli", true},
		{"remote", false},
		{"local", false},
		{"", false},
	}
	for _, tc := range tests {
		input := RepoCommitInput{SourceType: tc.sourceType}
		if got := input.IsGH(); got != tc.expected {
			t.Errorf("IsGH() for %q = %v, expected %v", tc.sourceType, got, tc.expected)
		}
	}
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


