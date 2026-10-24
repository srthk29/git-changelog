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


