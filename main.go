package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/srthk29/git-changelog/github"
	"github.com/srthk29/git-changelog/scanner"

	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/core"
	"github.com/firebase/genkit/go/genkit"
	"github.com/firebase/genkit/go/plugins/googlegenai"
	"github.com/firebase/genkit/go/plugins/middleware"
)

// DefaultTimezone specifies the default timezone for date calculations and day boundaries.
// Easily toggle between "Asia/Kolkata" (IST, UTC+05:30) and "UTC" (or any IANA timezone).
var DefaultTimezone = "Asia/Kolkata"

const (
	// DayWindowStandard defines a standard calendar day from 12:00:00 AM to 11:59:59 PM.
	DayWindowStandard = "standard"
	// DayWindow6AM defines a late-night shifted day from 6:00:00 AM to 5:59:59 AM the next day.
	DayWindow6AM = "6am"
)

// GetTimezoneLocation resolves a timezone string into a *time.Location.
// It gracefully falls back to a fixed offset (+05:30) for IST if system tzdata is unavailable.
func GetTimezoneLocation(tzName string) *time.Location {
	trimmed := strings.TrimSpace(tzName)
	if trimmed == "" {
		trimmed = DefaultTimezone
	}
	if strings.EqualFold(trimmed, "UTC") {
		return time.UTC
	}
	if strings.EqualFold(trimmed, "IST") || strings.EqualFold(trimmed, "Asia/Kolkata") || strings.EqualFold(trimmed, "Asia/Calcutta") {
		loc, err := time.LoadLocation("Asia/Kolkata")
		if err == nil {
			return loc
		}
		return time.FixedZone("IST", 5*3600+30*60)
	}
	loc, err := time.LoadLocation(trimmed)
	if err != nil {
		return time.UTC
	}
	return loc
}

// 1. Define Input & Output Schemas for the Genkit Flow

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
	FailOnSecrets bool   `json:"failOnSecrets,omitempty" jsonschema:"description=Whether to abort workflow if sensitive API keys/secrets are detected"`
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

// WorkflowOutput defines the output structure produced by the summarization workflow.
type WorkflowOutput struct {
	Repo            string              `json:"repo"`
	Branch          string              `json:"branch,omitempty"`
	StartDate       string              `json:"startDate"`
	EndDate         string              `json:"endDate"`
	DayWindow       string              `json:"dayWindow,omitempty"`
	Timezone        string              `json:"timezone,omitempty"`
	CommitCount     int                 `json:"commitCount"`
	SummaryType     string              `json:"summaryType"`
	Summary         string              `json:"summary"`
	SavedFilePath   string              `json:"savedFilePath,omitempty"`
	SecretsDetected int                 `json:"secretsDetected"`
	SecurityAudit   []scanner.LeakAudit `json:"securityAudit,omitempty"`
}

// UserPreferences represents user preferences for summary detail and file output.
type UserPreferences struct {
	SummaryMode string `json:"summaryMode"` // "short" or "detailed"
	WriteToFile bool   `json:"writeToFile"`
	Filename    string `json:"filename,omitempty"`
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

// 2. Functional Options & Injectable Dependencies for the Workflow

// PreferencePrompter prompts the user or caller for summary preferences.
type PreferencePrompter func(repo, branch, startDate, endDate string, commitCount int) (UserPreferences, error)

// SummaryGenerator invokes the LLM to generate repository summaries.
type SummaryGenerator func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error)

// FileWriter writes the generated summary to disk.
type FileWriter func(filename string, data []byte, perm os.FileMode) error

// FlowConfig holds injectable workflow components and options.
type FlowConfig struct {
	Prompter  PreferencePrompter
	Generator SummaryGenerator
	Writer    FileWriter
	LocalRepo github.Repository
	GHRepo    github.Repository
	Scanner   scanner.SecretScanner
}

// FlowOption configures a FlowConfig for DefineSummarizeCommitsFlow.
type FlowOption func(*FlowConfig)

// WithPreferencePrompter configures a custom prompter for interactive preferences.
func WithPreferencePrompter(p PreferencePrompter) FlowOption {
	return func(cfg *FlowConfig) {
		cfg.Prompter = p
	}
}

// WithSummaryGenerator configures a custom summary generator (useful for testing or custom models).
func WithSummaryGenerator(gen SummaryGenerator) FlowOption {
	return func(cfg *FlowConfig) {
		cfg.Generator = gen
	}
}

// WithFileWriter configures a custom file writer (useful for testing file persistence).
func WithFileWriter(writer FileWriter) FlowOption {
	return func(cfg *FlowConfig) {
		cfg.Writer = writer
	}
}

// WithLocalRepository configures a custom local git repository implementation.
func WithLocalRepository(lr github.Repository) FlowOption {
	return func(cfg *FlowConfig) {
		cfg.LocalRepo = lr
	}
}

// WithGHRepository configures a custom GitHub CLI repository implementation.
func WithGHRepository(ghRepo github.Repository) FlowOption {
	return func(cfg *FlowConfig) {
		cfg.GHRepo = ghRepo
	}
}

// WithSecretScanner configures a custom secret scanner for vetting git commit diffs.
func WithSecretScanner(s scanner.SecretScanner) FlowOption {
	return func(cfg *FlowConfig) {
		cfg.Scanner = s
	}
}

// 3. Core Genkit Workflow Registration

// DefineSummarizeCommitsFlow registers and returns the Genkit flow for summarizing GitHub commits.
// It accepts a default remote github.Repository and optional FlowOption configurations, enabling idiomatic
// Go dependency injection and effortless testing across remote and local repository workflows.
func DefineSummarizeCommitsFlow(g *genkit.Genkit, repo github.Repository, opts ...FlowOption) *core.Flow[RepoCommitInput, WorkflowOutput, struct{}] {
	cfg := FlowConfig{
		Prompter:  DefaultCLISummaryPrompter,
		Generator: DefaultSummaryGenerator,
		Writer:    os.WriteFile,
		LocalRepo: github.NewLocalRepository(),
		GHRepo:    github.NewGHCLIRepository(),
		Scanner:   scanner.NewDefaultScanner(),
	}
	for _, opt := range opts {
		opt(&cfg)
	}

	return genkit.DefineFlow(g, "summarizeGithubCommits",
		func(ctx context.Context, input RepoCommitInput) (WorkflowOutput, error) {
			// --- STEP 1: Validate Compulsory Inputs & Date Range ---
			dates, err := ValidateAndNormalizeInput(&input)
			if err != nil {
				return WorkflowOutput{}, err
			}

			// --- STEP 2: Read All Commits & File Changes in Date Range (Traced Sub-step) ---
			commits, err := genkit.Run(ctx, "fetchCommitsAndDiffs", func() ([]github.CommitDetail, error) {
				if input.IsLocal() {
					return cfg.LocalRepo.GetCommitsWithChangesInRange(ctx, input.Repo, input.Branch, dates.Since, dates.Until)
				}
				if input.IsGH() {
					if cfg.GHRepo != nil {
						return cfg.GHRepo.GetCommitsWithChangesInRange(ctx, input.Repo, input.Branch, dates.Since, dates.Until)
					}
				}
				return repo.GetCommitsWithChangesInRange(ctx, input.Repo, input.Branch, dates.Since, dates.Until)
			})
			if err != nil {
				return WorkflowOutput{}, err
			}

			// --- STEP 3: Handle Zero Commits Early ---
			if len(commits) == 0 {
				return WorkflowOutput{
					Repo:        input.Repo,
					Branch:      input.Branch,
					StartDate:   input.StartDate,
					EndDate:     input.EndDate,
					CommitCount: 0,
					Summary:     GenerateEmptyCommitsSummary(input.StartDate, input.EndDate),
				}, nil
			}

			// --- STEP 4: Resolve User Preferences (Traced Sub-step) ---
			prefs, err := genkit.Run(ctx, "promptUserPreferences", func() (UserPreferences, error) {
				return ResolvePreferences(ctx, input, len(commits), cfg.Prompter)
			})
			if err != nil {
				return WorkflowOutput{}, err
			}

			// --- STEP 5: Vet Git Change Log for Secrets & API Keys (Traced Sub-step) ---
			vetted, err := genkit.Run(ctx, "vetAndSanitizeSecrets", func() (VettedCommits, error) {
				sanitized, res, scanErr := cfg.Scanner.ScanAndSanitize(ctx, commits)
				if scanErr != nil {
					return VettedCommits{}, fmt.Errorf("secret scanning failed: %w", scanErr)
				}
				if res.TotalLeaks > 0 && input.FailOnSecrets {
					return VettedCommits{Scan: res}, fmt.Errorf("secret scanning failed: %d sensitive API key(s)/secret(s) detected in git change log", res.TotalLeaks)
				}
				return VettedCommits{Commits: sanitized, Scan: res}, nil
			})
			if err != nil {
				return WorkflowOutput{}, err
			}
			sanitizedCommits := vetted.Commits
			scanResult := vetted.Scan

			// --- STEP 6: Generate Summary via Gemini (Traced Sub-step) ---
			prompt := BuildSummaryPrompt(input.Repo, input.Branch, input.StartDate, input.EndDate, prefs.SummaryMode, sanitizedCommits, input.IsLocal())

			rawSummary, err := genkit.Run(ctx, "generateSummaryText", func() (string, error) {
				return cfg.Generator(ctx, g, prompt)
			})
			if err != nil {
				return WorkflowOutput{}, err
			}

			// --- STEP 7: Commit Links Integrity (Remote only) ---
			// For local git repositories, clickable URLs for commit hashes are intentionally omitted.
			var summaryText string
			if input.IsLocal() {
				summaryText = rawSummary
			} else {
				summaryText = github.EnsureCommitLinks(rawSummary, input.Repo, sanitizedCommits)
			}

			// --- STEP 8: Optionally Write Summary to a File (Traced Sub-step) ---
			var savedPath string
			if prefs.WriteToFile {
				savedPath, err = genkit.Run(ctx, "writeSummaryToFile", func() (string, error) {
					if err := cfg.Writer(prefs.Filename, []byte(summaryText), 0644); err != nil {
						return "", fmt.Errorf("failed to write summary file: %w", err)
					}
					return prefs.Filename, nil
				})
				if err != nil {
					return WorkflowOutput{}, err
				}
			}

			// --- STEP 9: Return Structured Workflow Result ---
			return WorkflowOutput{
				Repo:            input.Repo,
				Branch:          input.Branch,
				StartDate:       input.StartDate,
				EndDate:         input.EndDate,
				DayWindow:       input.DayWindow,
				Timezone:        input.Timezone,
				CommitCount:     len(commits),
				SummaryType:     prefs.SummaryMode,
				Summary:         summaryText,
				SavedFilePath:   savedPath,
				SecretsDetected: scanResult.TotalLeaks,
				SecurityAudit:   scanResult.Audits,
			}, nil
		},
	)
}

// 4. Modular Workflow Step Helpers

// ValidateAndNormalizeInput trims inputs, validates repository and date formats,
// defaults missing EndDate to the current date, ensures StartDate <= EndDate,
// and computes the UTC since/until range for querying commits based on active timezone and day window.
func ValidateAndNormalizeInput(input *RepoCommitInput) (ValidatedDates, error) {
	input.Repo = strings.TrimSpace(input.Repo)
	input.SourceType = strings.TrimSpace(input.SourceType)
	input.Branch = strings.TrimSpace(input.Branch)
	input.StartDate = strings.TrimSpace(input.StartDate)
	input.EndDate = strings.TrimSpace(input.EndDate)
	input.SummaryMode = strings.TrimSpace(input.SummaryMode)
	input.Filename = strings.TrimSpace(input.Filename)
	input.DayWindow = strings.TrimSpace(input.DayWindow)
	input.Timezone = strings.TrimSpace(input.Timezone)

	loc := GetTimezoneLocation(input.Timezone)
	if input.Timezone == "" {
		input.Timezone = loc.String()
	}

	if input.DayWindow == "2" || strings.EqualFold(input.DayWindow, DayWindow6AM) {
		input.DayWindow = DayWindow6AM
	} else {
		input.DayWindow = DayWindowStandard
	}

	if input.IsLocal() {
		if input.Repo == "" {
			return ValidatedDates{}, errors.New("compulsory input 'repo' (directory path) cannot be empty")
		}
		cleanDir, err := github.ValidateGitDir(input.Repo)
		if err != nil {
			return ValidatedDates{}, err
		}
		input.Repo = cleanDir
	} else {
		if input.Repo == "" || !strings.Contains(input.Repo, "/") {
			return ValidatedDates{}, errors.New("compulsory input 'repo' must be in 'owner/repo' format")
		}
	}

	if input.StartDate == "" {
		return ValidatedDates{}, errors.New("compulsory input 'startDate' cannot be empty")
	}

	parsedStartDate, err := time.ParseInLocation("2006-01-02", input.StartDate, loc)
	if err != nil {
		return ValidatedDates{}, fmt.Errorf("compulsory input 'startDate' must be in YYYY-MM-DD format: %w", err)
	}

	if input.EndDate == "" {
		now := time.Now().In(loc)
		// For late-night 6 AM shift, if current time is before 6 AM, consider it the previous day's work
		if input.DayWindow == DayWindow6AM && now.Hour() < 6 {
			now = now.Add(-24 * time.Hour)
		}
		input.EndDate = now.Format("2006-01-02")
	}

	parsedEndDate, err := time.ParseInLocation("2006-01-02", input.EndDate, loc)
	if err != nil {
		return ValidatedDates{}, fmt.Errorf("input 'endDate' must be in YYYY-MM-DD format: %w", err)
	}

	if parsedStartDate.After(parsedEndDate) {
		return ValidatedDates{}, fmt.Errorf("startDate (%s) cannot be after endDate (%s)", input.StartDate, input.EndDate)
	}

	var since, until time.Time
	if input.DayWindow == DayWindow6AM {
		// 6:00:00 AM on StartDate to 5:59:59 AM on the day after EndDate
		since = parsedStartDate.Add(6 * time.Hour)
		until = parsedEndDate.Add(24*time.Hour + 6*time.Hour - time.Second)
	} else {
		// 12:00:00 AM on StartDate to 11:59:59 PM on EndDate
		since = parsedStartDate
		until = parsedEndDate.Add(24*time.Hour - time.Second)
	}

	return ValidatedDates{Since: since.UTC(), Until: until.UTC()}, nil
}

// GenerateEmptyCommitsSummary returns the standardized message when no commits are found.
func GenerateEmptyCommitsSummary(startDate, endDate string) string {
	if startDate == endDate {
		return "No commits found on this date."
	}
	return fmt.Sprintf("No commits found in the date range %s to %s.", startDate, endDate)
}

// ResolvePreferences determines the summary mode, file-writing flag, and output filename.
// If input already provides SummaryMode, it uses the provided preferences without interactive prompting.
// Otherwise, it delegates to the prompter function.
func ResolvePreferences(ctx context.Context, input RepoCommitInput, commitCount int, prompter PreferencePrompter) (UserPreferences, error) {
	if input.SummaryMode != "" {
		mode := "short"
		if input.SummaryMode == "2" || strings.EqualFold(input.SummaryMode, "detailed") {
			mode = "detailed"
		}
		filename := input.Filename
		if input.WriteToFile && filename == "" {
			filename = GenerateSummaryFilename(input.Repo, input.Branch, input.StartDate, input.EndDate)
		}
		return UserPreferences{
			SummaryMode: mode,
			WriteToFile: input.WriteToFile,
			Filename:    filename,
		}, nil
	}

	if prompter == nil {
		prompter = DefaultCLISummaryPrompter
	}
	prefs, err := prompter(input.Repo, input.Branch, input.StartDate, input.EndDate, commitCount)
	if err != nil {
		return UserPreferences{}, err
	}
	if input.Filename != "" {
		prefs.Filename = input.Filename
	}
	return prefs, nil
}

// DefaultCLISummaryPrompter interactively prompts the user via stdin for summary mode and file export.
func DefaultCLISummaryPrompter(repo, branch, startDate, endDate string, commitCount int) (UserPreferences, error) {
	reader := bufio.NewReader(os.Stdin)
	repoDesc := FormatRepoDesc(repo, branch)
	dateDesc := FormatDateDesc(startDate, endDate)

	fmt.Printf("\nFound %d commit(s) for %s %s. How would you like the summary?\n", commitCount, repoDesc, dateDesc)
	fmt.Print("Choose [1] Short summary or [2] Detailed summary (with TLDR, code changes & resume points) (default 1): ")
	modeChoice, _ := reader.ReadString('\n')
	modeChoice = strings.TrimSpace(modeChoice)

	mode := "short"
	if modeChoice == "2" || strings.EqualFold(modeChoice, "detailed") {
		mode = "detailed"
	}

	fmt.Print("Write summary to a markdown file? (y/N): ")
	fileChoice, _ := reader.ReadString('\n')
	fileChoice = strings.TrimSpace(strings.ToLower(fileChoice))

	writeToFile := fileChoice == "y" || fileChoice == "yes"
	filename := GenerateSummaryFilename(repo, branch, startDate, endDate)

	return UserPreferences{
		SummaryMode: mode,
		WriteToFile: writeToFile,
		Filename:    filename,
	}, nil
}

// DefaultSummaryGenerator generates summary text using Genkit's Generate API with retries and fallback models.
func DefaultSummaryGenerator(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
	resp, err := genkit.Generate(ctx, g,
		ai.WithPrompt(prompt),
		ai.WithUse(
			&middleware.Retry{MaxRetries: 3, InitialDelayMs: 1000, BackoffFactor: 2},
			&middleware.Fallback{Models: []ai.ModelRef{googlegenai.ModelRef("googleai/gemini-3.5-flash-lite", nil)}},
		),
	)
	if err != nil {
		return "", fmt.Errorf("failed to generate summary: %w", err)
	}
	return resp.Text(), nil
}

// FormatRepoDesc returns a human-readable repository description including branch if specified.
// For local repository filepaths, it cleanly presents the directory base folder.
func FormatRepoDesc(repo, branch string) string {
	displayRepo := repo
	if filepath.IsAbs(repo) {
		displayRepo = filepath.Base(repo)
	}
	if branch != "" {
		return fmt.Sprintf("%s (branch: %s)", displayRepo, branch)
	}
	return displayRepo
}

// FormatDateDesc returns a human-readable date or date range description.
func FormatDateDesc(startDate, endDate string) string {
	if startDate == endDate {
		return fmt.Sprintf("on %s", startDate)
	}
	return fmt.Sprintf("from %s to %s", startDate, endDate)
}

// FormatDateTag returns a slug suitable for filenames representing the date or date range.
func FormatDateTag(startDate, endDate string) string {
	if startDate == endDate {
		return startDate
	}
	return fmt.Sprintf("%s_to_%s", startDate, endDate)
}

// GenerateSummaryFilename produces the standard summary markdown filename based on repo, branch, and dates.
// For local repository filepaths, it uses the directory basename as the prefix.
func GenerateSummaryFilename(repo, branch, startDate, endDate string) string {
	safeRepo := repo
	if filepath.IsAbs(repo) {
		safeRepo = filepath.Base(repo)
	} else {
		safeRepo = strings.ReplaceAll(safeRepo, "/", "_")
	}
	dateTag := FormatDateTag(startDate, endDate)
	if branch != "" {
		safeBranch := strings.ReplaceAll(branch, "/", "_")
		return fmt.Sprintf("summary_%s_%s_%s.md", safeRepo, safeBranch, dateTag)
	}
	return fmt.Sprintf("summary_%s_%s.md", safeRepo, dateTag)
}

// BuildSummaryPrompt constructs the LLM prompt for generating repository activity summaries.
// For local git repositories (isLocal = true), clickable URLs for commit hashes are omitted and commits
// are referenced simply as inline code backticks.
func BuildSummaryPrompt(repo, branch, startDate, endDate, summaryMode string, commits []github.CommitDetail, isLocal ...bool) string {
	local := len(isLocal) > 0 && isLocal[0]
	var commitsDigest string
	if local {
		commitsDigest = github.FormatCommitsDigest(commits)
	} else {
		commitsDigest = github.FormatCommitsDigest(commits, repo)
	}
	repoDesc := FormatRepoDesc(repo, branch)
	dateDesc := FormatDateDesc(startDate, endDate)

	var styleInstruction string
	if summaryMode == "detailed" {
		var commitFormatting string
		if local {
			commitFormatting = `2. Detailed Technical Breakdown & Code Changes (Middle Section - Required):
   - Group the changes logically by module/theme or commit-by-commit.
   - For every commit mentioned, reference its commit ID or short hash formatted as inline code (e.g. ` + "`1d3ae6f`" + `). Do NOT generate URLs or markdown links for commit hashes.
   - Clearly explain what changed in each modified file and describe the architectural, functional, and system design impact.
   - MANDATORY CODE CHANGES: For each modified file or key commit, you MUST include representative code snippets or diff blocks (formatted using markdown code blocks such as ` + "```go" + ` or ` + "```diff" + `) illustrating the exact code changes made (e.g., before/after changes, new structs, modified function signatures, or critical business logic) directly from the provided file diffs.

3. Commit Reference Formatting:
   - Any commit ID or hash mentioned anywhere throughout the summary should be formatted as inline code (e.g. ` + "`1d3ae6f`" + `). Do not create hyperlinks or URLs.`
		} else {
			commitFormatting = fmt.Sprintf(`2. Detailed Technical Breakdown & Code Changes (Middle Section - Required):
   - Group the changes logically by module/theme or commit-by-commit.
   - For every commit mentioned, you MUST format its commit ID as a markdown link pointing directly to its GitHub commit page using the format [<short-sha>](https://github.com/%s/commit/<sha>) (for example, [`+"`1d3ae6f`"+`](https://github.com/%s/commit/1d3ae6f)). Never output bare unlinked commit hashes.
   - Clearly explain what changed in each modified file and describe the architectural, functional, and system design impact.
   - MANDATORY CODE CHANGES: For each modified file or key commit, you MUST include representative code snippets or diff blocks (formatted using markdown code blocks such as `+"```go"+` or `+"```diff"+`) illustrating the exact code changes made (e.g., before/after changes, new structs, modified function signatures, or critical business logic) directly from the provided file diffs.

3. Commit Links Integrity:
   - Any commit ID or hash mentioned anywhere throughout the summary (including in tables, lists, or headers) MUST be a clickable markdown link to the exact GitHub commit URL: [<short-sha>](https://github.com/%s/commit/<sha>).`, repo, repo, repo)
		}

		styleInstruction = fmt.Sprintf(`Provide a comprehensive, senior staff engineer-level technical summary of the activity for %s %s.
Strictly adhere to the following 4 structural requirements:

1. TL;DR (Top Section - Required):
   - Begin immediately at the very top with a "### TL;DR" section.
   - Provide exactly 3 to 4 concise, high-impact bullet points summarizing the core changes, engineering milestones, and primary accomplishments at a glance.

%s

4. Resume Bullet Points for Senior Engineers (Bottom Section - Required):
   - Conclude with a dedicated section at the very bottom titled: "### Resume Bullet Points (Senior Engineer Impact)".
   - Provide 3 to 5 bullet points that an engineer can directly add to their resume for these changes.
   - These bullet points must strictly reflect what technical recruiters and engineering hiring managers look for in Senior / Staff Engineers:
     * Focus on technical leadership, architectural decisions, system reliability, maintainability, scalability, and developer velocity.
     * Use strong, active senior engineering action verbs (e.g. "Architected", "Spearheaded", "Engineered", "Designed", "Streamlined", "Refactored", "Optimized").
     * Follow the Google X-Y-Z formula ("Accomplished [X] as measured by [Y] by doing [Z]") incorporating specific technologies and measurable engineering outcomes derived from the commits and diffs.`,
			repoDesc, dateDesc, commitFormatting)
	} else {
		if local {
			styleInstruction = "Provide a concise, high-level executive summary (3-5 bullet points maximum) capturing the core changes made without low-level file clutter. If you mention any commit ID or hash, format it as inline code (e.g. `1d3ae6f`). Do not create hyperlinks or URLs."
		} else {
			styleInstruction = fmt.Sprintf(`Provide a concise, high-level executive summary (3-5 bullet points maximum) capturing the core changes made without low-level file clutter.
IMPORTANT: If you mention any commit ID or hash, it MUST be formatted as a clickable markdown link to the exact GitHub commit page: [<short-sha>](https://github.com/%s/commit/<sha>). Never output bare unlinked commit hashes.`, repo)
		}
	}

	return fmt.Sprintf(`You are a senior staff engineer reviewing repository activity for %s %s.

%s

Here are the commits and file diffs:
%s`, repoDesc, dateDesc, styleInstruction, commitsDigest)
}

var exitFunc = os.Exit

// readLine reads a single line from reader with the given prompt.
// If the input stream is closed (EOF / Ctrl+D), it cleanly exits with code 0.
func readLine(reader *bufio.Reader, prompt string) string {
	fmt.Print(prompt)
	val, err := reader.ReadString('\n')
	if errors.Is(err, io.EOF) {
		fmt.Println("\nInput stream closed. Exiting.")
		exitFunc(0)
		return ""
	}
	if err != nil {
		log.Fatalf("Error reading input: %v", err)
	}
	return strings.TrimSpace(val)
}

// promptNonEmpty continuously prompts for input until a non-empty string is entered.
func promptNonEmpty(reader *bufio.Reader, prompt, errPrompt string) string {
	for {
		val := readLine(reader, prompt)
		if val != "" {
			return val
		}
		fmt.Println(errPrompt)
	}
}

// 5. CLI Entrypoint

func main() {
	ctx := context.Background()

	// Listen for termination signals (Ctrl+C / SIGTERM) to exit cleanly at any point
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigChan
		fmt.Println("\nOperation cancelled.")
		exitFunc(130)
	}()

	// Parse optional CLI flags for automated or non-interactive runs
	repoFlag := flag.String("repo", "", "GitHub repository (owner/repo) or local repository directory path")
	sourceFlag := flag.String("source", "", "Source type: 'gh' (GitHub CLI, default), 'http' (GitHub REST API), or 'local' (local git repository)")
	branchFlag := flag.String("branch", "", "Branch name (leave empty for default branch / current HEAD)")
	startFlag := flag.String("start", "", "Start date in YYYY-MM-DD format")
	endFlag := flag.String("end", "", "End date in YYYY-MM-DD format (defaults to current date)")
	windowFlag := flag.String("day-window", "", "Day boundary window: 'standard' (12:00 AM - 11:59 PM) or '6am' (6:00 AM - 5:59 AM next day)")
	tzFlag := flag.String("tz", "", "Timezone name (defaults to "+DefaultTimezone+", e.g. 'Asia/Kolkata', 'IST', 'UTC')")
	modeFlag := flag.String("mode", "", "Summary mode: 'short' or 'detailed'")
	writeFlag := flag.Bool("write", false, "Whether to write summary to a markdown file")
	fileFlag := flag.String("file", "", "Optional filename when saving summary to file")
	failOnSecretsFlag := flag.Bool("fail-on-secrets", false, "Abort workflow if sensitive API keys/secrets are detected")
	flag.Parse()

	var input RepoCommitInput

	// If compulsory flags are provided, run directly without interactive prompts
	if strings.TrimSpace(*repoFlag) != "" && strings.TrimSpace(*startFlag) != "" {
		sourceType := strings.TrimSpace(*sourceFlag)
		if sourceType == "" {
			if github.IsGHInstalled() {
				sourceType = "gh"
			} else {
				sourceType = "remote"
			}
		}
		input = RepoCommitInput{
			Repo:          strings.TrimSpace(*repoFlag),
			SourceType:    sourceType,
			Branch:        strings.TrimSpace(*branchFlag),
			StartDate:     strings.TrimSpace(*startFlag),
			EndDate:       strings.TrimSpace(*endFlag),
			DayWindow:     strings.TrimSpace(*windowFlag),
			Timezone:      strings.TrimSpace(*tzFlag),
			SummaryMode:   strings.TrimSpace(*modeFlag),
			WriteToFile:   *writeFlag,
			Filename:      strings.TrimSpace(*fileFlag),
			FailOnSecrets: *failOnSecretsFlag,
		}
	} else {
		reader := bufio.NewReader(os.Stdin)

		// --- CLI Prompt Step 1: Select Commit Fetch Source ---
		fmt.Println("Select commit fetch source:")
		fmt.Println("  [1] GitHub CLI (gh) [recommended, uses 'gh auth' login]")
		fmt.Println("  [2] GitHub REST API (http) [uses GITHUB_TOKEN]")
		fmt.Println("  [3] Local (Git repository)")
		sourceChoice := readLine(reader, "Choose option (default 1): ")

		var sourceType string
		switch {
		case sourceChoice == "2" || strings.EqualFold(sourceChoice, "http") || strings.EqualFold(sourceChoice, "remote"):
			sourceType = "remote"
		case sourceChoice == "3" || strings.EqualFold(sourceChoice, "local"):
			sourceType = "local"
		default:
			sourceType = "gh"
			if !github.IsGHInstalled() {
				fmt.Println("Notice: 'gh' CLI was not found in PATH. Falling back to GitHub REST API (http).")
				sourceType = "remote"
			}
		}

		isLocal := sourceType == "local"

		var repoInput string
		if isLocal {
			for {
				inputPath := readLine(reader, "Enter local repository directory path [required]: ")
				if inputPath == "" {
					fmt.Println("Directory path cannot be empty. Please enter a valid directory path.")
					continue
				}

				cleanPath, err := github.ValidateGitDir(inputPath)
				if err != nil {
					fmt.Printf("Invalid git repository: %v. Please try again.\n", err)
					continue
				}
				repoInput = cleanPath
				break
			}
		} else {
			repoInput = promptNonEmpty(reader, "Enter GitHub repository (owner/repo) [required]: ", "Repository cannot be empty. Please enter a valid owner/repo.")
		}

		branchInput := readLine(reader, "Enter branch name (leave blank for default / current HEAD): ")
		startDateInput := promptNonEmpty(reader, "Enter start date (YYYY-MM-DD) [required]: ", "Start date cannot be empty. Please enter a valid start date.")
		endDateInput := readLine(reader, "Enter end date (YYYY-MM-DD) [leave blank for current date]: ")

		fmt.Println("Select day boundary window:")
		fmt.Println("  [1] Standard calendar day (12:00 AM - 11:59 PM)")
		fmt.Println("  [2] Late-night shifted day (6:00 AM - 5:59 AM next day)")
		windowChoice := readLine(reader, "Choose option (default 1): ")
		dayWindow := DayWindowStandard
		if windowChoice == "2" || strings.EqualFold(windowChoice, "6am") {
			dayWindow = DayWindow6AM
		}

		input = RepoCommitInput{
			Repo:       repoInput,
			SourceType: sourceType,
			Branch:     branchInput,
			StartDate:  startDateInput,
			EndDate:    endDateInput,
			DayWindow:  dayWindow,
			Timezone:   strings.TrimSpace(*tzFlag),
		}
	}

	// Initialize Genkit and workflow flow after gathering/validating inputs
	g := genkit.Init(ctx,
		genkit.WithPlugins(&googlegenai.GoogleAI{}),
		genkit.WithDefaultModel("googleai/gemini-flash-latest"),
	)

	// Initialize GitHub remote, local, and GitHub CLI repositories
	remoteRepo := github.NewRepository()
	localRepo := github.NewLocalRepository()
	ghRepo := github.NewGHCLIRepository()
	summarizeCommitsFlow := DefineSummarizeCommitsFlow(g, remoteRepo,
		WithLocalRepository(localRepo),
		WithGHRepository(ghRepo),
	)

	result, err := summarizeCommitsFlow.Run(ctx, input)
	if err != nil {
		log.Fatalf("Workflow error: %v", err)
	}

	if result.SecretsDetected > 0 {
		fmt.Printf("\n⚠️  SECURITY AUDIT WARNING: %d sensitive API key(s)/secret(s) detected in git change log!\n", result.SecretsDetected)
		for _, audit := range result.SecurityAudit {
			loc := audit.Filename
			if audit.Line > 0 {
				loc = fmt.Sprintf("%s:%d", loc, audit.Line)
			}
			fmt.Printf("   • Commit [%s] - %s: %s (%s - redacted)\n", audit.CommitSHA, loc, audit.RuleID, audit.MaskedSecret)
		}
		fmt.Println("   -> All detected secrets were safely redacted before passing diffs to Gemini.")
	}

	fmt.Println("\n================ GENERATED SUMMARY ================")
	fmt.Println(result.Summary)
	fmt.Println("===================================================")
	if result.SavedFilePath != "" {
		fmt.Printf("\nSummary successfully written to: %s\n", result.SavedFilePath)
	}
}
