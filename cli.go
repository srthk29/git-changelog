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

type cliFlags struct {
	repoFlag            *string
	sourceFlag          *string
	localFlag           *bool
	branchFlag          *string
	startFlag           *string
	startDateFlag       *string
	dateFlag            *string
	endFlag             *string
	endDateFlag         *string
	windowFlag          *string
	dayWindowFlag       *string
	tzFlag              *string
	timezoneFlag        *string
	modeFlag            *string
	modelFlag           *string
	fallbackModelFlag   *string
	writeFlag           *bool
	fileFlag            *string
	filenameFlag        *string
	pathFlag            *string
	entryFlag           *string
	tracerFlag          *string
	depthFlag           *int
	siblingsFlag        *bool
	includeSiblingsFlag *bool
	testsFlag           *bool
	includeTestsFlag    *bool
	maxBytesFlag        *int64
	budgetFlag          *int64
	outDirFlag          *string
	outputDirFlag       *string
	outputFlag          *string
	cacheDirFlag        *string
	noCacheFlag         *bool
	failOnSecretsFlag   *bool
}

func setupFlagSet(fs *flag.FlagSet) *cliFlags {
	flags := &cliFlags{}
	flags.repoFlag = fs.String("repo", "", "GitHub repository (owner/repo) or local repository directory path")
	flags.sourceFlag = fs.String("source", "", "Source type: 'gh' (GitHub CLI, default), 'http' (GitHub REST API), or 'local' (local git repository)")
	flags.localFlag = fs.Bool("local", false, "Use local git repository (equivalent to -source local -repo .)")
	flags.branchFlag = fs.String("branch", "", "Branch name (leave empty for default branch / current HEAD)")

	flags.startFlag = fs.String("start", "", "Start date in YYYY-MM-DD format")
	flags.startDateFlag = fs.String("start-date", "", "Alias for -start")
	flags.dateFlag = fs.String("date", "", "Single date in YYYY-MM-DD format (sets both start and end date)")
	flags.endFlag = fs.String("end", "", "End date in YYYY-MM-DD format (defaults to current date)")
	flags.endDateFlag = fs.String("end-date", "", "Alias for -end")

	flags.dayWindowFlag = fs.String("day-window", "", "Day boundary window: 'standard' (12:00 AM - 11:59 PM) or '6am' (6:00 AM - 5:59 AM next day)")
	flags.windowFlag = fs.String("window", "", "Alias for -day-window ('standard' or '6am')")

	flags.tzFlag = fs.String("tz", "", "Timezone name (defaults to "+DefaultTimezone+", e.g. 'Asia/Kolkata', 'IST', 'UTC')")
	flags.timezoneFlag = fs.String("timezone", "", "Alias for -tz")

	flags.modeFlag = fs.String("mode", "", "Summary mode: 'short' or 'detailed'")
	flags.modelFlag = fs.String("model", "", "Genkit LLM model (e.g. 'gemini-4-hydrogen' or 'googleai/gemini-2.5-flash', overrides GENKIT_MODEL)")
	flags.fallbackModelFlag = fs.String("fallback-model", "", "Genkit fallback LLM model (e.g. 'gemini-3.5-flash-lite', overrides GENKIT_FALLBACK_MODEL)")
	flags.writeFlag = fs.Bool("write", false, "Whether to write summary to a markdown file")
	flags.fileFlag = fs.String("file", "", "Optional filename when saving summary to file")
	flags.filenameFlag = fs.String("filename", "", "Alias for -file")

	flags.pathFlag = fs.String("path", "", "File path, comma-separated files, or directory path for direct code analysis")

	flags.entryFlag = fs.String("entry", "", "Entry-point Go file for symbol-aware transitive import tracing (e.g. cmd/api/handler.go)")
	flags.tracerFlag = fs.String("tracer", "callgraph", "Tracer engine: 'callgraph' (SSA/CHA compiler-grade call graph) or 'ast' (lightweight syntax-only)")
	flags.depthFlag = fs.Int("depth", 0, "Maximum transitive import depth (default 0 for unlimited)")
	flags.siblingsFlag = fs.Bool("siblings", false, "Include intra-package sibling files during feature trace (default false for strict symbol matching)")
	flags.includeSiblingsFlag = fs.Bool("include-siblings", false, "Alias for -siblings")
	flags.testsFlag = fs.Bool("tests", false, "Include *_test.go test files during feature trace")
	flags.includeTestsFlag = fs.Bool("include-tests", false, "Alias for -tests")

	flags.maxBytesFlag = fs.Int64("max-bytes", 0, "Maximum total source byte budget for feature trace or file analysis (default ~500KB)")
	flags.budgetFlag = fs.Int64("budget", 0, "Alias for -max-bytes")

	flags.outDirFlag = fs.String("out-dir", "", "Directory to save the summary file (defaults to report/{year}/{month}/{user}/{repo})")
	flags.outputDirFlag = fs.String("output-dir", "", "Alias for -out-dir")
	flags.outputFlag = fs.String("output", "", "Alias for -out-dir")

	flags.cacheDirFlag = fs.String("cache-dir", "", "Directory to cache and audit GitHub API requests (defaults to .cache/github)")
	flags.noCacheFlag = fs.Bool("no-cache", false, "Bypass reading from cache (always fetch fresh live responses while saving audits)")
	flags.failOnSecretsFlag = fs.Bool("fail-on-secrets", false, "Abort workflow if sensitive API keys/secrets are detected")

	return flags
}

func cliUsageHelp() string {
	return fmt.Sprintf(`Git Changelog & Code Architecture Intelligence Agent

USAGE:
  git-changelog [flags]

WORKFLOW FLOWS & EXAMPLES:
  Flow 1: Git Commits Summarization Flow
    git-changelog -repo owner/repo -start 2026-10-18 -end 2026-10-20 -mode detailed -write
    git-changelog -repo . -source local -start 2026-10-18 -mode detailed -write
    git-changelog -local -date 2026-10-18 -write

  Flow 2: Direct File(s) & Directory Code Analysis Flow
    git-changelog -path "main.go,cli.go" -mode detailed -write
    git-changelog -path "./scanner" -mode detailed -write
    git-changelog -path "scanner/*.go" -max-bytes 1048576 -write

  Flow 3: End-to-End Feature Flow & Call-Graph Trace Flow
    git-changelog -entry "cmd/api/handler.go" -tracer callgraph -mode detailed -write
    git-changelog -entry "main.go" -depth 2 -siblings -tests -write
    git-changelog -repo owner/repo -entry "cmd/server/main.go" -write

FLAGS BY CATEGORY:

Flow Selection & Repository Targets:
  -repo string
        GitHub repository (owner/repo) or local git repository path (defaults to .)
  -source string
        Source type: 'gh' (GitHub CLI, default), 'http' (REST API), or 'local' (local git)
  -local
        Shorthand flag to analyze local git repository in current directory
  -branch string
        Git branch name to target (defaults to repository default or current HEAD)
  -path string
        File path, comma-separated files, glob pattern, or directory path for direct code analysis (Flow 2)
  -entry string
        Entry-point Go file for symbol-aware feature flow & call-graph tracing (Flow 3)

Dates & Day Boundary Windows (Flow 1):
  -start string, -start-date string
        Start date in YYYY-MM-DD format (required for commit summarization)
  -date string
        Single date in YYYY-MM-DD format (sets both start and end date)
  -end string, -end-date string
        End date in YYYY-MM-DD format (optional, defaults to current date)
  -day-window string, -window string
        Day boundary window: 'standard' (12:00 AM - 11:59 PM) or '6am' (6:00 AM - 5:59 AM next day)
  -tz string, -timezone string
        Timezone identifier (defaults to %s, e.g. 'Asia/Kolkata', 'IST', 'UTC')

Feature Tracing & Code Traversal (Flow 3):
  -tracer string
        Tracer engine: 'callgraph' (SSA/CHA compiler call graph) or 'ast' (lightweight syntax) (default "callgraph")
  -depth int
        Maximum transitive import depth (default 0 for unlimited)
  -siblings, -include-siblings
        Include intra-package sibling files during feature trace
  -tests, -include-tests
        Include *_test.go test files during feature trace

Byte Budget & Limits (Flow 2 & Flow 3):
  -max-bytes int, -budget int
        Maximum source code byte budget for analysis or feature tracing (default ~500KB)

Summary & Output Formatting (All Flows):
  -mode string
        Summary mode: 'detailed' (deep breakdown, code snippets) or 'short' (concise executive overview)
  -write
        Whether to write the generated summary or analysis to a markdown file on disk
  -file string, -filename string
        Custom filename when saving markdown report
  -out-dir string, -output-dir string, -output string
        Directory to save the markdown file (defaults to report/{year}/{month}/{user}/{repo})

LLM Models & Fallbacks (All Flows):
  -model string
        Primary Genkit LLM model (overrides GENKIT_MODEL / GEMINI_MODEL)
  -fallback-model string
        Fallback Genkit LLM model on failure (overrides GENKIT_FALLBACK_MODEL / GEMINI_FALLBACK_MODEL)

Caching & Security (Flow 1 & Remote):
  -cache-dir string
        Directory to cache and audit GitHub API requests (default .cache/github)
  -no-cache
        Bypass reading from cache (always fetch fresh live responses while saving audits)
  -fail-on-secrets
        Abort workflow immediately if sensitive API keys/secrets are detected
`, DefaultTimezone)
}

// ParseCLIFlags parses command-line flags and returns the populated RepoCommitInput
// if a direct non-interactive flow was triggered. If no flow was triggered, it returns
// (RepoCommitInput{}, false, nil) signaling that interactive prompts should proceed.
func ParseCLIFlags(args []string) (RepoCommitInput, bool, error) {
	fs := flag.NewFlagSet("git-changelog", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), cliUsageHelp())
	}
	cf := setupFlagSet(fs)
	if err := fs.Parse(args); err != nil {
		return RepoCommitInput{}, false, err
	}

	outDir := strings.TrimSpace(*cf.outDirFlag)
	if outDir == "" {
		outDir = strings.TrimSpace(*cf.outputDirFlag)
	}
	if outDir == "" {
		outDir = strings.TrimSpace(*cf.outputFlag)
	}
	if outDir != "" {
		if expanded, err := ExpandPath(outDir); err == nil {
			outDir = expanded
		}
	}

	fileVal := strings.TrimSpace(*cf.fileFlag)
	if fileVal == "" {
		fileVal = strings.TrimSpace(*cf.filenameFlag)
	}
	if fileVal != "" {
		if expanded, err := ExpandPath(fileVal); err == nil {
			fileVal = expanded
		}
	}

	cacheDir := strings.TrimSpace(*cf.cacheDirFlag)
	if cacheDir != "" {
		if expanded, err := ExpandPath(cacheDir); err == nil {
			cacheDir = expanded
		}
	}
	noCache := *cf.noCacheFlag
	modelVal := strings.TrimSpace(*cf.modelFlag)
	fallbackModelVal := strings.TrimSpace(*cf.fallbackModelFlag)
	failOnSecrets := *cf.failOnSecretsFlag

	includeSiblings := *cf.siblingsFlag || *cf.includeSiblingsFlag
	includeTests := *cf.testsFlag || *cf.includeTestsFlag
	maxBytes := *cf.maxBytesFlag
	if maxBytes <= 0 {
		maxBytes = *cf.budgetFlag
	}

	windowVal := strings.TrimSpace(*cf.dayWindowFlag)
	if windowVal == "" {
		windowVal = strings.TrimSpace(*cf.windowFlag)
	}
	tzVal := strings.TrimSpace(*cf.tzFlag)
	if tzVal == "" {
		tzVal = strings.TrimSpace(*cf.timezoneFlag)
	}

	startDate := strings.TrimSpace(*cf.startFlag)
	if startDate == "" {
		startDate = strings.TrimSpace(*cf.startDateFlag)
	}
	endDate := strings.TrimSpace(*cf.endFlag)
	if endDate == "" {
		endDate = strings.TrimSpace(*cf.endDateFlag)
	}
	dateVal := strings.TrimSpace(*cf.dateFlag)
	if dateVal != "" {
		if startDate == "" {
			startDate = dateVal
		}
		if endDate == "" {
			endDate = dateVal
		}
	}

	repoVal := strings.TrimSpace(*cf.repoFlag)
	sourceType := strings.TrimSpace(*cf.sourceFlag)
	isLocal := *cf.localFlag

	if isLocal {
		sourceType = "local"
		if repoVal == "" {
			repoVal = "."
		}
	} else if repoVal != "" && sourceType == "" {
		if repoVal == "." || strings.HasPrefix(repoVal, "/") || strings.HasPrefix(repoVal, ".") || strings.HasPrefix(repoVal, "~") {
			sourceType = "local"
		}
	}

	mode := strings.TrimSpace(*cf.modeFlag)
	writeFlag := *cf.writeFlag

	// Flow 3: If entry-point file is provided, run symbol-aware feature trace directly without prompts
	if entryVal := strings.TrimSpace(*cf.entryFlag); entryVal != "" {
		if expanded, err := ExpandPath(entryVal); err == nil {
			entryVal = expanded
		}
		if mode == "" && writeFlag {
			mode = "detailed"
		}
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
			Branch:          strings.TrimSpace(*cf.branchFlag),
			EntryFile:       entryVal,
			MaxDepth:        *cf.depthFlag,
			IncludeSiblings: includeSiblings,
			IncludeTests:    includeTests,
			MaxBytes:        maxBytes,
			TracerMode:      strings.TrimSpace(*cf.tracerFlag),
			Model:           modelVal,
			FallbackModel:   fallbackModelVal,
			SummaryMode:     mode,
			WriteToFile:     writeFlag,
			Filename:        fileVal,
			OutputDir:       outDir,
			CacheDir:        cacheDir,
			NoCache:         noCache,
			FailOnSecrets:   failOnSecrets,
		}, true, nil
	}

	// Flow 2: If direct file or directory path is provided, run directly without interactive prompts
	if pathVal := strings.TrimSpace(*cf.pathFlag); pathVal != "" {
		if expanded, err := ExpandPath(pathVal); err == nil {
			pathVal = expanded
		}
		if mode == "" && writeFlag {
			mode = "detailed"
		}
		return RepoCommitInput{
			Path:          pathVal,
			SourceType:    "path",
			MaxBytes:      maxBytes,
			Model:         modelVal,
			FallbackModel: fallbackModelVal,
			SummaryMode:   mode,
			WriteToFile:   writeFlag,
			Filename:      fileVal,
			OutputDir:     outDir,
			CacheDir:      cacheDir,
			NoCache:       noCache,
			FailOnSecrets: failOnSecrets,
		}, true, nil
	}

	// Flow 1: If compulsory flags are provided, run directly without interactive prompts
	if startDate != "" {
		if repoVal == "" {
			if isLocal || sourceType == "local" {
				repoVal = "."
				sourceType = "local"
			} else if _, err := github.ValidateGitDir("."); err == nil {
				repoVal = "."
				sourceType = "local"
			}
		}
		if repoVal != "" {
			if sourceType == "" {
				if repoVal == "." || strings.HasPrefix(repoVal, "/") || strings.HasPrefix(repoVal, ".") || strings.HasPrefix(repoVal, "~") {
					sourceType = "local"
				} else if github.IsGHInstalled() {
					sourceType = "gh"
				} else {
					sourceType = "remote"
				}
			}
			return RepoCommitInput{
				Repo:          repoVal,
				SourceType:    sourceType,
				Branch:        strings.TrimSpace(*cf.branchFlag),
				StartDate:     startDate,
				EndDate:       endDate,
				DayWindow:     windowVal,
				Timezone:      tzVal,
				Model:         modelVal,
				FallbackModel: fallbackModelVal,
				SummaryMode:   mode,
				WriteToFile:   writeFlag,
				Filename:      fileVal,
				OutputDir:     outDir,
				CacheDir:      cacheDir,
				NoCache:       noCache,
				FailOnSecrets: failOnSecrets,
			}, true, nil
		}
	}

	return RepoCommitInput{}, false, nil
}

// ParseCLIFlagsOrPrompt parses command-line flags or prompts the user interactively
// to assemble the RepoCommitInput.
func ParseCLIFlagsOrPrompt() RepoCommitInput {
	input, provided, err := ParseCLIFlags(os.Args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			exitFunc(0)
			return RepoCommitInput{}
		}
		fmt.Fprintf(os.Stderr, "Error parsing flags: %v\n", err)
		exitFunc(1)
		return RepoCommitInput{}
	}
	if provided {
		return input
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
		}
		return RepoCommitInput{
			Repo:       repoInput,
			SourceType: sourceType,
			Branch:     branchInput,
			EntryFile:  entryInput,
			TracerMode: tracerMode,
		}
	}

	if sourceChoice == "4" || strings.EqualFold(sourceChoice, "files") || strings.EqualFold(sourceChoice, "path") {
		pathInput := promptNonEmpty(reader, "Enter file path, comma-separated files, or directory path [required]: ", "Path cannot be empty. Please enter a valid file or directory path.")
		return RepoCommitInput{
			Path:       pathInput,
			SourceType: "path",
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
		Repo:       repoInput,
		SourceType: sourceType,
		Branch:     branchInput,
		StartDate:  startDateInput,
		EndDate:    endDateInput,
		DayWindow:  dayWindow,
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
