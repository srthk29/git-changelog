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
	"strings"
	"syscall"

	"github.com/srthk29/git-changelog/github"
	"github.com/srthk29/git-changelog/scanner"

	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/core"
	"github.com/firebase/genkit/go/genkit"
	"github.com/firebase/genkit/go/plugins/googlegenai"
	"github.com/firebase/genkit/go/plugins/middleware"
)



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
