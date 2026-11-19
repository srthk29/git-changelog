package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/firebase/genkit/go/genkit"
	"github.com/srthk29/git-changelog/github"
)

func TestCollectSourceFiles_SingleFile(t *testing.T) {
	tempDir := t.TempDir()
	filePath := filepath.Join(tempDir, "server.go")
	content := "package main\n\nfunc main() {}\n"
	if err := os.WriteFile(filePath, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	files, target, err := CollectSourceFiles(filePath)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(files) != 1 {
		t.Fatalf("expected 1 file, got %d", len(files))
	}
	if files[0].Content != content {
		t.Errorf("expected content %q, got %q", content, files[0].Content)
	}
	if target != "server" {
		t.Errorf("expected target 'server', got %q", target)
	}
}

func TestCollectSourceFiles_MultipleFiles(t *testing.T) {
	tempDir := t.TempDir()
	file1 := filepath.Join(tempDir, "a.go")
	file2 := filepath.Join(tempDir, "b.go")
	_ = os.WriteFile(file1, []byte("package a"), 0644)
	_ = os.WriteFile(file2, []byte("package b"), 0644)

	input := file1 + ", " + file2
	files, target, err := CollectSourceFiles(input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(files) != 2 {
		t.Fatalf("expected 2 files, got %d", len(files))
	}
	if target == "" {
		t.Errorf("expected non-empty target")
	}
}

func TestCollectSourceFiles_DirectoryWalkAndFiltering(t *testing.T) {
	tempDir := t.TempDir()

	// 1. Valid code file in root
	_ = os.WriteFile(filepath.Join(tempDir, "main.go"), []byte("package main"), 0644)

	// 2. Valid code file in subfolder
	subDir := filepath.Join(tempDir, "pkg", "auth")
	_ = os.MkdirAll(subDir, 0755)
	_ = os.WriteFile(filepath.Join(subDir, "auth.go"), []byte("package auth"), 0644)

	// 3. Ignored .git directory
	gitDir := filepath.Join(tempDir, ".git")
	_ = os.MkdirAll(gitDir, 0755)
	_ = os.WriteFile(filepath.Join(gitDir, "config"), []byte("gitconfig"), 0644)

	// 4. Ignored node_modules directory
	nodeDir := filepath.Join(tempDir, "node_modules", "package")
	_ = os.MkdirAll(nodeDir, 0755)
	_ = os.WriteFile(filepath.Join(nodeDir, "index.js"), []byte("console.log()"), 0644)

	// 5. Ignored lockfile
	_ = os.WriteFile(filepath.Join(tempDir, "go.sum"), []byte("checksums"), 0644)

	// 6. Ignored binary extension
	_ = os.WriteFile(filepath.Join(tempDir, "logo.png"), []byte("pngdata"), 0644)

	// 7. Binary file with null byte
	_ = os.WriteFile(filepath.Join(tempDir, "binary.dat"), []byte("hello\x00world"), 0644)

	files, target, err := CollectSourceFiles(tempDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(files) != 2 {
		t.Fatalf("expected exactly 2 code files, got %d", len(files))
	}
	if target != filepath.Base(tempDir) {
		t.Errorf("expected target %q, got %q", filepath.Base(tempDir), target)
	}

	paths := []string{files[0].Path, files[1].Path}
	joined := strings.Join(paths, " ")
	if !strings.Contains(joined, "main.go") || !strings.Contains(joined, "auth.go") {
		t.Errorf("expected main.go and auth.go, got: %v", paths)
	}
}

func TestCollectSourceFiles_MaxBytesBudget(t *testing.T) {
	tempDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(tempDir, "1.txt"), []byte("1234567890"), 0644)
	_ = os.WriteFile(filepath.Join(tempDir, "2.txt"), []byte("1234567890"), 0644)
	_ = os.WriteFile(filepath.Join(tempDir, "3.txt"), []byte("1234567890"), 0644)

	// Set budget to 15 bytes
	files, _, err := CollectSourceFiles(tempDir, 15)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(files) > 2 {
		t.Errorf("expected budget to cap files to <= 2, got %d", len(files))
	}
}

func TestCollectSourceFiles_Errors(t *testing.T) {
	t.Run("empty path", func(t *testing.T) {
		_, _, err := CollectSourceFiles("")
		if err == nil {
			t.Errorf("expected error for empty path")
		}
	})

	t.Run("non-existent path", func(t *testing.T) {
		_, _, err := CollectSourceFiles("/path/that/does/not/exist/12345")
		if err == nil {
			t.Errorf("expected error for non-existent path")
		}
	})

	t.Run("single binary file", func(t *testing.T) {
		tempDir := t.TempDir()
		binFile := filepath.Join(tempDir, "test.bin")
		_ = os.WriteFile(binFile, []byte("abc\x00def"), 0644)
		_, _, err := CollectSourceFiles(binFile)
		if err == nil {
			t.Errorf("expected error for single binary file")
		}
	})
}

func TestBuildFileAnalysisPrompt(t *testing.T) {
	files := []SourceFile{
		{
			Path:    "pkg/auth/auth.go",
			Content: "package auth\n\ntype Service struct{}\n",
			Size:    35,
		},
	}

	t.Run("detailed mode structure", func(t *testing.T) {
		prompt := BuildFileAnalysisPrompt("auth-service", "detailed", files)

		expectedSections := []string{
			"### TL;DR",
			"### Plain English Overview",
			"In-Depth Component & Codebase Breakdown",
			"System Architecture, Patterns & Reliability",
			"### Resume Bullet Points (Senior Engineer Impact)",
			"pkg/auth/auth.go",
			"type Service struct{}",
			"**[Action Verb + Technical Domain]**",
			"Anti-Hallucination for Metrics",
			"ZERO FILE PATHS",
			"STAR Format",
			"CARL Format",
			"LIST FORMATTING MANDATE",
		}
		for _, sec := range expectedSections {
			if !strings.Contains(prompt, sec) {
				t.Errorf("expected prompt to contain section %q", sec)
			}
		}
	})

	t.Run("short mode structure", func(t *testing.T) {
		prompt := BuildFileAnalysisPrompt("auth-service", "short", files)
		if !strings.Contains(prompt, "executive summary") {
			t.Errorf("expected short mode prompt to mention executive summary")
		}
		if !strings.Contains(prompt, "### Plain English Overview") {
			t.Errorf("expected short mode prompt to contain '### Plain English Overview'")
		}
		if !strings.Contains(prompt, "### Resume Bullet Points (Senior Engineer Impact)") {
			t.Errorf("expected short mode prompt to contain '### Resume Bullet Points (Senior Engineer Impact)'")
		}
		if !strings.Contains(prompt, "Google X-Y-Z formula") {
			t.Errorf("expected short mode prompt to mention Google X-Y-Z formula")
		}
		if !strings.Contains(prompt, "ZERO FILE PATHS") {
			t.Errorf("expected short mode prompt to contain 'ZERO FILE PATHS'")
		}
		if !strings.Contains(prompt, "STAR Format") {
			t.Errorf("expected short mode prompt to contain 'STAR Format'")
		}
		if !strings.Contains(prompt, "CARL Format") {
			t.Errorf("expected short mode prompt to contain 'CARL Format'")
		}
		if !strings.Contains(prompt, "ORDERED LISTS ONLY") {
			t.Errorf("expected short mode prompt to contain 'ORDERED LISTS ONLY'")
		}
	})
}

func TestFormatBytes(t *testing.T) {
	tests := []struct {
		bytes    int64
		expected string
	}{
		{0, "0 B"},
		{500, "500 B"},
		{1024, "1.0 KB"},
		{2048, "2.0 KB"},
		{28400, "27.7 KB"},
		{1024 * 1024, "1.0 MB"},
	}

	for _, tc := range tests {
		if got := FormatBytes(tc.bytes); got != tc.expected {
			t.Errorf("FormatBytes(%d) = %q, expected %q", tc.bytes, got, tc.expected)
		}
	}
}

func TestDefineSummarizeCommitsFlow_PathAnalysisWorkflow(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)

	tempDir := t.TempDir()
	file1 := filepath.Join(tempDir, "controller.go")
	file2 := filepath.Join(tempDir, "service.go")
	_ = os.WriteFile(file1, []byte("package controller\n\ntype Controller struct{}\n"), 0644)
	_ = os.WriteFile(file2, []byte("package service\n\ntype Service struct{}\n"), 0644)

	var capturedWrittenPath string
	var capturedWrittenData []byte
	mockWriter := func(filename string, data []byte, perm os.FileMode) error {
		capturedWrittenPath = filename
		capturedWrittenData = data
		return nil
	}

	var capturedPrompt string
	mockGenerator := func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
		capturedPrompt = prompt
		return "### TL;DR\n- Controller and service components implemented.", nil
	}

	mockRepo := &mockGithubRepository{
		commits: []github.CommitDetail{},
	}

	outDir := filepath.Join(t.TempDir(), "custom_out")

	var progressCalls []string
	mockReporter := &testReporter{
		onCall: func(method, msg string) {
			progressCalls = append(progressCalls, fmt.Sprintf("%s: %s", method, msg))
		},
	}

	flow := DefineSummarizeCommitsFlow(g, mockRepo,
		WithSummaryGenerator(mockGenerator),
		WithFileWriter(mockWriter),
		WithProgressReporter(mockReporter),
	)

	out, err := flow.Run(ctx, RepoCommitInput{
		Path:        tempDir,
		SourceType:  "path",
		SummaryMode: "detailed",
		WriteToFile: true,
		OutputDir:   outDir,
	})
	if err != nil {
		t.Fatalf("unexpected workflow error: %v", err)
	}

	if !out.IsFileAnalysis {
		t.Errorf("expected out.IsFileAnalysis to be true")
	}
	if out.CommitCount != 2 || out.FileCount != 2 {
		t.Errorf("expected 2 files analyzed, got CommitCount=%d, FileCount=%d", out.CommitCount, out.FileCount)
	}
	if !strings.Contains(out.Summary, "Controller and service components implemented") {
		t.Errorf("expected summary text in output, got: %s", out.Summary)
	}
	if !strings.Contains(capturedPrompt, "controller.go") || !strings.Contains(capturedPrompt, "service.go") {
		t.Errorf("expected prompt to include source files, got: %s", capturedPrompt)
	}
	if capturedWrittenPath == "" || !strings.HasPrefix(capturedWrittenPath, outDir) {
		t.Errorf("expected file written inside outDir %s, got %s", outDir, capturedWrittenPath)
	}
	if string(capturedWrittenData) != out.Summary {
		t.Errorf("expected written data to match summary output")
	}

	// Verify metadata header
	for _, expectedHeader := range []string{
		"**Analysis Metadata**",
		"- **Date:**",
		"- **LLM Model Name:** Gemini",
		"- **Thinking Tokens:** None",
		"- **Directory:**",
		"- **File(s):** controller.go, service.go",
		"- **Total Files & Size:** 2 file(s)",
		"- **Languages / File Types:** Go (.go)",
		"- **Summary Mode:** Detailed",
		"- **Security Scan:** Clean (0 secrets detected)",
	} {
		if !strings.Contains(out.Summary, expectedHeader) {
			t.Errorf("expected out.Summary to contain metadata header %q, got: %s", expectedHeader, out.Summary)
		}
	}

	// Verify progress reporter messages
	joinedCalls := strings.Join(progressCalls, "\n")
	if !strings.Contains(joinedCalls, "Collected 2 file(s) for analysis") {
		t.Errorf("expected collection message in progress calls, got:\n%s", joinedCalls)
	}
	if !strings.Contains(joinedCalls, "Security audit completed (no secrets detected in source files)") {
		t.Errorf("expected secret scan message in progress calls, got:\n%s", joinedCalls)
	}
	if !strings.Contains(joinedCalls, "Generating detailed code breakdown and senior resume points with Gemini...") {
		t.Errorf("expected gemini generation message in progress calls, got:\n%s", joinedCalls)
	}
	if !strings.Contains(joinedCalls, "Analysis generated successfully") {
		t.Errorf("expected analysis generated message in progress calls, got:\n%s", joinedCalls)
	}
	if !strings.Contains(joinedCalls, "Writing analysis to file...") {
		t.Errorf("expected writing analysis message in progress calls, got:\n%s", joinedCalls)
	}
	if !strings.Contains(joinedCalls, "Analysis saved to") {
		t.Errorf("expected analysis saved message in progress calls, got:\n%s", joinedCalls)
	}
}

func TestDefineSummarizeCommitsFlow_PathAnalysis_WithSecretRedaction(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)

	tempDir := t.TempDir()
	leakyFile := filepath.Join(tempDir, "config.go")
	// GitHub PAT: ghp_ + 36 alphanumeric
	secretToken := "ghp_1234567890abcdef1234567890abcdef1234"
	_ = os.WriteFile(leakyFile, []byte("package config\nconst Token = \""+secretToken+"\"\n"), 0644)

	var promptPassedToLLM string
	mockGenerator := func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
		promptPassedToLLM = prompt
		return "Analysis of config", nil
	}

	flow := DefineSummarizeCommitsFlow(g, &mockGithubRepository{},
		WithSummaryGenerator(mockGenerator),
	)

	out, err := flow.Run(ctx, RepoCommitInput{
		Path:        tempDir,
		SourceType:  "path",
		SummaryMode: "detailed",
	})
	if err != nil {
		t.Fatalf("unexpected flow error: %v", err)
	}

	if out.SecretsDetected != 1 {
		t.Errorf("expected 1 secret detected, got %d", out.SecretsDetected)
	}
	if strings.Contains(promptPassedToLLM, secretToken) {
		t.Errorf("raw secret was leaked in prompt passed to LLM: %s", promptPassedToLLM)
	}
	if !strings.Contains(promptPassedToLLM, "[REDACTED_API_KEY:") {
		t.Errorf("expected redacted token in LLM prompt, got: %s", promptPassedToLLM)
	}
}

func TestResolveUniqueFilePath(t *testing.T) {
	tempDir := t.TempDir()
	file1 := filepath.Join(tempDir, "report.md")

	// When file does not exist, returns original path
	if got := ResolveUniqueFilePath(file1); got != file1 {
		t.Errorf("expected %q, got %q", file1, got)
	}

	// Create file1
	if err := os.WriteFile(file1, []byte("content"), 0644); err != nil {
		t.Fatalf("failed to create file: %v", err)
	}

	// Now should return report_1.md
	file2 := filepath.Join(tempDir, "report_1.md")
	if got := ResolveUniqueFilePath(file1); got != file2 {
		t.Errorf("expected %q, got %q", file2, got)
	}

	// Create report_1.md
	if err := os.WriteFile(file2, []byte("content"), 0644); err != nil {
		t.Fatalf("failed to create file: %v", err)
	}

	// Now should return report_2.md
	file3 := filepath.Join(tempDir, "report_2.md")
	if got := ResolveUniqueFilePath(file1); got != file3 {
		t.Errorf("expected %q, got %q", file3, got)
	}
}

func TestDefineSummarizeCommitsFlow_PathAnalysis_InteractivePrompter_OutputDirectoryAndNaming(t *testing.T) {
	ctx := context.Background()
	g := genkit.Init(ctx)

	tempDir := t.TempDir()
	sourceFile := filepath.Join(tempDir, "service.go")
	_ = os.WriteFile(sourceFile, []byte("package service\nfunc Run() {}\n"), 0644)

	var capturedWrittenFile string
	mockWriter := func(filename string, data []byte, perm os.FileMode) error {
		capturedWrittenFile = filename
		return nil
	}

	mockGenerator := func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
		return "Analysis of service.go", nil
	}

	// Mock gitRootFinder to simulate inside a git repo
	origGitRoot := gitRootFinder
	defer func() { gitRootFinder = origGitRoot }()
	gitRootFinder = func(path string) string {
		return "/Users/sarthak/Documents/code/golang/MyProject"
	}

	var prompterCalled bool
	customPathPrompter := func(targetPath, branch, startDate, endDate string, fileCount int) (UserPreferences, error) {
		prompterCalled = true
		if targetPath != sourceFile {
			t.Errorf("expected targetPath %q, got %q", sourceFile, targetPath)
		}
		if branch != "service.go" {
			t.Errorf("expected branch 'service.go', got %q", branch)
		}
		filename := GenerateAnalysisSummaryFilename("detailed", branch, startDate)
		outputDir := DefaultAnalysisOutputDir(targetPath)
		return UserPreferences{
			SummaryMode: "detailed",
			WriteToFile: true,
			Filename:    filename,
			OutputDir:   outputDir,
		}, nil
	}

	flow := DefineSummarizeCommitsFlow(g, &mockGithubRepository{},
		WithPathPreferencePrompter(customPathPrompter),
		WithSummaryGenerator(mockGenerator),
		WithFileWriter(mockWriter),
	)

	out, err := flow.Run(ctx, RepoCommitInput{
		Path:       sourceFile,
		SourceType: "path",
		// SummaryMode left empty to trigger interactive prompter
	})
	if err != nil {
		t.Fatalf("unexpected flow error: %v", err)
	}

	if !prompterCalled {
		t.Errorf("expected path prompter to be called")
	}

	if !strings.HasSuffix(filepath.Dir(out.SavedFilePath), filepath.Join("MyProject", "analysis")) {
		t.Errorf("expected SavedFilePath directory to end with 'MyProject/analysis', got: %s", out.SavedFilePath)
	}

	if !strings.HasPrefix(filepath.Base(out.SavedFilePath), "analysis_detailed_service.go_") || !strings.HasSuffix(out.SavedFilePath, ".md") {
		t.Errorf("expected filename 'analysis_detailed_service.go_*.md', got: %s", filepath.Base(out.SavedFilePath))
	}

	if capturedWrittenFile != out.SavedFilePath {
		t.Errorf("expected captured written file %q to match SavedFilePath %q", capturedWrittenFile, out.SavedFilePath)
	}
}

