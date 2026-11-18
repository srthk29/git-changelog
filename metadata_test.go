package main

import (
	"context"
	"strings"
	"testing"

	"github.com/srthk29/git-changelog/github"
)

func TestFormatThinkingTokens(t *testing.T) {
	if got := FormatThinkingTokens(0); got != "None" {
		t.Errorf("expected 'None', got %q", got)
	}
	if got := FormatThinkingTokens(1234); got != "1234 tokens" {
		t.Errorf("expected '1234 tokens', got %q", got)
	}
}

func TestFormatSecurityScan(t *testing.T) {
	if got := FormatSecurityScan(0); got != "Clean (0 secrets detected)" {
		t.Errorf("expected 'Clean (0 secrets detected)', got %q", got)
	}
	if got := FormatSecurityScan(3); got != "Audited (3 secret(s) detected and redacted)" {
		t.Errorf("expected 'Audited (3 secret(s) detected and redacted)', got %q", got)
	}
}

func TestFormatFileNames(t *testing.T) {
	if got := FormatFileNames(nil, 5); got != "N/A" {
		t.Errorf("expected 'N/A', got %q", got)
	}
	files := []string{"a.go", "b.go", "c.go"}
	if got := FormatFileNames(files, 5); got != "a.go, b.go, c.go" {
		t.Errorf("unexpected output: %q", got)
	}
	many := []string{"1.go", "2.go", "3.go", "4.go"}
	if got := FormatFileNames(many, 2); got != "1.go, 2.go (and 2 more)" {
		t.Errorf("unexpected truncated output: %q", got)
	}
}

func TestDetectLanguages(t *testing.T) {
	if got := DetectLanguages(nil); got != "N/A" {
		t.Errorf("expected 'N/A', got %q", got)
	}
	files := []string{"main.go", "README.md", "app.py", "docker-compose.yml"}
	got := DetectLanguages(files)
	expectedSubstrings := []string{"Go (.go)", "Markdown (.md)", "Python (.py)", "YAML (.yml)"}
	for _, sub := range expectedSubstrings {
		if !strings.Contains(got, sub) {
			t.Errorf("expected %q in languages, got %q", sub, got)
		}
	}
}

func TestContextWithGenMeta(t *testing.T) {
	ctx := context.Background()
	if GenMetaFromContext(ctx) != nil {
		t.Errorf("expected nil GenMeta from empty context")
	}

	meta := &GenerationMeta{
		ThoughtsTokens: 500,
	}
	ctxWithMeta := ContextWithGenMeta(ctx, meta)
	retrieved := GenMetaFromContext(ctxWithMeta)
	if retrieved == nil {
		t.Fatalf("expected retrieved GenMeta not nil")
	}
	if retrieved.ThoughtsTokens != 500 {
		t.Errorf("mismatched GenMeta: %+v", retrieved)
	}
}

func TestBuildPathAnalysisMetadataHeader(t *testing.T) {
	// Mock git context runner
	origGit := gitContextDetector
	gitContextDetector = func(dir string) string {
		return "feat/analysis (commit abc1234)"
	}
	defer func() { gitContextDetector = origGit }()

	input := RepoCommitInput{
		Path:        "scanner/rules.go",
		Timezone:    "UTC",
		SummaryMode: "detailed",
	}
	files := []SourceFile{
		{Path: "scanner/rules.go", Content: "package scanner", Size: 1024},
		{Path: "scanner/scanner.go", Content: "package scanner", Size: 2048},
	}
	genMeta := &GenerationMeta{
		ThoughtsTokens: 420,
	}

	header := BuildPathAnalysisMetadataHeader(input, files, "detailed", 0, genMeta)

	requiredFields := []string{
		"**Analysis Metadata**",
		"- **Date:**",
		"- **LLM Model Name:** Gemini",
		"- **Thinking Tokens:** 420 tokens",
		"- **Directory:** scanner",
		"- **File(s):** rules.go, scanner.go",
		"- **Total Files & Size:** 2 file(s) (3.0 KB)",
		"- **Languages / File Types:** Go (.go)",
		"- **Summary Mode:** Detailed",
		"- **Security Scan:** Clean (0 secrets detected)",
		"- **Git Context:** feat/analysis (commit abc1234)",
		"---",
	}

	for _, field := range requiredFields {
		if !strings.Contains(header, field) {
			t.Errorf("header missing required field: %q\nFull Header:\n%s", field, header)
		}
	}
}

func TestBuildCommitSummaryMetadataHeader(t *testing.T) {
	input := RepoCommitInput{
		Repo:        "owner/repo",
		Branch:      "main",
		StartDate:   "2026-10-15",
		EndDate:     "2026-10-20",
		DayWindow:   "standard",
		Timezone:    "UTC",
		SummaryMode: "short",
	}
	commits := []github.CommitDetail{
		{
			SHA: "1234567890abcdef",
			Files: []github.FileChange{
				{Filename: "main.go", Patch: "@@ ... @@\n+func main() {}"},
				{Filename: "README.md", Patch: "@@ ... @@\n+# Docs"},
			},
		},
	}
	genMeta := &GenerationMeta{
		ThoughtsTokens: 0,
	}

	header := BuildCommitSummaryMetadataHeader(input, commits, "short", 2, genMeta)

	requiredFields := []string{
		"**Analysis Metadata**",
		"- **Date:**",
		"- **LLM Model Name:** Gemini",
		"- **Thinking Tokens:** None",
		"- **Repository:** owner/repo",
		"- **Branch:** main",
		"- **Date Range:** 2026-10-15 to 2026-10-20 (UTC, standard window)",
		"- **Commit Count:** 1 commit(s)",
		"- **Total Files & Diff Size:** 2 file(s) changed",
		"- **File(s):** main.go, README.md",
		"- **Languages / File Types:** Go (.go), Markdown (.md)",
		"- **Summary Mode:** Executive",
		"- **Security Scan:** Audited (2 secret(s) detected and redacted)",
		"---",
	}

	for _, field := range requiredFields {
		if !strings.Contains(header, field) {
			t.Errorf("header missing required field: %q\nFull Header:\n%s", field, header)
		}
	}
}

func TestBuildMetadataHeader_ExactModelName(t *testing.T) {
	input := RepoCommitInput{
		Repo:      "owner/repo",
		Branch:    "main",
		StartDate: "2026-10-15",
		EndDate:   "2026-10-15",
		Model:     "gemini-2.5-pro",
	}
	genMeta := &GenerationMeta{
		ModelName: "googleai/gemini-2.5-pro",
	}
	header := BuildCommitSummaryMetadataHeader(input, nil, "short", 0, genMeta)
	expectedModelLine := "- **LLM Model Name:** Gemini (googleai/gemini-2.5-pro)"
	if !strings.Contains(header, expectedModelLine) {
		t.Errorf("expected header to contain %q, got:\n%s", expectedModelLine, header)
	}
}

func TestBuildFeatureFlowMetadataHeader(t *testing.T) {
	input := RepoCommitInput{
		Repo:        "example/shop",
		Branch:      "main",
		EntryFile:   "cmd/api/handler.go",
		Timezone:    "UTC",
		SummaryMode: "detailed",
	}
	files := []SourceFile{
		{Path: "cmd/api/handler.go", Content: "package main", Size: 12},
		{Path: "service/order.go", Content: "package service", Size: 15},
	}
	genMeta := &GenerationMeta{
		ThoughtsTokens: 350,
	}

	header := BuildFeatureFlowMetadataHeader(input, files, "detailed", 0, genMeta)

	requiredFields := []string{
		"**Feature Flow Architecture Metadata**",
		"- **Date:**",
		"- **LLM Model Name:** Gemini",
		"- **Thinking Tokens:** 350 tokens",
		"- **Repository:** example/shop",
		"- **Branch:** main",
		"- **Entry-Point File:** cmd/api/handler.go",
		"- **Traced Files & Size:** 2 file(s)",
		"- **Summary Mode:** Detailed",
		"- **Security Scan:** Clean (0 secrets detected)",
		"---",
	}

	for _, field := range requiredFields {
		if !strings.Contains(header, field) {
			t.Errorf("header missing required field: %q\nFull Header:\n%s", field, header)
		}
	}
}
