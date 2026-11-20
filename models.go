package main

import (
	"os"
	"strings"
	"time"

	"github.com/srthk29/git-changelog/github"
	"github.com/srthk29/git-changelog/scanner"
)

// Default Genkit Model constants
const (
	DefaultGenkitModel         = "googleai/gemini-4-hydrogen"
	DefaultGenkitFallbackModel = "googleai/gemini-3.5-flash-lite"
)

// RepoCommitInput defines the input parameters for the commit summarization workflow.
type RepoCommitInput struct {
	Repo          string `json:"repo" jsonschema:"description=GitHub repository in owner/repo format or local repository directory path"`
	SourceType    string `json:"sourceType,omitempty" jsonschema:"description=Source type: 'remote' (default) or 'local'"`
	Branch        string `json:"branch,omitempty" jsonschema:"description=Branch name (leave empty for default branch / current HEAD)"`
	StartDate     string `json:"startDate,omitempty" jsonschema:"description=Start date in YYYY-MM-DD format"`
	EndDate       string `json:"endDate,omitempty" jsonschema:"description=End date in YYYY-MM-DD format (leave empty for current date)"`
	DayWindow     string `json:"dayWindow,omitempty" jsonschema:"description=Day boundary window: 'standard' (12:00 AM - 11:59 PM) or '6am' (6:00 AM - 5:59 AM next day)"`
	Timezone      string `json:"timezone,omitempty" jsonschema:"description=Timezone name (e.g. 'Asia/Kolkata', 'IST', 'UTC'). Defaults to DefaultTimezone"`
	SummaryMode   string `json:"summaryMode,omitempty" jsonschema:"description=Summary mode: 'short' or 'detailed'"`
	WriteToFile   bool   `json:"writeToFile,omitempty" jsonschema:"description=Whether to write summary to a markdown file"`
	Filename      string `json:"filename,omitempty" jsonschema:"description=Optional filename when saving summary to file"`
	OutputDir     string `json:"outputDir,omitempty" jsonschema:"description=Optional directory to save the summary file"`
	Path          string `json:"path,omitempty" jsonschema:"description=File path, comma-separated files, or directory path for direct code analysis"`
	EntryFile       string `json:"entryFile,omitempty" jsonschema:"description=Entry-point Go file for symbol-aware import tracing and architecture flow documentation"`
	MaxDepth        int    `json:"maxDepth,omitempty" jsonschema:"description=Maximum transitive import depth (default 0 for unlimited)"`
	IncludeSiblings bool   `json:"includeSiblings,omitempty" jsonschema:"description=Whether to include intra-package sibling files (default false for strict symbol matching)"`
	IncludeTests    bool   `json:"includeTests,omitempty" jsonschema:"description=Whether to include *_test.go files during feature trace"`
	MaxBytes        int64  `json:"maxBytes,omitempty" jsonschema:"description=Maximum source byte budget for feature trace or file analysis (default ~500KB)"`
	TracerMode      string `json:"tracerMode,omitempty" jsonschema:"description=Tracer mode: 'callgraph' (SSA/CHA compiler-grade call graph) or 'ast' (lightweight syntax-only)"`
	Model           string `json:"model,omitempty" jsonschema:"description=Primary Genkit model name (overrides GENKIT_MODEL / GEMINI_MODEL)"`
	FallbackModel   string `json:"fallbackModel,omitempty" jsonschema:"description=Fallback Genkit model name on failure (overrides GENKIT_FALLBACK_MODEL / GEMINI_FALLBACK_MODEL)"`
	CacheDir      string `json:"cacheDir,omitempty" jsonschema:"description=Optional directory to cache and audit GitHub API requests (defaults to .cache/github)"`
	NoCache       bool   `json:"noCache,omitempty" jsonschema:"description=Whether to bypass reading from cache (always fetch fresh live responses while saving audits)"`
	FailOnSecrets bool   `json:"failOnSecrets,omitempty" jsonschema:"description=Whether to abort workflow if sensitive API keys/secrets are detected"`
}

// IsFeatureTrace returns true if the input specifies symbol-aware transitive feature tracing.
func (i RepoCommitInput) IsFeatureTrace() bool {
	return strings.TrimSpace(i.EntryFile) != "" || strings.EqualFold(strings.TrimSpace(i.SourceType), "trace")
}

// UseCallGraph returns true if the input should use compiler-grade SSA/CHA call graph tracing.
func (i RepoCommitInput) UseCallGraph() bool {
	if strings.EqualFold(strings.TrimSpace(i.TracerMode), "ast") {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(i.TracerMode), "callgraph") ||
		strings.EqualFold(strings.TrimSpace(i.TracerMode), "cg") ||
		strings.EqualFold(strings.TrimSpace(i.TracerMode), "ssa") {
		return true
	}
	// Default to CallGraph for local repos or when repo is current directory
	return i.IsLocal() || i.Repo == "" || i.Repo == "."
}

// IsPathAnalysis returns true if the input specifies direct file or directory code analysis.
func (i RepoCommitInput) IsPathAnalysis() bool {
	return strings.TrimSpace(i.Path) != "" || strings.EqualFold(strings.TrimSpace(i.SourceType), "files") || strings.EqualFold(strings.TrimSpace(i.SourceType), "path")
}

// IsLocal returns true if the input specifies a local git repository.
func (i RepoCommitInput) IsLocal() bool {
	return strings.EqualFold(strings.TrimSpace(i.SourceType), "local")
}

// IsGH returns true if the input specifies GitHub CLI (gh) as the fetch source.
func (i RepoCommitInput) IsGH() bool {
	s := strings.ToLower(strings.TrimSpace(i.SourceType))
	return s == "gh" || s == "cli" || s == "github-cli"
}

// NormalizeModelName ensures the model identifier includes a provider prefix like "googleai/".
func NormalizeModelName(model string) string {
	m := strings.TrimSpace(model)
	if m == "" {
		return ""
	}
	if strings.Contains(m, "/") {
		return m
	}
	return "googleai/" + m
}

// ResolveGenkitModel determines the primary model with precedence:
// override (CLI flag/field) > GENKIT_MODEL env > GEMINI_MODEL env > DefaultGenkitModel.
func ResolveGenkitModel(override string) string {
	if m := strings.TrimSpace(override); m != "" {
		return NormalizeModelName(m)
	}
	if env := strings.TrimSpace(os.Getenv("GENKIT_MODEL")); env != "" {
		return NormalizeModelName(env)
	}
	if env := strings.TrimSpace(os.Getenv("GEMINI_MODEL")); env != "" {
		return NormalizeModelName(env)
	}
	return DefaultGenkitModel
}

// ResolveGenkitFallbackModel determines the fallback model with precedence:
// override (CLI flag/field) > GENKIT_FALLBACK_MODEL env > GEMINI_FALLBACK_MODEL env > DefaultGenkitFallbackModel.
func ResolveGenkitFallbackModel(override string) string {
	if m := strings.TrimSpace(override); m != "" {
		return NormalizeModelName(m)
	}
	if env := strings.TrimSpace(os.Getenv("GENKIT_FALLBACK_MODEL")); env != "" {
		return NormalizeModelName(env)
	}
	if env := strings.TrimSpace(os.Getenv("GEMINI_FALLBACK_MODEL")); env != "" {
		return NormalizeModelName(env)
	}
	return DefaultGenkitFallbackModel
}

// WorkflowOutput defines the output structure produced by the summarization workflow.
type WorkflowOutput struct {
	Repo            string              `json:"repo"`
	Branch          string              `json:"branch,omitempty"`
	StartDate       string              `json:"startDate"`
	EndDate         string              `json:"endDate"`
	DayWindow       string              `json:"dayWindow,omitempty"`
	Timezone        string              `json:"timezone,omitempty"`
	CommitCount     int                 `json:"commitCount"`
	FileCount       int                 `json:"fileCount,omitempty"`
	MatchedFiles    []string            `json:"matchedFiles,omitempty"`
	SummaryType     string              `json:"summaryType"`
	Summary         string              `json:"summary"`
	SavedFilePath   string              `json:"savedFilePath,omitempty"`
	SecretsDetected int                 `json:"secretsDetected"`
	SecurityAudit   []scanner.LeakAudit `json:"securityAudit,omitempty"`
	IsFileAnalysis  bool                `json:"isFileAnalysis,omitempty"`
}

// UserPreferences represents user preferences for summary detail and file output.
type UserPreferences struct {
	SummaryMode string `json:"summaryMode"` // "short" or "detailed"
	WriteToFile bool   `json:"writeToFile"`
	Filename    string `json:"filename,omitempty"`
	OutputDir   string `json:"outputDir,omitempty"`
}

// ValidatedDates holds the parsed UTC time range for querying commits.
type ValidatedDates struct {
	Since time.Time
	Until time.Time
}

// VettedCommits holds the sanitized commits and scanning audit results.
type VettedCommits struct {
	Commits []github.CommitDetail `json:"commits"`
	Scan    scanner.ScanResult    `json:"scan"`
}

// VettedSourceFiles holds the sanitized source files and scanning audit results.
type VettedSourceFiles struct {
	Files []SourceFile       `json:"files"`
	Scan  scanner.ScanResult `json:"scan"`
}

// CollectedFilesResult holds the collected source files and representative target name.
type CollectedFilesResult struct {
	Files      []SourceFile `json:"files"`
	TargetName string       `json:"targetName"`
}
