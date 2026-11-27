package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/srthk29/git-changelog/scanner"
)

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
		if !strings.HasPrefix(prefs.Filename, "commits_detailed_2026-10-12_") || !strings.HasSuffix(prefs.Filename, ".md") {
			t.Errorf("expected filename matching 'commits_detailed_2026-10-12_*.md', got %q", prefs.Filename)
		}
		expectedOutputDir := DefaultSummaryOutputDir("owner/repo")
		if prefs.OutputDir != expectedOutputDir {
			t.Errorf("expected outputDir %q, got %q", expectedOutputDir, prefs.OutputDir)
		}
	})

	t.Run("programmatic input path analysis", func(t *testing.T) {
		input := RepoCommitInput{
			Path:        "scanner/rules.go",
			StartDate:   "2026-10-12",
			EndDate:     "2026-10-12",
			SummaryMode: "detailed",
			WriteToFile: true,
		}
		prefs, err := ResolvePreferences(ctx, input, 1, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.HasPrefix(prefs.Filename, "analysis_detailed_rules.go_2026-10-12_") || !strings.HasSuffix(prefs.Filename, ".md") {
			t.Errorf("expected filename matching 'analysis_detailed_rules.go_2026-10-12_*.md', got %q", prefs.Filename)
		}
		if !strings.HasSuffix(prefs.OutputDir, "analysis") {
			t.Errorf("expected outputDir ending with 'analysis', got %q", prefs.OutputDir)
		}
	})

	t.Run("programmatic input feature trace", func(t *testing.T) {
		input := RepoCommitInput{
			Repo:        "owner/repo",
			EntryFile:   "cmd/api/handler.go",
			SummaryMode: "detailed",
			WriteToFile: true,
		}
		prefs, err := ResolvePreferences(ctx, input, 3, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.HasPrefix(prefs.Filename, "feature_flow_handler_detailed_") || !strings.HasSuffix(prefs.Filename, ".md") {
			t.Errorf("expected filename matching 'feature_flow_handler_detailed_*.md', got %q", prefs.Filename)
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

	t.Run("programmatic input with output directory", func(t *testing.T) {
		input := RepoCommitInput{
			Repo:        "owner/repo",
			StartDate:   "2026-10-12",
			EndDate:     "2026-10-12",
			SummaryMode: "short",
			WriteToFile: true,
			OutputDir:   "custom_reports",
		}
		prefs, err := ResolvePreferences(ctx, input, 3, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if prefs.OutputDir != "custom_reports" {
			t.Errorf("expected outputDir 'custom_reports', got %q", prefs.OutputDir)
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

func captureStdout(fn func()) string {
	r, w, _ := os.Pipe()
	oldStdout := os.Stdout
	os.Stdout = w

	outChan := make(chan string)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		outChan <- buf.String()
	}()

	fn()
	_ = w.Close()
	os.Stdout = oldStdout
	out := <-outChan
	_ = r.Close()
	return out
}

func TestPrintWorkflowResult(t *testing.T) {
	t.Run("commit changelog summary format", func(t *testing.T) {
		res := WorkflowOutput{
			Repo:            "owner/repo",
			Summary:         "Commit summary text",
			SavedFilePath:   "report/2026/october/owner/repo/short.md",
			SecretsDetected: 1,
			SecurityAudit: []scanner.LeakAudit{
				{
					CommitSHA:    "1a2b3c4",
					Filename:     "auth.go",
					Line:         42,
					RuleID:       "github-pat",
					MaskedSecret: "ghp_****",
				},
			},
			IsFileAnalysis: false,
		}

		out := captureStdout(func() {
			PrintWorkflowResult(res)
		})

		if !strings.Contains(out, "SECURITY AUDIT WARNING: 1 sensitive API key(s)/secret(s) detected in source code / change log!") {
			t.Errorf("expected changelog security warning, got:\n%s", out)
		}
		if !strings.Contains(out, "• Commit [1a2b3c4] - auth.go:42: github-pat (ghp_**** - redacted)") {
			t.Errorf("expected commit-specific leak format, got:\n%s", out)
		}
		if !strings.Contains(out, "================ GENERATED SUMMARY ================") {
			t.Errorf("expected summary header, got:\n%s", out)
		}
		if !strings.Contains(out, "Summary successfully written to: report/2026/october/owner/repo/short.md") {
			t.Errorf("expected summary write footer, got:\n%s", out)
		}
	})

	t.Run("file analysis format", func(t *testing.T) {
		res := WorkflowOutput{
			Repo:            "MyComponent",
			Summary:         "Component code analysis text",
			SavedFilePath:   "report/2026/october/testuser/MyComponent/detailed.md",
			SecretsDetected: 1,
			SecurityAudit: []scanner.LeakAudit{
				{
					CommitSHA:    "source",
					Filename:     "config.go",
					Line:         15,
					RuleID:       "aws-access-key",
					MaskedSecret: "AKIA****",
				},
			},
			IsFileAnalysis: true,
		}

		out := captureStdout(func() {
			PrintWorkflowResult(res)
		})

		if !strings.Contains(out, "SECURITY AUDIT WARNING: 1 sensitive API key(s)/secret(s) detected in source files!") {
			t.Errorf("expected source files security warning, got:\n%s", out)
		}
		if strings.Contains(out, "Commit [") {
			t.Errorf("should not contain commit reference in file analysis warning, got:\n%s", out)
		}
		if !strings.Contains(out, "• config.go:15: aws-access-key (AKIA**** - redacted)") {
			t.Errorf("expected direct file leak line, got:\n%s", out)
		}
		if !strings.Contains(out, "All detected secrets were safely redacted before passing file contents to Gemini.") {
			t.Errorf("expected file contents redaction note, got:\n%s", out)
		}
		if !strings.Contains(out, "================ GENERATED CODE ANALYSIS ================") {
			t.Errorf("expected code analysis header, got:\n%s", out)
		}
		if !strings.Contains(out, "Analysis successfully written to: report/2026/october/testuser/MyComponent/detailed.md") {
			t.Errorf("expected analysis write footer, got:\n%s", out)
		}
	})
}

func TestParseCLIFlags(t *testing.T) {
	t.Run("interactive fallback with empty args", func(t *testing.T) {
		input, provided, err := ParseCLIFlags([]string{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if provided {
			t.Fatalf("expected provided to be false for empty args, got true: %+v", input)
		}
	})

	t.Run("Flow 1: standard flags", func(t *testing.T) {
		args := []string{
			"-repo", "owner/repo",
			"-source", "gh",
			"-branch", "main",
			"-start", "2026-10-18",
			"-end", "2026-10-20",
			"-day-window", "6am",
			"-tz", "Asia/Kolkata",
			"-mode", "detailed",
			"-write",
			"-out-dir", "./reports",
			"-file", "summary.md",
			"-model", "googleai/gemini-2.5-flash",
			"-fallback-model", "googleai/gemini-2.5-flash-lite",
			"-cache-dir", "/tmp/cache",
			"-no-cache",
			"-fail-on-secrets",
		}
		input, provided, err := ParseCLIFlags(args)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !provided {
			t.Fatalf("expected flow to be provided")
		}
		if input.Repo != "owner/repo" || input.SourceType != "gh" || input.Branch != "main" {
			t.Errorf("unexpected repo/source/branch: %s/%s/%s", input.Repo, input.SourceType, input.Branch)
		}
		if input.StartDate != "2026-10-18" || input.EndDate != "2026-10-20" {
			t.Errorf("unexpected dates: %s to %s", input.StartDate, input.EndDate)
		}
		if input.DayWindow != "6am" || input.Timezone != "Asia/Kolkata" {
			t.Errorf("unexpected window/tz: %s/%s", input.DayWindow, input.Timezone)
		}
		if input.SummaryMode != "detailed" || !input.WriteToFile {
			t.Errorf("unexpected mode/write: %s/%v", input.SummaryMode, input.WriteToFile)
		}
		if !strings.HasSuffix(input.OutputDir, "reports") || !strings.HasSuffix(input.Filename, "summary.md") {
			t.Errorf("unexpected outDir/file: %s/%s", input.OutputDir, input.Filename)
		}
		if input.Model != "googleai/gemini-2.5-flash" || input.FallbackModel != "googleai/gemini-2.5-flash-lite" {
			t.Errorf("unexpected models: %s/%s", input.Model, input.FallbackModel)
		}
		if !input.NoCache || !input.FailOnSecrets {
			t.Errorf("expected noCache & failOnSecrets to be true")
		}
	})

	t.Run("Flow 1: -date single date flag sets both start and end", func(t *testing.T) {
		args := []string{
			"-repo", "owner/repo",
			"-date", "2026-10-18",
			"-window", "6am",
			"-timezone", "UTC",
			"-output-dir", "out",
			"-filename", "custom.md",
		}
		input, provided, err := ParseCLIFlags(args)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !provided {
			t.Fatalf("expected flow to be provided")
		}
		if input.StartDate != "2026-10-18" || input.EndDate != "2026-10-18" {
			t.Errorf("expected both dates to be 2026-10-18, got start=%s end=%s", input.StartDate, input.EndDate)
		}
		if input.DayWindow != "6am" || input.Timezone != "UTC" {
			t.Errorf("expected window=6am and tz=UTC, got %s/%s", input.DayWindow, input.Timezone)
		}
		if !strings.HasSuffix(input.OutputDir, "out") || !strings.HasSuffix(input.Filename, "custom.md") {
			t.Errorf("expected output-dir and filename aliases resolved, got %s/%s", input.OutputDir, input.Filename)
		}
	})

	t.Run("Flow 1: -local shorthand and -start-date / -end-date aliases", func(t *testing.T) {
		args := []string{
			"-local",
			"-start-date", "2026-10-15",
			"-end-date", "2026-10-17",
		}
		input, provided, err := ParseCLIFlags(args)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !provided {
			t.Fatalf("expected flow to be provided")
		}
		if input.Repo != "." || input.SourceType != "local" {
			t.Errorf("expected local repo '.', got repo=%s source=%s", input.Repo, input.SourceType)
		}
		if input.StartDate != "2026-10-15" || input.EndDate != "2026-10-17" {
			t.Errorf("expected dates 2026-10-15 to 2026-10-17, got %s to %s", input.StartDate, input.EndDate)
		}
	})

	t.Run("Flow 2: path analysis with -max-bytes and -budget aliases", func(t *testing.T) {
		args := []string{
			"-path", "scanner/*.go",
			"-mode", "detailed",
			"-max-bytes", "654321",
			"-write",
		}
		input, provided, err := ParseCLIFlags(args)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !provided {
			t.Fatalf("expected flow to be provided")
		}
		if !strings.HasSuffix(input.Path, "scanner/*.go") {
			t.Errorf("unexpected path: %s", input.Path)
		}
		if input.SourceType != "path" {
			t.Errorf("expected SourceType 'path', got %s", input.SourceType)
		}
		if input.MaxBytes != 654321 {
			t.Errorf("expected MaxBytes 654321, got %d", input.MaxBytes)
		}
	})

	t.Run("Flow 3: feature trace with -tests, -siblings, and budget aliases", func(t *testing.T) {
		args := []string{
			"-entry", "cmd/api/handler.go",
			"-tracer", "callgraph",
			"-depth", "4",
			"-include-siblings",
			"-include-tests",
			"-budget", "888888",
			"-write",
		}
		input, provided, err := ParseCLIFlags(args)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !provided {
			t.Fatalf("expected flow to be provided")
		}
		if !strings.HasSuffix(input.EntryFile, "cmd/api/handler.go") {
			t.Errorf("unexpected entry file: %s", input.EntryFile)
		}
		if input.TracerMode != "callgraph" || input.MaxDepth != 4 {
			t.Errorf("unexpected tracer/depth: %s/%d", input.TracerMode, input.MaxDepth)
		}
		if !input.IncludeSiblings || !input.IncludeTests {
			t.Errorf("expected siblings and tests to be true")
		}
		if input.MaxBytes != 888888 {
			t.Errorf("expected MaxBytes 888888, got %d", input.MaxBytes)
		}
		if input.SummaryMode != "detailed" {
			t.Errorf("expected mode to default to 'detailed' when -write is set, got %s", input.SummaryMode)
		}
	})

	t.Run("Help flag returns ErrHelp", func(t *testing.T) {
		_, _, err := ParseCLIFlags([]string{"-help"})
		if err == nil || !strings.Contains(err.Error(), "help requested") {
			t.Errorf("expected help requested error, got: %v", err)
		}
	})
}
