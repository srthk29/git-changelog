package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/srthk29/git-changelog/github"
)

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

	t.Run("detailed mode with all 5 change request requirements", func(t *testing.T) {
		prompt := BuildSummaryPrompt("srthk29/RSSGenkitWorkflow", "main", "2026-10-12", "2026-10-14", "detailed", commits)

		// 1. Must include 3-4 bullet point TLDR at the top
		if !strings.Contains(prompt, "### TL;DR") {
			t.Errorf("expected prompt to require '### TL;DR' at top, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "3 to 4") && !strings.Contains(prompt, "3-4") {
			t.Errorf("expected prompt to specify 3-4 bullet points for TLDR, got:\n%s", prompt)
		}

		// 2. Must include Plain English Overview below TLDR
		if !strings.Contains(prompt, "### Plain English Overview") {
			t.Errorf("expected prompt to require '### Plain English Overview', got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "plain English") {
			t.Errorf("expected prompt to require plain English summary, got:\n%s", prompt)
		}

		// 3. Must include code changes
		if !strings.Contains(prompt, "MANDATORY CODE CHANGES") && !strings.Contains(prompt, "CODE CHANGES") {
			t.Errorf("expected prompt to require code changes, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "code snippets or diff blocks") {
			t.Errorf("expected prompt to specify code snippets or diff blocks, got:\n%s", prompt)
		}

		// 4. Must link commit IDs to GitHub page
		if !strings.Contains(prompt, "https://github.com/srthk29/RSSGenkitWorkflow/commit/<sha>") {
			t.Errorf("expected prompt to specify exact commit URL pattern, got:\n%s", prompt)
		}

		// 5. Must include resume bullet points section reflecting senior engineer criteria
		if !strings.Contains(prompt, "### Resume Bullet Points (Senior Engineer Impact)") {
			t.Errorf("expected prompt to require resume section, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "Google X-Y-Z formula") {
			t.Errorf("expected prompt to specify Google X-Y-Z formula for resume bullet points, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "**[Action Verb + Technical Domain]**") {
			t.Errorf("expected prompt to specify bolded action verb hook, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "Anti-Hallucination for Metrics") {
			t.Errorf("expected prompt to require anti-hallucination metric rule, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "ZERO FILE PATHS") {
			t.Errorf("expected prompt to instruct ZERO FILE PATHS for resume bullet points, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "STAR Format") {
			t.Errorf("expected prompt to require STAR Format in resume section, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "CARL Format") {
			t.Errorf("expected prompt to require CARL Format in resume section, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "LIST FORMATTING MANDATE") {
			t.Errorf("expected prompt to include LIST FORMATTING MANDATE, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "ordered list (1., 2., 3., 4.)") {
			t.Errorf("expected prompt to require ordered list for TL;DR, got:\n%s", prompt)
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

	t.Run("short mode includes commit link requirement, plain english overview, and resume bullet points", func(t *testing.T) {
		prompt := BuildSummaryPrompt("srthk29/RSSGenkitWorkflow", "", "2026-10-12", "2026-10-12", "short", commits)

		if !strings.Contains(prompt, "executive summary") {
			t.Errorf("expected executive summary instruction in short mode, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "### Plain English Overview") {
			t.Errorf("expected prompt to require '### Plain English Overview' in short mode, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "plain English") {
			t.Errorf("expected plain English mention in short mode prompt, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "### Resume Bullet Points (Senior Engineer Impact)") {
			t.Errorf("expected resume bullet points in short mode prompt, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "ZERO FILE PATHS") {
			t.Errorf("expected ZERO FILE PATHS instruction in short mode prompt, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "STAR Format") {
			t.Errorf("expected STAR Format in short mode prompt, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "CARL Format") {
			t.Errorf("expected CARL Format in short mode prompt, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "ORDERED LISTS ONLY") {
			t.Errorf("expected ORDERED LISTS ONLY instruction in short mode prompt, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "Google X-Y-Z formula") {
			t.Errorf("expected Google X-Y-Z formula in short mode prompt, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "https://github.com/srthk29/RSSGenkitWorkflow/commit/<sha>") {
			t.Errorf("expected commit link requirement in short mode, got:\n%s", prompt)
		}
		if !strings.Contains(prompt, "on 2026-10-12") {
			t.Errorf("expected single date formatting, got:\n%s", prompt)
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
		fixedTime := time.Date(2026, time.October, 31, 14, 30, 22, 0, time.UTC)
		if got := GenerateCommitSummaryFilename("short", "", "2026-10-12", "2026-10-12", fixedTime); got != "commits_short_2026-10-12_143022.md" {
			t.Errorf("expected 'commits_short_2026-10-12_143022.md', got %q", got)
		}
		if got := GenerateCommitSummaryFilename("detailed", "feature/fast-gc", "2026-10-12", "2026-10-15", fixedTime); got != "commits_detailed_feature_fast-gc_2026-10-12_to_2026-10-15_143022.md" {
			t.Errorf("expected 'commits_detailed_feature_fast-gc_2026-10-12_to_2026-10-15_143022.md', got %q", got)
		}
		if got := GenerateAnalysisSummaryFilename("detailed", "cli.go", "2026-10-31", fixedTime); got != "analysis_detailed_cli.go_2026-10-31_143022.md" {
			t.Errorf("expected 'analysis_detailed_cli.go_2026-10-31_143022.md', got %q", got)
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
		got := FormatRepoDesc("/Users/test/code/golang/MyProject", "main")
		expected := "MyProject (branch: main)"
		if got != expected {
			t.Errorf("expected %q, got %q", expected, got)
		}
	})

	t.Run("DefaultSummaryOutputDir and ExtractUserAndRepo", func(t *testing.T) {
		fixedTime := time.Date(2026, time.October, 28, 14, 0, 0, 0, time.UTC)
		dir := DefaultSummaryOutputDir("srthk29/RSSGenkitWorkflow", fixedTime)
		expected := filepath.Join("report", "2026", "october", "srthk29", "RSSGenkitWorkflow")
		if dir != expected {
			t.Errorf("expected %q, got %q", expected, dir)
		}

		user, repo := ExtractUserAndRepo("srthk29/RSSGenkitWorkflow")
		if user != "srthk29" || repo != "RSSGenkitWorkflow" {
			t.Errorf("expected user srthk29, repo RSSGenkitWorkflow, got %s, %s", user, repo)
		}

		userLocal, repoLocal := ExtractUserAndRepo("/Users/test/code/golang/MyProject")
		if repoLocal != "MyProject" {
			t.Errorf("expected repo MyProject, got %s", repoLocal)
		}
		if userLocal == "" {
			t.Errorf("expected non-empty userLocal")
		}
	})

	t.Run("DefaultAnalysisOutputDir", func(t *testing.T) {
		t.Setenv("USER", "testuser")
		fixedTime := time.Date(2026, time.October, 28, 14, 0, 0, 0, time.UTC)
		origFinder := gitRootFinder
		defer func() { gitRootFinder = origFinder }()

		// Standalone
		gitRootFinder = func(path string) string { return "" }
		dir := DefaultAnalysisOutputDir("/tmp/somefile.go", fixedTime)
		expected := filepath.Join("report", "2026", "october", "standalone", "analysis")
		if dir != expected {
			t.Errorf("expected %q, got %q", expected, dir)
		}

		// Inside git repo
		gitRootFinder = func(path string) string { return "/Users/test/code/golang/MyProject" }
		dirGit := DefaultAnalysisOutputDir("scanner/rules.go", fixedTime)
		expectedGit := filepath.Join("report", "2026", "october", "testuser", "MyProject", "analysis")
		if dirGit != expectedGit {
			t.Errorf("expected %q, got %q", expectedGit, dirGit)
		}

		origRemoteOwner := gitRemoteOwnerFinder
		defer func() { gitRemoteOwnerFinder = origRemoteOwner }()
		gitRootFinder = func(path string) string { return "/Users/test/Documents/code/golang/feed-pipeline" }
		gitRemoteOwnerFinder = func(dir string) string { return "srthk29" }
		realPath := "/Users/test/Documents/code/golang/feed-pipeline/internal/youtube/youtube.go"
		dirReal := DefaultAnalysisOutputDir(realPath, fixedTime)
		expectedReal := filepath.Join("report", "2026", "october", "srthk29", "feed-pipeline", "analysis")
		if dirReal != expectedReal {
			t.Errorf("expected %q, got %q", expectedReal, dirReal)
		}
		gitRootFinder = origFinder
		gitRemoteOwnerFinder = origRemoteOwner
	})
}

func TestGenerateFeatureFlowFilename(t *testing.T) {
	fixedTime := time.Date(2026, time.November, 17, 15, 30, 45, 0, time.UTC)
	filename := GenerateFeatureFlowFilename("cmd/api/order_handler.go", "detailed", fixedTime)
	expected := "feature_flow_order_handler_detailed_2026-11-17_153045.md"
	if filename != expected {
		t.Errorf("expected %q, got %q", expected, filename)
	}

	shortFilename := GenerateFeatureFlowFilename("main.go", "short", fixedTime)
	expectedShort := "feature_flow_main_short_2026-11-17_153045.md"
	if shortFilename != expectedShort {
		t.Errorf("expected %q, got %q", expectedShort, shortFilename)
	}
}

func TestBuildFeatureFlowPrompt(t *testing.T) {
	files := []SourceFile{
		{Path: "cmd/api/handler.go", Content: "package main\nfunc Handle() {}", Size: 30},
		{Path: "service/order.go", Content: "package service\nfunc Process() {}", Size: 35},
	}
	callGraph := map[string][]string{
		"cmd/api/handler.go": {"service/order.go"},
	}

	prompt := BuildFeatureFlowPrompt("example/shop", "main", "cmd/api/handler.go", "github.com/example/shop", "detailed", callGraph, files)

	requiredSections := []string{
		"### TL;DR",
		"### Plain English Overview",
		"### End-to-End Execution Flow",
		"```mermaid",
		"### Layer-by-Layer Architectural Breakdown",
		"### Error Handling & Reliability Strategy",
		"### Implementation Highlights",
		"### Resume Bullet Points (Senior Engineer Impact)",
		"cmd/api/handler.go -> service/order.go",
	}

	for _, sec := range requiredSections {
		if !strings.Contains(prompt, sec) {
			t.Errorf("prompt missing required section: %q", sec)
		}
	}
	if !strings.Contains(prompt, "ZERO FILE PATHS") {
		t.Errorf("expected feature flow prompt to instruct ZERO FILE PATHS for resume bullet points, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "STAR Format") || !strings.Contains(prompt, "CARL Format") {
		t.Errorf("expected feature flow prompt to instruct STAR and CARL formats")
	}
	if !strings.Contains(prompt, "LIST FORMATTING MANDATE") {
		t.Errorf("expected feature flow prompt to instruct LIST FORMATTING MANDATE")
	}

	shortPrompt := BuildFeatureFlowPrompt("example/shop", "main", "cmd/api/handler.go", "github.com/example/shop", "short", callGraph, files)
	if !strings.Contains(shortPrompt, "ZERO FILE PATHS") {
		t.Errorf("expected short feature flow prompt to instruct ZERO FILE PATHS, got:\n%s", shortPrompt)
	}
	if !strings.Contains(shortPrompt, "STAR Format") || !strings.Contains(shortPrompt, "CARL Format") {
		t.Errorf("expected short feature flow prompt to instruct STAR and CARL formats")
	}
	if !strings.Contains(shortPrompt, "ORDERED LISTS ONLY") {
		t.Errorf("expected short feature flow prompt to instruct ORDERED LISTS ONLY")
	}
}
