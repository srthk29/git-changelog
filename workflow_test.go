package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/srthk29/git-changelog/github"
	"github.com/srthk29/git-changelog/scanner"
	"google.golang.org/genai"

	"github.com/firebase/genkit/go/genkit"
)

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

func TestDefineSummarizeCommitsFlow_Validation(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)
	mockRepo := &mockGithubRepository{}
	flow := DefineSummarizeCommitsFlow(g, mockRepo)

	tests := []struct {
		name        string
		input       RepoCommitInput
		errContains string
	}{
		{
			name: "missing repo",
			input: RepoCommitInput{
				Repo:      "",
				StartDate: "2026-03-10",
			},
			errContains: "compulsory input 'repo' must be in 'owner/repo' format",
		},
		{
			name: "invalid repo format (no slash)",
			input: RepoCommitInput{
				Repo:      "justrepo",
				StartDate: "2026-03-10",
			},
			errContains: "compulsory input 'repo' must be in 'owner/repo' format",
		},
		{
			name: "missing startDate",
			input: RepoCommitInput{
				Repo:      "owner/repo",
				StartDate: "",
			},
			errContains: "compulsory input 'startDate' cannot be empty",
		},
		{
			name: "invalid date format",
			input: RepoCommitInput{
				Repo:      "owner/repo",
				StartDate: "10-03-2026",
			},
			errContains: "YYYY-MM-DD",
		},
		{
			name: "startDate after endDate",
			input: RepoCommitInput{
				Repo:      "owner/repo",
				StartDate: "2026-03-15",
				EndDate:   "2026-03-10",
			},
			errContains: "cannot be after endDate",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := flow.Run(ctx, tc.input)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.errContains)
			}
			if !strings.Contains(err.Error(), tc.errContains) {
				t.Errorf("expected error %q to contain %q", err.Error(), tc.errContains)
			}
		})
	}
}

func TestDefineSummarizeCommitsFlow_NoCommits(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)
	mockRepo := &mockGithubRepository{commits: []github.CommitDetail{}}
	flow := DefineSummarizeCommitsFlow(g, mockRepo)

	output, err := flow.Run(ctx, RepoCommitInput{
		Repo:      "owner/repo",
		StartDate: "2026-03-10",
		EndDate:   "2026-03-10",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if output.CommitCount != 0 {
		t.Errorf("expected CommitCount 0, got %d", output.CommitCount)
	}
	expectedMsg := "No commits found on this date."
	if output.Summary != expectedMsg {
		t.Errorf("expected summary %q, got %q", expectedMsg, output.Summary)
	}
	if output.StartDate != "2026-03-10" || output.EndDate != "2026-03-10" {
		t.Errorf("expected dates preserved, got start=%s end=%s", output.StartDate, output.EndDate)
	}
}

func TestDefineSummarizeCommitsFlow_WithBranch(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)
	mockRepo := &mockGithubRepository{commits: []github.CommitDetail{}}
	flow := DefineSummarizeCommitsFlow(g, mockRepo)

	output, err := flow.Run(ctx, RepoCommitInput{
		Repo:      "owner/repo",
		Branch:    "feature/my-branch",
		StartDate: "2026-03-10",
		EndDate:   "2026-03-10",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if mockRepo.lastBranch != "feature/my-branch" {
		t.Errorf("expected mockRepo lastBranch 'feature/my-branch', got %q", mockRepo.lastBranch)
	}
	if mockRepo.lastRepo != "owner/repo" {
		t.Errorf("expected mockRepo lastRepo 'owner/repo', got %q", mockRepo.lastRepo)
	}
	if output.Branch != "feature/my-branch" {
		t.Errorf("expected output.Branch 'feature/my-branch', got %q", output.Branch)
	}
	loc := GetTimezoneLocation("")
	expectedDate, _ := time.ParseInLocation("2006-01-02", "2026-03-10", loc)
	if !mockRepo.lastSince.Equal(expectedDate.UTC()) {
		t.Errorf("expected mockRepo lastSince %v, got %v", expectedDate.UTC(), mockRepo.lastSince)
	}
}

func TestDefineSummarizeCommitsFlow_DateRange(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)
	mockRepo := &mockGithubRepository{commits: []github.CommitDetail{}}
	flow := DefineSummarizeCommitsFlow(g, mockRepo)

	output, err := flow.Run(ctx, RepoCommitInput{
		Repo:      "owner/repo",
		StartDate: "2026-03-10",
		EndDate:   "2026-03-15",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if output.CommitCount != 0 {
		t.Errorf("expected CommitCount 0, got %d", output.CommitCount)
	}
	expectedMsg := "No commits found in the date range 2026-03-10 to 2026-03-15."
	if output.Summary != expectedMsg {
		t.Errorf("expected summary %q, got %q", expectedMsg, output.Summary)
	}

	loc := GetTimezoneLocation("")
	expectedSince, _ := time.ParseInLocation("2006-01-02", "2026-03-10", loc)
	expectedUntilDate, _ := time.ParseInLocation("2006-01-02", "2026-03-15", loc)
	expectedUntil := expectedUntilDate.Add(24*time.Hour - time.Second).UTC()

	if !mockRepo.lastSince.Equal(expectedSince.UTC()) {
		t.Errorf("expected mockRepo lastSince %v, got %v", expectedSince.UTC(), mockRepo.lastSince)
	}
	if !mockRepo.lastUntil.Equal(expectedUntil) {
		t.Errorf("expected mockRepo lastUntil %v, got %v", expectedUntil, mockRepo.lastUntil)
	}
	if output.StartDate != "2026-03-10" || output.EndDate != "2026-03-15" {
		t.Errorf("expected output dates 2026-03-10 to 2026-03-15, got %s to %s", output.StartDate, output.EndDate)
	}
}

func TestDefineSummarizeCommitsFlow_DefaultEndDate(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)
	mockRepo := &mockGithubRepository{commits: []github.CommitDetail{}}
	flow := DefineSummarizeCommitsFlow(g, mockRepo)

	output, err := flow.Run(ctx, RepoCommitInput{
		Repo:      "owner/repo",
		StartDate: "2026-03-10",
		// EndDate omitted: should default to current date
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	loc := GetTimezoneLocation("")
	expectedEndDate := time.Now().In(loc).Format("2006-01-02")
	if output.EndDate != expectedEndDate {
		t.Errorf("expected defaulted EndDate %q, got %q", expectedEndDate, output.EndDate)
	}
	if output.StartDate != "2026-03-10" {
		t.Errorf("expected StartDate '2026-03-10', got %q", output.StartDate)
	}

	expectedSince, _ := time.ParseInLocation("2006-01-02", "2026-03-10", loc)
	expectedUntilDate, _ := time.ParseInLocation("2006-01-02", expectedEndDate, loc)
	expectedUntil := expectedUntilDate.Add(24*time.Hour - time.Second).UTC()

	if !mockRepo.lastSince.Equal(expectedSince.UTC()) {
		t.Errorf("expected mockRepo lastSince %v, got %v", expectedSince.UTC(), mockRepo.lastSince)
	}
	if !mockRepo.lastUntil.Equal(expectedUntil) {
		t.Errorf("expected mockRepo lastUntil %v, got %v", expectedUntil, mockRepo.lastUntil)
	}
}

func TestDefineSummarizeCommitsFlow_DateRangeWithBranch(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)
	mockRepo := &mockGithubRepository{commits: []github.CommitDetail{}}
	flow := DefineSummarizeCommitsFlow(g, mockRepo)

	output, err := flow.Run(ctx, RepoCommitInput{
		Repo:      "golang/go",
		Branch:    "dev.boringcrypto",
		StartDate: "2026-03-10",
		EndDate:   "2026-03-12",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if mockRepo.lastBranch != "dev.boringcrypto" {
		t.Errorf("expected branch dev.boringcrypto, got %q", mockRepo.lastBranch)
	}
	if mockRepo.lastRepo != "golang/go" {
		t.Errorf("expected repo golang/go, got %q", mockRepo.lastRepo)
	}
	if output.Branch != "dev.boringcrypto" {
		t.Errorf("expected output branch dev.boringcrypto, got %q", output.Branch)
	}

	loc := GetTimezoneLocation("")
	expectedSince, _ := time.ParseInLocation("2006-01-02", "2026-03-10", loc)
	expectedUntilDate, _ := time.ParseInLocation("2006-01-02", "2026-03-12", loc)
	expectedUntil := expectedUntilDate.Add(24*time.Hour - time.Second).UTC()

	if !mockRepo.lastSince.Equal(expectedSince.UTC()) {
		t.Errorf("expected lastSince %v, got %v", expectedSince.UTC(), mockRepo.lastSince)
	}
	if !mockRepo.lastUntil.Equal(expectedUntil) {
		t.Errorf("expected lastUntil %v, got %v", expectedUntil, mockRepo.lastUntil)
	}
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
	expectedDir := DefaultSummaryOutputDir("owner/repo")
	if filepath.Dir(output.SavedFilePath) != expectedDir {
		t.Errorf("expected SavedFilePath in %q, got %q", expectedDir, output.SavedFilePath)
	}
	if !strings.HasPrefix(filepath.Base(output.SavedFilePath), "commits_detailed_main_2026-10-15_") || !strings.HasSuffix(output.SavedFilePath, ".md") {
		t.Errorf("expected SavedFilePath format 'commits_detailed_main_2026-10-15_*.md', got %q", output.SavedFilePath)
	}
	if capturedWrittenFile != output.SavedFilePath {
		t.Errorf("expected written file %q, got %q", output.SavedFilePath, capturedWrittenFile)
	}
	if string(capturedWrittenData) != output.Summary {
		t.Errorf("expected written data to match output.Summary")
	}

	// Verify metadata header
	for _, expectedHeader := range []string{
		"**Analysis Metadata**",
		"- **Date:**",
		"- **LLM Model Name:** Gemini",
		"- **Thinking Tokens:** None",
		"- **Repository:** owner/repo",
		"- **Branch:** main",
		"- **Date Range:** 2026-10-15 to 2026-10-15",
		"- **Commit Count:** 1 commit(s)",
		"- **Summary Mode:** Detailed",
		"- **Security Scan:** Clean (0 secrets detected)",
	} {
		if !strings.Contains(output.Summary, expectedHeader) {
			t.Errorf("expected output.Summary to contain metadata header %q, got: %s", expectedHeader, output.Summary)
		}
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
	expectedDir := DefaultSummaryOutputDir(validGitDir)
	if filepath.Dir(output.SavedFilePath) != expectedDir {
		t.Errorf("expected SavedFilePath in %q, got %q", expectedDir, output.SavedFilePath)
	}
	if !strings.HasPrefix(filepath.Base(output.SavedFilePath), "commits_detailed_feature_local-fetch_2026-10-15_") || !strings.HasSuffix(output.SavedFilePath, ".md") {
		t.Errorf("expected SavedFilePath format 'commits_detailed_feature_local-fetch_2026-10-15_*.md', got %q", output.SavedFilePath)
	}
	if writtenFile != output.SavedFilePath {
		t.Errorf("expected written filename %q, got %q", output.SavedFilePath, writtenFile)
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

func TestDefineSummarizeCommitsFlow_OutputDirAndProgress(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)

	mockRepo := &mockGithubRepository{
		commits: []github.CommitDetail{
			{
				SHA:     "commit1234567890",
				Author:  github.CommitAuthor{Name: "Alice"},
				Message: "Add awesome feature",
			},
		},
	}

	var capturedPath string
	mockWriter := func(filename string, data []byte, perm os.FileMode) error {
		capturedPath = filename
		return nil
	}

	mockGenerator := func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
		return "Summary text", nil
	}

	type reporterCall struct {
		method string
		msg    string
	}
	var calls []reporterCall
	mockReporter := &testReporter{
		onCall: func(method, msg string) {
			calls = append(calls, reporterCall{method: method, msg: msg})
		},
	}

	flow := DefineSummarizeCommitsFlow(g, mockRepo,
		WithSummaryGenerator(mockGenerator),
		WithFileWriter(mockWriter),
		WithProgressReporter(mockReporter),
	)

	tempDir := t.TempDir()
	nestedOutDir := filepath.Join(tempDir, "reports", "nested")

	out, err := flow.Run(ctx, RepoCommitInput{
		Repo:        "owner/repo",
		StartDate:   "2026-10-15",
		EndDate:     "2026-10-15",
		SummaryMode: "short",
		WriteToFile: true,
		OutputDir:   nestedOutDir,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if filepath.Dir(out.SavedFilePath) != nestedOutDir {
		t.Errorf("expected SavedFilePath in %q, got %q", nestedOutDir, out.SavedFilePath)
	}
	if !strings.HasPrefix(filepath.Base(out.SavedFilePath), "commits_short_2026-10-15_") || !strings.HasSuffix(out.SavedFilePath, ".md") {
		t.Errorf("expected SavedFilePath format 'commits_short_2026-10-15_*.md', got %q", out.SavedFilePath)
	}
	if capturedPath != out.SavedFilePath {
		t.Errorf("expected capturedPath %q, got %q", out.SavedFilePath, capturedPath)
	}

	// Verify progress reporter received calls
	if len(calls) == 0 {
		t.Errorf("expected progress reporter to record calls")
	}
}

type testReporter struct {
	onCall func(method, msg string)
}

func (r *testReporter) Start(msg string)   { r.onCall("Start", msg) }
func (r *testReporter) Update(msg string)  { r.onCall("Update", msg) }
func (r *testReporter) Success(msg string) { r.onCall("Success", msg) }
func (r *testReporter) Fail(msg string)    { r.onCall("Fail", msg) }
func (r *testReporter) Stop()              { r.onCall("Stop", "") }


func TestDefineSummarizeCommitsFlow_FeatureTrace(t *testing.T) {
	tempDir := t.TempDir()

	goMod := `module example.com/testflow

go 1.22
`
	mainGo := `package main

import "example.com/testflow/service"

func main() {
	service.DoWork()
}
`
	serviceGo := `package service

func DoWork() {}
`
	if err := os.WriteFile(filepath.Join(tempDir, "go.mod"), []byte(goMod), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "main.go"), []byte(mainGo), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tempDir, "service"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "service", "service.go"), []byte(serviceGo), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	g := genkit.Init(ctx)

	var capturedPrompt string
	mockGenerator := func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
		capturedPrompt = prompt
		return "Generated feature architecture flow summary", nil
	}

	var writtenContent string
	mockWriter := func(filename string, data []byte, perm os.FileMode) error {
		writtenContent = string(data)
		return nil
	}

	flow := DefineSummarizeCommitsFlow(g, &mockGithubRepository{},
		WithSummaryGenerator(mockGenerator),
		WithFileWriter(mockWriter),
	)

	out, err := flow.Run(ctx, RepoCommitInput{
		Repo:        tempDir,
		SourceType:  "local",
		EntryFile:   "main.go",
		SummaryMode: "detailed",
		WriteToFile: true,
		OutputDir:   tempDir,
	})
	if err != nil {
		t.Fatalf("flow.Run failed: %v", err)
	}

	if !out.IsFileAnalysis {
		t.Errorf("expected out.IsFileAnalysis = true")
	}
	if out.FileCount != 2 {
		t.Errorf("expected 2 files, got %d", out.FileCount)
	}
	if len(out.MatchedFiles) != 2 {
		t.Errorf("expected 2 MatchedFiles, got %d", len(out.MatchedFiles))
	}
	if !strings.Contains(capturedPrompt, "Feature Trace Target: main.go") {
		t.Errorf("expected prompt to contain Feature Trace Target")
	}
	if !strings.Contains(capturedPrompt, "```mermaid") {
		t.Errorf("expected prompt to mandate Mermaid diagram")
	}
	if !strings.Contains(out.Summary, "**Feature Flow Architecture Metadata**") {
		t.Errorf("expected summary to contain Feature Flow Architecture Metadata header")
	}
	if !strings.HasPrefix(filepath.Base(out.SavedFilePath), "feature_flow_main_detailed_") {
		t.Errorf("expected SavedFilePath prefix 'feature_flow_main_detailed_', got %s", filepath.Base(out.SavedFilePath))
	}
	if writtenContent == "" {
		t.Errorf("expected writtenContent to not be empty")
	}
}

func TestDefineSummarizeCommitsFlow_FeatureTrace_WithInteractivePrompter(t *testing.T) {
	tempDir := t.TempDir()

	goMod := `module example.com/prompterflow
go 1.22
`
	entryGo := `package main
func main() {}
`
	if err := os.WriteFile(filepath.Join(tempDir, "go.mod"), []byte(goMod), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "main.go"), []byte(entryGo), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	g := genkit.Init(ctx)

	mockGenerator := func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
		return "Generated summary from prompter", nil
	}

	var writtenFilename string
	var writtenData string
	mockWriter := func(filename string, data []byte, perm os.FileMode) error {
		writtenFilename = filename
		writtenData = string(data)
		return nil
	}

	mockPrompter := func(repo, branch, startDate, endDate string, fileCount int) (UserPreferences, error) {
		return UserPreferences{
			SummaryMode: "detailed",
			WriteToFile: true,
			Filename:    "custom_feature_report.md",
			OutputDir:   tempDir,
		}, nil
	}

	flow := DefineSummarizeCommitsFlow(g, &mockGithubRepository{},
		WithSummaryGenerator(mockGenerator),
		WithFileWriter(mockWriter),
		WithFeaturePreferencePrompter(mockPrompter),
	)

	// In interactive mode, SummaryMode and WriteToFile are empty / false initially
	out, err := flow.Run(ctx, RepoCommitInput{
		Repo:        tempDir,
		SourceType:  "local",
		EntryFile:   "main.go",
		SummaryMode: "",
		WriteToFile: false,
	})
	if err != nil {
		t.Fatalf("flow.Run failed: %v", err)
	}

	expectedSavedPath := filepath.Join(tempDir, "custom_feature_report.md")
	if out.SavedFilePath != expectedSavedPath {
		t.Errorf("expected out.SavedFilePath = %q, got %q", expectedSavedPath, out.SavedFilePath)
	}
	if writtenFilename != expectedSavedPath {
		t.Errorf("expected writtenFilename = %q, got %q", expectedSavedPath, writtenFilename)
	}
	if !strings.Contains(writtenData, "Generated summary from prompter") {
		t.Errorf("writtenData missing expected summary")
	}
}

func TestDefineSummarizeCommitsFlow_FeatureTrace_WithCallGraphTracer(t *testing.T) {
	tempDir := t.TempDir()

	goMod := `module example.com/cgflow
go 1.22
`
	entryGo := `package main
import "example.com/cgflow/svc"
func main() {
	svc.Run()
}
`
	svcGo := `package svc
func Run() {}
`
	unusedGo := `package unused
func Unrelated() {}
`
	if err := os.WriteFile(filepath.Join(tempDir, "go.mod"), []byte(goMod), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "main.go"), []byte(entryGo), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tempDir, "svc"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "svc", "svc.go"), []byte(svcGo), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tempDir, "unused"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "unused", "unused.go"), []byte(unusedGo), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	g := genkit.Init(ctx)

	mockGenerator := func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
		return "CallGraph traced summary", nil
	}

	flow := DefineSummarizeCommitsFlow(g, &mockGithubRepository{},
		WithSummaryGenerator(mockGenerator),
	)

	out, err := flow.Run(ctx, RepoCommitInput{
		Repo:        tempDir,
		SourceType:  "local",
		EntryFile:   "main.go",
		TracerMode:  "callgraph",
		SummaryMode: "short",
	})
	if err != nil {
		t.Fatalf("flow.Run failed: %v", err)
	}

	matched := make(map[string]bool)
	for _, f := range out.MatchedFiles {
		matched[f] = true
	}

	if !matched["main.go"] {
		t.Errorf("expected main.go in matched files")
	}
	if !matched["svc/svc.go"] {
		t.Errorf("expected svc/svc.go in matched files")
	}
	if matched["unused/unused.go"] {
		t.Errorf("unused/unused.go should NOT be matched in callgraph trace")
	}
}

func TestDefineSummarizeCommitsFlow_ModelAndFallbackModelPropagation(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)

	var capturedMeta *GenerationMeta
	mockGenerator := func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
		capturedMeta = GenMetaFromContext(ctx)
		return "Model propagation summary", nil
	}

	mockRepo := &mockGithubRepository{
		commits: []github.CommitDetail{
			{
				SHA:     "1234567890abcdef",
				Author:  github.CommitAuthor{Name: "Dev", Date: time.Now()},
				Message: "feat: model propagation",
				Files:   []github.FileChange{{Filename: "main.go", Patch: "+func main() {}"}},
			},
		},
	}

	flow := DefineSummarizeCommitsFlow(g, mockRepo,
		WithSummaryGenerator(mockGenerator),
	)

	out, err := flow.Run(ctx, RepoCommitInput{
		Repo:          "owner/repo",
		StartDate:     "2026-10-15",
		EndDate:       "2026-10-15",
		Model:         "gemini-2.5-pro",
		FallbackModel: "gemini-2.5-flash-lite",
		SummaryMode:   "short",
	})
	if err != nil {
		t.Fatalf("unexpected flow error: %v", err)
	}

	if capturedMeta == nil {
		t.Fatalf("expected GenMeta to be passed in context")
	}
	if capturedMeta.ModelName != "googleai/gemini-2.5-pro" {
		t.Errorf("expected ModelName 'googleai/gemini-2.5-pro', got %q", capturedMeta.ModelName)
	}
	if capturedMeta.FallbackModel != "googleai/gemini-2.5-flash-lite" {
		t.Errorf("expected FallbackModel 'googleai/gemini-2.5-flash-lite', got %q", capturedMeta.FallbackModel)
	}

	expectedHeader := "- **LLM Model Name:** Gemini (googleai/gemini-2.5-pro)"
	if !strings.Contains(out.Summary, expectedHeader) {
		t.Errorf("expected output summary header to contain %q, got:\n%s", expectedHeader, out.Summary)
	}
}

func TestDefaultGenerationContentConfig(t *testing.T) {
	cfg := DefaultGenerationContentConfig()
	if cfg == nil {
		t.Fatalf("expected non-nil GenerateContentConfig")
	}
	if cfg.Temperature == nil || *cfg.Temperature != 0.2 {
		t.Errorf("expected Temperature 0.2, got %v", cfg.Temperature)
	}
	if cfg.TopP == nil || *cfg.TopP != 0.85 {
		t.Errorf("expected TopP 0.85, got %v", cfg.TopP)
	}
	if cfg.TopK == nil || *cfg.TopK != 40.0 {
		t.Errorf("expected TopK 40.0, got %v", cfg.TopK)
	}
	if cfg.ThinkingConfig == nil {
		t.Fatalf("expected non-nil ThinkingConfig")
	}
	if cfg.ThinkingConfig.ThinkingLevel != genai.ThinkingLevelMedium {
		t.Errorf("expected ThinkingLevelMedium, got %v", cfg.ThinkingConfig.ThinkingLevel)
	}
	if !cfg.ThinkingConfig.IncludeThoughts {
		t.Errorf("expected IncludeThoughts true")
	}
}
