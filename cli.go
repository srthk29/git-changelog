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
	"path/filepath"
	"strings"

	"github.com/srthk29/git-changelog/github"
)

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
		targetKey := input.Repo
		branchKey := input.Branch
		if input.IsFeatureTrace() {
			targetKey = input.Repo
			if targetKey == "" {
				targetKey = "."
			}
			branchKey = filepath.Base(input.EntryFile)
		} else if input.IsPathAnalysis() {
			targetKey = input.Path
			branchKey = filepath.Base(input.Path)
		}
		if input.WriteToFile && filename == "" {
			if input.IsFeatureTrace() {
				filename = GenerateFeatureFlowFilename(input.EntryFile, mode)
			} else if input.IsPathAnalysis() {
				filename = GenerateAnalysisSummaryFilename(mode, branchKey, input.StartDate)
			} else {
				filename = GenerateCommitSummaryFilename(mode, branchKey, input.StartDate, input.EndDate)
			}
		}
		outputDir := input.OutputDir
		if input.WriteToFile && outputDir == "" {
			if input.IsFeatureTrace() {
				if strings.Contains(targetKey, "/") && !filepath.IsAbs(targetKey) && !strings.HasPrefix(targetKey, ".") {
					outputDir = filepath.Join(DefaultSummaryOutputDir(targetKey), "analysis")
				} else {
					outputDir = DefaultAnalysisOutputDir(targetKey)
				}
			} else if input.IsPathAnalysis() {
				outputDir = DefaultAnalysisOutputDir(targetKey)
			} else {
				outputDir = DefaultSummaryOutputDir(targetKey)
			}
		}
		return UserPreferences{
			SummaryMode: mode,
			WriteToFile: input.WriteToFile,
			Filename:    filename,
			OutputDir:   outputDir,
		}, nil
	}

	if prompter == nil {
		if input.IsFeatureTrace() {
			prompter = DefaultCLIFeatureFlowPrompter
		} else if input.IsPathAnalysis() {
			prompter = DefaultCLIPathAnalysisPrompter
		} else {
			prompter = DefaultCLISummaryPrompter
		}
	}
	targetKey := input.Repo
	branchKey := input.Branch
	if input.IsFeatureTrace() {
		targetKey = input.EntryFile
		branchKey = filepath.Base(input.EntryFile)
	} else if input.IsPathAnalysis() {
		targetKey = input.Path
		branchKey = filepath.Base(input.Path)
	}
	prefs, err := prompter(targetKey, branchKey, input.StartDate, input.EndDate, commitCount)
	if err != nil {
		return UserPreferences{}, err
	}
	if input.Filename != "" {
		prefs.Filename = input.Filename
	}
	if input.OutputDir != "" {
		prefs.OutputDir = input.OutputDir
	} else if prefs.WriteToFile && prefs.OutputDir == "" {
		if input.IsFeatureTrace() {
			if strings.Contains(targetKey, "/") && !filepath.IsAbs(targetKey) && !strings.HasPrefix(targetKey, ".") {
				prefs.OutputDir = filepath.Join(DefaultSummaryOutputDir(targetKey), "analysis")
			} else {
				prefs.OutputDir = DefaultAnalysisOutputDir(targetKey)
			}
		} else if input.IsPathAnalysis() {
			prefs.OutputDir = DefaultAnalysisOutputDir(targetKey)
		} else {
			prefs.OutputDir = DefaultSummaryOutputDir(targetKey)
		}
	}
	return prefs, nil
}

// DefaultCLIFeatureFlowPrompter interactively prompts the user for preferences during end-to-end feature trace.
func DefaultCLIFeatureFlowPrompter(entryFile, branch, startDate, endDate string, fileCount int) (UserPreferences, error) {
	reader := bufio.NewReader(os.Stdin)

	fmt.Printf("Traced %d connected source file(s) starting from %s.\n\n", fileCount, entryFile)
	fmt.Println("Select analysis format:")
	fmt.Println("  [1] Detailed architecture breakdown (with Mermaid diagram, lifecycle, and resume points) (default)")
	fmt.Println("  [2] Executive summary (high-level flow & highlights)")
	modeChoice := readLine(reader, "Choose option (default 1): ")

	mode := "detailed"
	if modeChoice == "2" || strings.EqualFold(modeChoice, "short") {
		mode = "short"
	}

	fileChoice := readLine(reader, "\nWrite architecture analysis to a markdown file? (y/N, default N): ")

	writeToFile := strings.EqualFold(fileChoice, "y") || strings.EqualFold(fileChoice, "yes")
	var filename string
	var outputDir string
	if writeToFile {
		filename = GenerateFeatureFlowFilename(entryFile, mode)
		outputDir = DefaultAnalysisOutputDir(entryFile)
	}

	return UserPreferences{
		SummaryMode: mode,
		WriteToFile: writeToFile,
		Filename:    filename,
		OutputDir:   outputDir,
	}, nil
}

// DefaultCLIPathAnalysisPrompter interactively prompts the user for preferences during direct file/directory analysis.
func DefaultCLIPathAnalysisPrompter(targetPath, branch, startDate, endDate string, fileCount int) (UserPreferences, error) {
	reader := bufio.NewReader(os.Stdin)

	targetDesc := targetPath
	if strings.Contains(targetPath, ",") {
		parts := strings.Split(targetPath, ",")
		targetDesc = fmt.Sprintf("%d specified files", len(parts))
	} else if filepath.IsAbs(targetPath) {
		targetDesc = filepath.Base(filepath.Clean(targetPath))
		if targetDesc == "/" || targetDesc == "." || targetDesc == "" {
			targetDesc = targetPath
		}
	}

	fmt.Printf("\nFound %d file(s) for %s.\n\n", fileCount, targetDesc)
	fmt.Println("Select analysis format:")
	fmt.Println("  [1] Detailed analysis (with TLDR, architecture, code snippets & resume points) (default)")
	fmt.Println("  [2] Executive summary (concise overview)")
	modeChoice := readLine(reader, "Choose option (default 1): ")

	mode := "detailed"
	if modeChoice == "2" || strings.EqualFold(modeChoice, "short") {
		mode = "short"
	}

	fileChoice := readLine(reader, "\nWrite analysis to a markdown file? (y/N, default N): ")

	writeToFile := strings.EqualFold(fileChoice, "y") || strings.EqualFold(fileChoice, "yes")
	var filename string
	var outputDir string
	if writeToFile {
		filename = GenerateAnalysisSummaryFilename(mode, branch, startDate)
		outputDir = DefaultAnalysisOutputDir(targetPath)
	}

	return UserPreferences{
		SummaryMode: mode,
		WriteToFile: writeToFile,
		Filename:    filename,
		OutputDir:   outputDir,
	}, nil
}

// DefaultCLISummaryPrompter interactively prompts the user via stdin for summary mode and file export.
func DefaultCLISummaryPrompter(repo, branch, startDate, endDate string, commitCount int) (UserPreferences, error) {
	reader := bufio.NewReader(os.Stdin)
	repoDesc := FormatRepoDesc(repo, branch)
	dateDesc := FormatDateDesc(startDate, endDate)

	fmt.Printf("\nFound %d commit(s) for %s %s.\n\n", commitCount, repoDesc, dateDesc)
	fmt.Println("Select summary format:")
	fmt.Println("  [1] Executive summary (default)")
	fmt.Println("  [2] Detailed summary (with TLDR, code changes & resume points)")
	modeChoice := readLine(reader, "Choose option (default 1): ")

	mode := "short"
	if modeChoice == "2" || strings.EqualFold(modeChoice, "detailed") {
		mode = "detailed"
	}

	fileChoice := readLine(reader, "\nWrite summary to a markdown file? (y/N, default N): ")

	writeToFile := strings.EqualFold(fileChoice, "y") || strings.EqualFold(fileChoice, "yes")
	var filename string
	var outputDir string
	if writeToFile {
		filename = GenerateCommitSummaryFilename(mode, branch, startDate, endDate)
		outputDir = DefaultSummaryOutputDir(repo)
	}

	return UserPreferences{
		SummaryMode: mode,
		WriteToFile: writeToFile,
		Filename:    filename,
		OutputDir:   outputDir,
	}, nil
}

// ParseCLIFlagsOrPrompt parses command-line flags or prompts the user interactively
// to assemble the RepoCommitInput.
func ParseCLIFlagsOrPrompt() RepoCommitInput {
	repoFlag := flag.String("repo", "", "GitHub repository (owner/repo) or local repository directory path")
	sourceFlag := flag.String("source", "", "Source type: 'gh' (GitHub CLI, default), 'http' (GitHub REST API), or 'local' (local git repository)")
	branchFlag := flag.String("branch", "", "Branch name (leave empty for default branch / current HEAD)")
	startFlag := flag.String("start", "", "Start date in YYYY-MM-DD format")
	endFlag := flag.String("end", "", "End date in YYYY-MM-DD format (defaults to current date)")
	windowFlag := flag.String("day-window", "", "Day boundary window: 'standard' (12:00 AM - 11:59 PM) or '6am' (6:00 AM - 5:59 AM next day)")
	tzFlag := flag.String("tz", "", "Timezone name (defaults to "+DefaultTimezone+", e.g. 'Asia/Kolkata', 'IST', 'UTC')")
	modeFlag := flag.String("mode", "", "Summary mode: 'short' or 'detailed'")
	modelFlag := flag.String("model", "", "Genkit LLM model (e.g. 'gemini-4-hydrogen' or 'googleai/gemini-2.5-flash', overrides GENKIT_MODEL)")
	fallbackModelFlag := flag.String("fallback-model", "", "Genkit fallback LLM model (e.g. 'gemini-3.5-flash-lite', overrides GENKIT_FALLBACK_MODEL)")
	writeFlag := flag.Bool("write", false, "Whether to write summary to a markdown file")
	fileFlag := flag.String("file", "", "Optional filename when saving summary to file")
	pathFlag := flag.String("path", "", "File path, comma-separated files, or directory path for direct code analysis")
	entryFlag := flag.String("entry", "", "Entry-point Go file for symbol-aware transitive import tracing (e.g. cmd/api/handler.go)")
	tracerFlag := flag.String("tracer", "callgraph", "Tracer engine: 'callgraph' (SSA/CHA compiler-grade call graph) or 'ast' (lightweight syntax-only)")
	depthFlag := flag.Int("depth", 0, "Maximum transitive import depth (default 0 for unlimited)")
	siblingsFlag := flag.Bool("siblings", false, "Include intra-package sibling files during feature trace (default false for strict symbol matching)")
	outDirFlag := flag.String("out-dir", "", "Directory to save the summary file (defaults to report/{year}/{month}/{user}/{repo})")
	cacheDirFlag := flag.String("cache-dir", "", "Directory to cache and audit GitHub API requests (defaults to .cache/github)")
	noCacheFlag := flag.Bool("no-cache", false, "Bypass reading from cache (always fetch fresh live responses while saving audits)")
	failOnSecretsFlag := flag.Bool("fail-on-secrets", false, "Abort workflow if sensitive API keys/secrets are detected")
	flag.Parse()

	outDir := strings.TrimSpace(*outDirFlag)
	if outDir != "" {
		if expanded, err := ExpandPath(outDir); err == nil {
			outDir = expanded
		}
	}
	fileVal := strings.TrimSpace(*fileFlag)
	if fileVal != "" {
		if expanded, err := ExpandPath(fileVal); err == nil {
			fileVal = expanded
		}
	}
	cacheDir := strings.TrimSpace(*cacheDirFlag)
	if cacheDir != "" {
		if expanded, err := ExpandPath(cacheDir); err == nil {
			cacheDir = expanded
		}
	}
	noCache := *noCacheFlag
	modelVal := strings.TrimSpace(*modelFlag)
	fallbackModelVal := strings.TrimSpace(*fallbackModelFlag)

	// If entry-point file is provided, run symbol-aware feature trace directly without prompts
	if entryVal := strings.TrimSpace(*entryFlag); entryVal != "" {
		if expanded, err := ExpandPath(entryVal); err == nil {
			entryVal = expanded
		}
		mode := strings.TrimSpace(*modeFlag)
		if mode == "" && *writeFlag {
			mode = "detailed"
		}
		sourceType := strings.TrimSpace(*sourceFlag)
		repoVal := strings.TrimSpace(*repoFlag)
		if sourceType == "" {
			if repoVal == "" || strings.HasPrefix(repoVal, "/") || strings.HasPrefix(repoVal, ".") || strings.HasPrefix(repoVal, "~") {
				sourceType = "local"
				if repoVal == "" {
					repoVal = "."
				}
			} else {
				sourceType = "remote"
			}
		}
		return RepoCommitInput{
			Repo:            repoVal,
			SourceType:      sourceType,
			Branch:          strings.TrimSpace(*branchFlag),
			EntryFile:       entryVal,
			MaxDepth:        *depthFlag,
			IncludeSiblings: *siblingsFlag,
			TracerMode:      strings.TrimSpace(*tracerFlag),
			Model:           modelVal,
			FallbackModel:   fallbackModelVal,
			SummaryMode:     mode,
			WriteToFile:     *writeFlag,
			Filename:        fileVal,
			OutputDir:       outDir,
			CacheDir:        cacheDir,
			NoCache:         noCache,
			FailOnSecrets:   *failOnSecretsFlag,
		}
	}

	// If direct file or directory path is provided, run directly without interactive prompts
	if pathVal := strings.TrimSpace(*pathFlag); pathVal != "" {
		if expanded, err := ExpandPath(pathVal); err == nil {
			pathVal = expanded
		}
		mode := strings.TrimSpace(*modeFlag)
		if mode == "" && *writeFlag {
			mode = "detailed"
		}
		return RepoCommitInput{
			Path:          pathVal,
			SourceType:    "path",
			Model:         modelVal,
			FallbackModel: fallbackModelVal,
			SummaryMode:   mode,
			WriteToFile:   *writeFlag,
			Filename:      fileVal,
			OutputDir:     outDir,
			CacheDir:      cacheDir,
			NoCache:       noCache,
			FailOnSecrets: *failOnSecretsFlag,
		}
	}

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
		return RepoCommitInput{
			Repo:          strings.TrimSpace(*repoFlag),
			SourceType:    sourceType,
			Branch:        strings.TrimSpace(*branchFlag),
			StartDate:     strings.TrimSpace(*startFlag),
			EndDate:       strings.TrimSpace(*endFlag),
			DayWindow:     strings.TrimSpace(*windowFlag),
			Timezone:      strings.TrimSpace(*tzFlag),
			Model:         modelVal,
			FallbackModel: fallbackModelVal,
			SummaryMode:   strings.TrimSpace(*modeFlag),
			WriteToFile:   *writeFlag,
			Filename:      fileVal,
			OutputDir:     outDir,
			CacheDir:      cacheDir,
			NoCache:       noCache,
			FailOnSecrets: *failOnSecretsFlag,
		}
	}

	reader := bufio.NewReader(os.Stdin)

	// --- CLI Prompt Step 1: Select Commit Fetch / Analysis Source ---
	fmt.Println("Select analysis source:")
	fmt.Println("  [1] GitHub CLI (gh) [recommended, uses 'gh auth' login]")
	fmt.Println("  [2] GitHub REST API (http) [uses GITHUB_TOKEN]")
	fmt.Println("  [3] Local Git repository (commit history)")
	fmt.Println("  [4] Direct File(s) / Directory analysis")
	fmt.Println("  [5] End-to-End Feature Trace from Go Entry File")
	sourceChoice := readLine(reader, "Choose option (default 1): ")

	if sourceChoice == "5" || strings.EqualFold(sourceChoice, "trace") {
		fmt.Println("\nSelect repository location:")
		fmt.Println("  [1] Local repository (default)")
		fmt.Println("  [2] Remote GitHub repository")
		locChoice := readLine(reader, "Choose option (default 1): ")

		var repoInput string
		var sourceType string
		var branchInput string
		if locChoice == "2" || strings.EqualFold(locChoice, "remote") || strings.EqualFold(locChoice, "http") {
			sourceType = "remote"
			repoInput = promptNonEmpty(reader, "\nEnter GitHub repository (owner/repo) [required]: ", "Repository cannot be empty.")
			branchInput = readLine(reader, "Enter branch name (leave blank for default / current HEAD): ")
		} else {
			sourceType = "local"
			inputPath := readLine(reader, "\nEnter local repository directory path (default .): ")
			if inputPath == "" {
				inputPath = "."
			}
			cleanPath, err := github.ValidateGitDir(inputPath)
			if err != nil {
				cleanPath = inputPath
			}
			repoInput = cleanPath
		}
		entryInput := promptNonEmpty(reader, "Enter entry-point Go file path [required, e.g. cmd/api/handler.go]: ", "Entry file cannot be empty.")

		fmt.Println("\nSelect tracer engine:")
		fmt.Println("  [1] Call Graph (compiler-grade SSA/CHA, precise reachability) (default)")
		fmt.Println("  [2] AST Syntax (lightweight syntax-only matching)")
		tracerChoice := readLine(reader, "Choose option (default 1): ")
		tracerMode := "callgraph"
		if tracerChoice == "2" || strings.EqualFold(tracerChoice, "ast") {
			tracerMode = "ast"
		} else if strings.TrimSpace(*tracerFlag) != "" {
			tracerMode = strings.TrimSpace(*tracerFlag)
		}
		return RepoCommitInput{
			Repo:            repoInput,
			SourceType:      sourceType,
			Branch:          branchInput,
			EntryFile:       entryInput,
			MaxDepth:        *depthFlag,
			IncludeSiblings: *siblingsFlag,
			TracerMode:      tracerMode,
			Model:           modelVal,
			FallbackModel:   fallbackModelVal,
			SummaryMode:     strings.TrimSpace(*modeFlag),
			WriteToFile:     *writeFlag,
			Filename:        fileVal,
			OutputDir:       outDir,
			CacheDir:        cacheDir,
			NoCache:         noCache,
			FailOnSecrets:   *failOnSecretsFlag,
		}
	}

	if sourceChoice == "4" || strings.EqualFold(sourceChoice, "files") || strings.EqualFold(sourceChoice, "path") {
		pathInput := promptNonEmpty(reader, "Enter file path, comma-separated files, or directory path [required]: ", "Path cannot be empty. Please enter a valid file or directory path.")
		return RepoCommitInput{
			Path:          pathInput,
			SourceType:    "path",
			Model:         modelVal,
			FallbackModel: fallbackModelVal,
			SummaryMode:   strings.TrimSpace(*modeFlag),
			WriteToFile:   *writeFlag,
			Filename:      fileVal,
			OutputDir:     outDir,
			CacheDir:      cacheDir,
			NoCache:       noCache,
			FailOnSecrets: *failOnSecretsFlag,
		}
	}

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

	fmt.Println("\nSelect day boundary window:")
	fmt.Println("  [1] Standard calendar day (12:00 AM - 11:59 PM) (default)")
	fmt.Println("  [2] Late-night shifted day (6:00 AM - 5:59 AM next day)")
	windowChoice := readLine(reader, "Choose option (default 1): ")
	dayWindow := DayWindowStandard
	if windowChoice == "2" || strings.EqualFold(windowChoice, "6am") {
		dayWindow = DayWindow6AM
	}

	return RepoCommitInput{
		Repo:          repoInput,
		SourceType:    sourceType,
		Branch:        branchInput,
		StartDate:     startDateInput,
		EndDate:       endDateInput,
		DayWindow:     dayWindow,
		Timezone:      strings.TrimSpace(*tzFlag),
		Model:         modelVal,
		FallbackModel: fallbackModelVal,
		OutputDir:     outDir,
		CacheDir:      cacheDir,
		NoCache:       noCache,
	}
}

// PrintWorkflowResult displays security audits, summary output, and saved file location to the console.
func PrintWorkflowResult(result WorkflowOutput) {
	if result.SecretsDetected > 0 {
		if result.IsFileAnalysis {
			fmt.Printf("\n⚠️  SECURITY AUDIT WARNING: %d sensitive API key(s)/secret(s) detected in source files!\n", result.SecretsDetected)
		} else {
			fmt.Printf("\n⚠️  SECURITY AUDIT WARNING: %d sensitive API key(s)/secret(s) detected in source code / change log!\n", result.SecretsDetected)
		}
		for _, audit := range result.SecurityAudit {
			loc := audit.Filename
			if audit.Line > 0 {
				loc = fmt.Sprintf("%s:%d", loc, audit.Line)
			}
			if !result.IsFileAnalysis && audit.CommitSHA != "" && audit.CommitSHA != "source" {
				fmt.Printf("   • Commit [%s] - %s: %s (%s - redacted)\n", audit.CommitSHA, loc, audit.RuleID, audit.MaskedSecret)
			} else {
				fmt.Printf("   • %s: %s (%s - redacted)\n", loc, audit.RuleID, audit.MaskedSecret)
			}
		}
		if result.IsFileAnalysis {
			fmt.Println("   -> All detected secrets were safely redacted before passing file contents to Gemini.")
		} else {
			fmt.Println("   -> All detected secrets were safely redacted before passing content to Gemini.")
		}
	}

	if result.IsFileAnalysis {
		fmt.Println("\n================ GENERATED CODE ANALYSIS ================")
	} else {
		fmt.Println("\n================ GENERATED SUMMARY ================")
	}
	fmt.Println(result.Summary)
	fmt.Println("===================================================")
	if len(result.MatchedFiles) > 0 {
		fmt.Printf("\nMatched Source Files (%d):\n", len(result.MatchedFiles))
		for i, f := range result.MatchedFiles {
			fmt.Printf("   %d. %s\n", i+1, f)
		}
	}
	if result.SavedFilePath != "" {
		if result.IsFileAnalysis {
			fmt.Printf("\nAnalysis successfully written to: %s\n", result.SavedFilePath)
		} else {
			fmt.Printf("\nSummary successfully written to: %s\n", result.SavedFilePath)
		}
	}
}
