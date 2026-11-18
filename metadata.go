package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/srthk29/git-changelog/github"
)

// genMetadataKey is the context key for passing GenerationMeta through the generation context.
type genMetadataKey struct{}

// GenerationMeta captures runtime generation metadata including thought tokens.
type GenerationMeta struct {
	ThoughtsTokens int
	ModelName      string
	FallbackModel  string
}

// FormatModelName formats the LLM model name for display in metadata headers.
func FormatModelName(model string) string {
	clean := strings.TrimSpace(model)
	if clean == "" {
		clean = DefaultGenkitModel
	}
	return fmt.Sprintf("Gemini (%s)", clean)
}

// ContextWithGenMeta returns a context carrying the GenerationMeta pointer.
func ContextWithGenMeta(ctx context.Context, meta *GenerationMeta) context.Context {
	return context.WithValue(ctx, genMetadataKey{}, meta)
}

// GenMetaFromContext retrieves GenerationMeta from context if present.
func GenMetaFromContext(ctx context.Context) *GenerationMeta {
	if ctx == nil {
		return nil
	}
	if m, ok := ctx.Value(genMetadataKey{}).(*GenerationMeta); ok {
		return m
	}
	return nil
}

// FormatThinkingTokens formats thought token counts into a human-readable string.
func FormatThinkingTokens(tokens int) string {
	if tokens > 0 {
		return fmt.Sprintf("%d tokens", tokens)
	}
	return "None"
}

// FormatSecurityScan formats secret leak counts into a human-readable audit status string.
func FormatSecurityScan(leaks int) string {
	if leaks == 0 {
		return "Clean (0 secrets detected)"
	}
	return fmt.Sprintf("Audited (%d secret(s) detected and redacted)", leaks)
}

// FormatFileNames formats a slice of file paths/names into a comma-separated list,
// truncating with an overflow indicator if the count exceeds maxDisplay.
func FormatFileNames(files []string, maxDisplay int) string {
	if len(files) == 0 {
		return "N/A"
	}
	if maxDisplay <= 0 {
		maxDisplay = 10
	}
	if len(files) <= maxDisplay {
		return strings.Join(files, ", ")
	}
	shown := strings.Join(files[:maxDisplay], ", ")
	return fmt.Sprintf("%s (and %d more)", shown, len(files)-maxDisplay)
}

// extensionLanguageMap maps common file extensions to their human-friendly language descriptor.
var extensionLanguageMap = map[string]string{
	".go":    "Go (.go)",
	".js":    "JavaScript (.js)",
	".ts":    "TypeScript (.ts)",
	".jsx":   "React JSX (.jsx)",
	".tsx":   "React TSX (.tsx)",
	".py":    "Python (.py)",
	".java":  "Java (.java)",
	".rs":    "Rust (.rs)",
	".c":     "C (.c)",
	".cpp":   "C++ (.cpp)",
	".h":     "C Header (.h)",
	".cs":    "C# (.cs)",
	".rb":    "Ruby (.rb)",
	".php":   "PHP (.php)",
	".swift": "Swift (.swift)",
	".kt":    "Kotlin (.kt)",
	".sh":    "Shell (.sh)",
	".bash":  "Bash (.bash)",
	".zsh":   "Zsh (.zsh)",
	".sql":   "SQL (.sql)",
	".html":  "HTML (.html)",
	".css":   "CSS (.css)",
	".scss":  "SCSS (.scss)",
	".json":  "JSON (.json)",
	".yaml":  "YAML (.yaml)",
	".yml":   "YAML (.yml)",
	".xml":   "XML (.xml)",
	".toml":  "TOML (.toml)",
	".md":    "Markdown (.md)",
	".txt":   "Text (.txt)",
}

// DetectLanguages inspects file paths and returns a sorted, comma-separated list of detected languages.
func DetectLanguages(files []string) string {
	seen := make(map[string]bool)
	var languages []string

	for _, f := range files {
		ext := strings.ToLower(filepath.Ext(f))
		if ext == "" {
			base := filepath.Base(f)
			if base == "Dockerfile" || base == "Makefile" {
				if !seen[base] {
					seen[base] = true
					languages = append(languages, base)
				}
			}
			continue
		}
		lang, ok := extensionLanguageMap[ext]
		if !ok {
			lang = fmt.Sprintf("%s (%s)", strings.ToUpper(strings.TrimPrefix(ext, ".")), ext)
		}
		if !seen[lang] {
			seen[lang] = true
			languages = append(languages, lang)
		}
	}

	if len(languages) == 0 {
		return "N/A"
	}
	sort.Strings(languages)
	return strings.Join(languages, ", ")
}

// gitContextDetector allows injecting a custom git runner for testing.
var gitContextDetector = func(dir string) string {
	if dir == "" {
		if cwd, err := os.Getwd(); err == nil {
			dir = cwd
		}
	}
	cmdBranch := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD")
	if dir != "" {
		cmdBranch.Dir = dir
	}
	branchOut, err := cmdBranch.Output()
	if err != nil {
		return "N/A"
	}
	branch := strings.TrimSpace(string(branchOut))

	cmdSha := exec.Command("git", "rev-parse", "--short", "HEAD")
	if dir != "" {
		cmdSha.Dir = dir
	}
	shaOut, err := cmdSha.Output()
	if err != nil {
		if branch != "" {
			return branch
		}
		return "N/A"
	}
	sha := strings.TrimSpace(string(shaOut))

	if branch != "" && sha != "" {
		return fmt.Sprintf("%s (commit %s)", branch, sha)
	}
	if branch != "" {
		return branch
	}
	return "N/A"
}

// DetectGitContext resolves the active git branch and commit short SHA for a given directory.
func DetectGitContext(dir string) string {
	return gitContextDetector(dir)
}

// FormatDateWithTimezone formats current time in the specified timezone location.
func FormatDateWithTimezone(tz string) string {
	loc := GetTimezoneLocation(tz)
	return time.Now().In(loc).Format("2006-01-02 15:04:05 MST")
}

// resolveTargetDirectory extracts the representative directory from a path input and collected source files.
func resolveTargetDirectory(inputPath string, files []SourceFile) string {
	trimmed := strings.TrimSpace(inputPath)
	if trimmed != "" && !strings.Contains(trimmed, ",") {
		info, err := os.Stat(trimmed)
		if err == nil && info.IsDir() {
			return trimmed
		}
	}

	if len(files) > 0 {
		firstDir := filepath.Dir(files[0].Path)
		if firstDir != "" && firstDir != "." && firstDir != "/" {
			// Check if other files share this prefix
			allShare := true
			for _, f := range files[1:] {
				if !strings.HasPrefix(f.Path, firstDir) {
					allShare = false
					break
				}
			}
			if allShare {
				return firstDir
			}
		}
	}

	if trimmed != "" && !strings.Contains(trimmed, ",") {
		dir := filepath.Dir(trimmed)
		if dir != "" && dir != "." && dir != "/" {
			return dir
		}
	}
	return ""
}

// BuildPathAnalysisMetadataHeader constructs the Option A Markdown key-value metadata block
// for direct file or directory code analysis flows.
func BuildPathAnalysisMetadataHeader(input RepoCommitInput, files []SourceFile, summaryMode string, leaksCount int, genMeta *GenerationMeta) string {
	var builder strings.Builder
	builder.WriteString("**Analysis Metadata**\n")

	// 1. Date
	builder.WriteString(fmt.Sprintf("- **Date:** %s\n", FormatDateWithTimezone(input.Timezone)))

	// 2. LLM Model Name
	modelDisplay := FormatModelName(ResolveGenkitModel(input.Model))
	if genMeta != nil && genMeta.ModelName != "" {
		modelDisplay = FormatModelName(genMeta.ModelName)
	}
	builder.WriteString(fmt.Sprintf("- **LLM Model Name:** %s\n", modelDisplay))

	// 3. Thinking Tokens
	thinkingTokens := 0
	if genMeta != nil {
		thinkingTokens = genMeta.ThoughtsTokens
	}
	builder.WriteString(fmt.Sprintf("- **Thinking Tokens:** %s\n", FormatThinkingTokens(thinkingTokens)))

	// 4. Directory(if any)
	dir := resolveTargetDirectory(input.Path, files)
	if dir != "" {
		builder.WriteString(fmt.Sprintf("- **Directory:** %s\n", dir))
	} else {
		builder.WriteString("- **Directory:** N/A\n")
	}

	// 5. File(s)
	var fileNames []string
	var totalBytes int64
	for _, f := range files {
		fileNames = append(fileNames, filepath.Base(f.Path))
		totalBytes += f.Size
	}
	builder.WriteString(fmt.Sprintf("- **File(s):** %s\n", FormatFileNames(fileNames, 10)))

	// 6. Total Files & Size
	builder.WriteString(fmt.Sprintf("- **Total Files & Size:** %d file(s) (%s)\n", len(files), FormatBytes(totalBytes)))

	// 7. Languages / File Types
	builder.WriteString(fmt.Sprintf("- **Languages / File Types:** %s\n", DetectLanguages(fileNames)))

	// 8. Summary Mode
	modeStr := "Executive"
	if strings.EqualFold(summaryMode, "detailed") || summaryMode == "2" {
		modeStr = "Detailed"
	}
	builder.WriteString(fmt.Sprintf("- **Summary Mode:** %s\n", modeStr))

	// 9. Security Scan
	builder.WriteString(fmt.Sprintf("- **Security Scan:** %s\n", FormatSecurityScan(leaksCount)))

	// 10. Git Context
	gitDir := input.Path
	if len(files) > 0 && !filepath.IsAbs(gitDir) {
		if abs, err := filepath.Abs(files[0].Path); err == nil {
			gitDir = filepath.Dir(abs)
		}
	}
	builder.WriteString(fmt.Sprintf("- **Git Context:** %s\n", DetectGitContext(gitDir)))

	builder.WriteString("\n---\n\n")
	return builder.String()
}

// BuildCommitSummaryMetadataHeader constructs the Option A Markdown key-value metadata block
// for remote GitHub, local Git, and GitHub CLI commit summarization flows.
func BuildCommitSummaryMetadataHeader(input RepoCommitInput, commits []github.CommitDetail, summaryMode string, leaksCount int, genMeta *GenerationMeta) string {
	var builder strings.Builder
	builder.WriteString("**Analysis Metadata**\n")

	// 1. Date
	builder.WriteString(fmt.Sprintf("- **Date:** %s\n", FormatDateWithTimezone(input.Timezone)))

	// 2. LLM Model Name
	modelDisplay := FormatModelName(ResolveGenkitModel(input.Model))
	if genMeta != nil && genMeta.ModelName != "" {
		modelDisplay = FormatModelName(genMeta.ModelName)
	}
	builder.WriteString(fmt.Sprintf("- **LLM Model Name:** %s\n", modelDisplay))

	// 3. Thinking Tokens
	thinkingTokens := 0
	if genMeta != nil {
		thinkingTokens = genMeta.ThoughtsTokens
	}
	builder.WriteString(fmt.Sprintf("- **Thinking Tokens:** %s\n", FormatThinkingTokens(thinkingTokens)))

	// 4. Repository / Directory
	repoDisplay := input.Repo
	if input.IsLocal() {
		repoDisplay = fmt.Sprintf("%s (local)", input.Repo)
	}
	builder.WriteString(fmt.Sprintf("- **Repository:** %s\n", repoDisplay))

	// 5. Branch
	branchDisplay := input.Branch
	if branchDisplay == "" {
		branchDisplay = "default / HEAD"
	}
	builder.WriteString(fmt.Sprintf("- **Branch:** %s\n", branchDisplay))

	// 6. Date Range
	windowStr := "standard window"
	if input.DayWindow == DayWindow6AM {
		windowStr = "6am boundary window"
	}
	builder.WriteString(fmt.Sprintf("- **Date Range:** %s to %s (%s, %s)\n", input.StartDate, input.EndDate, input.Timezone, windowStr))

	// 7. Commit Count
	builder.WriteString(fmt.Sprintf("- **Commit Count:** %d commit(s)\n", len(commits)))

	// 8. Total Files & Diff Size
	uniqueFiles := make(map[string]bool)
	var totalDiffBytes int64
	var fileList []string
	for _, c := range commits {
		for _, f := range c.Files {
			if !uniqueFiles[f.Filename] {
				uniqueFiles[f.Filename] = true
				fileList = append(fileList, f.Filename)
			}
			totalDiffBytes += int64(len(f.Patch))
		}
	}
	builder.WriteString(fmt.Sprintf("- **Total Files & Diff Size:** %d file(s) changed (%s diff)\n", len(uniqueFiles), FormatBytes(totalDiffBytes)))

	// 9. File(s)
	builder.WriteString(fmt.Sprintf("- **File(s):** %s\n", FormatFileNames(fileList, 10)))

	// 10. Languages / File Types
	builder.WriteString(fmt.Sprintf("- **Languages / File Types:** %s\n", DetectLanguages(fileList)))

	// 11. Summary Mode
	modeStr := "Executive"
	if strings.EqualFold(summaryMode, "detailed") || summaryMode == "2" {
		modeStr = "Detailed"
	}
	builder.WriteString(fmt.Sprintf("- **Summary Mode:** %s\n", modeStr))

	// 12. Security Scan
	builder.WriteString(fmt.Sprintf("- **Security Scan:** %s\n", FormatSecurityScan(leaksCount)))

	builder.WriteString("\n---\n\n")
	return builder.String()
}

// BuildFeatureFlowMetadataHeader constructs the Option A Markdown key-value metadata block
// for symbol-aware feature flow analysis.
func BuildFeatureFlowMetadataHeader(input RepoCommitInput, files []SourceFile, summaryMode string, leaksCount int, genMeta *GenerationMeta) string {
	var builder strings.Builder
	builder.WriteString("**Feature Flow Architecture Metadata**\n")

	// 1. Date
	builder.WriteString(fmt.Sprintf("- **Date:** %s\n", FormatDateWithTimezone(input.Timezone)))

	// 2. LLM Model Name
	modelDisplay := FormatModelName(ResolveGenkitModel(input.Model))
	if genMeta != nil && genMeta.ModelName != "" {
		modelDisplay = FormatModelName(genMeta.ModelName)
	}
	builder.WriteString(fmt.Sprintf("- **LLM Model Name:** %s\n", modelDisplay))

	// 3. Thinking Tokens
	thinkingTokens := 0
	if genMeta != nil {
		thinkingTokens = genMeta.ThoughtsTokens
	}
	builder.WriteString(fmt.Sprintf("- **Thinking Tokens:** %s\n", FormatThinkingTokens(thinkingTokens)))

	// 4. Repository / Context
	repoDisplay := input.Repo
	if input.IsLocal() {
		repoDisplay = fmt.Sprintf("%s (local)", input.Repo)
	}
	if repoDisplay == "" {
		repoDisplay = "Local Workspace"
	}
	builder.WriteString(fmt.Sprintf("- **Repository:** %s\n", repoDisplay))

	// 5. Branch
	branchDisplay := input.Branch
	if branchDisplay == "" {
		branchDisplay = "default / HEAD"
	}
	builder.WriteString(fmt.Sprintf("- **Branch:** %s\n", branchDisplay))

	// 6. Entry-Point File
	builder.WriteString(fmt.Sprintf("- **Entry-Point File:** %s\n", input.EntryFile))

	// 7. Tracer Engine
	tracerEngine := "SSA/CHA Call Graph (Go Compiler Frontend)"
	if !input.UseCallGraph() {
		tracerEngine = "AST Syntax Parser"
	}
	builder.WriteString(fmt.Sprintf("- **Tracer Engine:** %s\n", tracerEngine))

	// 8. Total Connected Files & Size
	var fileNames []string
	var totalBytes int64
	for _, f := range files {
		fileNames = append(fileNames, filepath.Base(f.Path))
		totalBytes += f.Size
	}
	builder.WriteString(fmt.Sprintf("- **Traced Files & Size:** %d file(s) (%s)\n", len(files), FormatBytes(totalBytes)))

	// 9. File(s)
	builder.WriteString(fmt.Sprintf("- **File(s):** %s\n", FormatFileNames(fileNames, 10)))

	// 10. Summary Mode
	modeStr := "Executive"
	if strings.EqualFold(summaryMode, "detailed") || summaryMode == "2" {
		modeStr = "Detailed"
	}
	builder.WriteString(fmt.Sprintf("- **Summary Mode:** %s\n", modeStr))

	// 11. Security Scan
	builder.WriteString(fmt.Sprintf("- **Security Scan:** %s\n", FormatSecurityScan(leaksCount)))

	// 12. Git Context
	gitDir := input.Repo
	if !filepath.IsAbs(gitDir) {
		gitDir = "."
	}
	builder.WriteString(fmt.Sprintf("- **Git Context:** %s\n", DetectGitContext(gitDir)))

	builder.WriteString("\n---\n\n")
	return builder.String()
}
