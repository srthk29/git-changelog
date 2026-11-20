package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/srthk29/git-changelog/github"
	"github.com/srthk29/git-changelog/scanner"
	"github.com/srthk29/git-changelog/tracer"

	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/core"
	"github.com/firebase/genkit/go/genkit"
	"github.com/firebase/genkit/go/plugins/googlegenai"
	"github.com/firebase/genkit/go/plugins/middleware"
	"google.golang.org/genai"
)

// PreferencePrompter prompts the user or caller for summary preferences.
type PreferencePrompter func(repo, branch, startDate, endDate string, commitCount int) (UserPreferences, error)

// SummaryGenerator invokes the LLM to generate repository summaries.
type SummaryGenerator func(ctx context.Context, g *genkit.Genkit, prompt string) (string, error)

// FileWriter writes the generated summary to disk.
type FileWriter func(filename string, data []byte, perm os.FileMode) error

// FlowConfig holds injectable workflow components and options.
type FlowConfig struct {
	Prompter        PreferencePrompter
	PathPrompter    PreferencePrompter
	FeaturePrompter PreferencePrompter
	Generator       SummaryGenerator
	Writer          FileWriter
	LocalRepo       github.Repository
	GHRepo          github.Repository
	Scanner         scanner.SecretScanner
	Progress        ProgressReporter
	Tracer          tracer.DependencyTracer
}

// FlowOption configures a FlowConfig for DefineSummarizeCommitsFlow.
type FlowOption func(*FlowConfig)

// WithDependencyTracer configures a custom dependency tracer (e.g. CallGraphTracer or AST Tracer).
func WithDependencyTracer(tr tracer.DependencyTracer) FlowOption {
	return func(cfg *FlowConfig) {
		cfg.Tracer = tr
	}
}

// WithPreferencePrompter configures a custom prompter for interactive preferences.
func WithPreferencePrompter(p PreferencePrompter) FlowOption {
	return func(cfg *FlowConfig) {
		cfg.Prompter = p
	}
}

// WithPathPreferencePrompter configures a custom prompter for path analysis interactive preferences.
func WithPathPreferencePrompter(p PreferencePrompter) FlowOption {
	return func(cfg *FlowConfig) {
		cfg.PathPrompter = p
	}
}

// WithFeaturePreferencePrompter configures a custom prompter for feature flow interactive preferences.
func WithFeaturePreferencePrompter(p PreferencePrompter) FlowOption {
	return func(cfg *FlowConfig) {
		cfg.FeaturePrompter = p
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

// WithProgressReporter configures a custom progress reporter (or spinner) for workflow steps.
func WithProgressReporter(p ProgressReporter) FlowOption {
	return func(cfg *FlowConfig) {
		cfg.Progress = p
	}
}

// DefineSummarizeCommitsFlow registers and returns the Genkit flow for summarizing GitHub commits.
// It accepts a default remote github.Repository and optional FlowOption configurations, enabling idiomatic
// Go dependency injection and effortless testing across remote and local repository workflows.
func DefineSummarizeCommitsFlow(g *genkit.Genkit, repo github.Repository, opts ...FlowOption) *core.Flow[RepoCommitInput, WorkflowOutput, struct{}] {
	cfg := FlowConfig{
		Prompter:        DefaultCLISummaryPrompter,
		PathPrompter:    DefaultCLIPathAnalysisPrompter,
		FeaturePrompter: DefaultCLIFeatureFlowPrompter,
		Generator:       DefaultSummaryGenerator,
		Writer:          os.WriteFile,
		LocalRepo:       github.NewLocalRepository(),
		GHRepo:          github.NewGHCLIRepository(),
		Scanner:         scanner.NewDefaultScanner(),
		Progress:        NoopProgressReporter{},
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.Progress == nil {
		cfg.Progress = NoopProgressReporter{}
	}

	return genkit.DefineFlow(g, "summarizeGithubCommits",
		func(ctx context.Context, input RepoCommitInput) (WorkflowOutput, error) {
			// --- STEP 1: Validate Compulsory Inputs & Date Range ---
			dates, err := ValidateAndNormalizeInput(&input)
			if err != nil {
				return WorkflowOutput{}, err
			}

			if input.IsFeatureTrace() {
				return runFeatureTraceFlow(ctx, g, cfg, repo, input)
			}

			if input.IsPathAnalysis() {
				return runPathAnalysisFlow(ctx, g, cfg, input)
			}

			// --- STEP 2: Read All Commits & File Changes in Date Range (Traced Sub-step) ---
			if input.CacheDir != "" || input.NoCache {
				cs := github.NewFileAuditStore(input.CacheDir, input.NoCache)
				if hr, ok := repo.(*github.HTTPRepository); ok {
					hr.SetCacheStore(cs)
				}
				if ghr, ok := cfg.GHRepo.(*github.GHCLIRepository); ok {
					ghr.SetCacheStore(cs)
				}
			}

			cfg.Progress.Start("Fetching commits and file changes...")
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
				cfg.Progress.Fail(fmt.Sprintf("Failed to fetch commits: %v", err))
				return WorkflowOutput{}, err
			}
			cfg.Progress.Success(fmt.Sprintf("Found %d commit(s)", len(commits)))

			// --- STEP 3: Handle Zero Commits Early ---
			if len(commits) == 0 {
				cfg.Progress.Stop()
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
			cfg.Progress.Start("Scanning git changelog for sensitive secrets...")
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
				cfg.Progress.Fail(fmt.Sprintf("Secret scanning error: %v", err))
				return WorkflowOutput{}, err
			}
			sanitizedCommits := vetted.Commits
			scanResult := vetted.Scan
			if scanResult.TotalLeaks > 0 {
				cfg.Progress.Success(fmt.Sprintf("Security audit completed (%d secret(s) detected and redacted)", scanResult.TotalLeaks))
			} else {
				cfg.Progress.Success("Security audit completed (no secrets detected)")
			}

			// --- STEP 6: Generate Summary via Gemini (Traced Sub-step) ---
			cfg.Progress.Start("Generating senior engineering summary with Gemini...")
			prompt := BuildSummaryPrompt(input.Repo, input.Branch, input.StartDate, input.EndDate, prefs.SummaryMode, sanitizedCommits, input.IsLocal())

			primaryModel := ResolveGenkitModel(input.Model)
			fallbackModel := ResolveGenkitFallbackModel(input.FallbackModel)
			genMeta := &GenerationMeta{
				ModelName:     primaryModel,
				FallbackModel: fallbackModel,
			}
			callCtx := ContextWithGenMeta(ctx, genMeta)

			rawSummary, err := genkit.Run(ctx, "generateSummaryText", func() (string, error) {
				return cfg.Generator(callCtx, g, prompt)
			})
			if err != nil {
				cfg.Progress.Fail(fmt.Sprintf("Summary generation failed: %v", err))
				return WorkflowOutput{}, err
			}
			cfg.Progress.Success("Summary generated successfully")

			// --- STEP 7: Commit Links Integrity (Remote only) ---
			// For local git repositories, clickable URLs for commit hashes are intentionally omitted.
			var summaryBody string
			if input.IsLocal() {
				summaryBody = rawSummary
			} else {
				summaryBody = github.EnsureCommitLinks(rawSummary, input.Repo, sanitizedCommits)
			}

			// Prepend Option A Analysis Metadata Header
			header := BuildCommitSummaryMetadataHeader(input, sanitizedCommits, prefs.SummaryMode, scanResult.TotalLeaks, genMeta)
			summaryText := header + summaryBody

			// --- STEP 8: Optionally Write Summary to a File (Traced Sub-step) ---
			var savedPath string
			if prefs.WriteToFile {
				cfg.Progress.Start("Writing summary to file...")
				savedPath, err = genkit.Run(ctx, "writeSummaryToFile", func() (string, error) {
					targetPath := prefs.Filename
					if prefs.OutputDir != "" && !filepath.IsAbs(targetPath) {
						targetPath = filepath.Join(prefs.OutputDir, targetPath)
					}
					targetPath = ResolveUniqueFilePath(targetPath)
					targetDir := filepath.Dir(targetPath)
					if targetDir != "" && targetDir != "." {
						if err := os.MkdirAll(targetDir, 0755); err != nil {
							return "", fmt.Errorf("failed to create output directory %s: %w", targetDir, err)
						}
					}
					if err := cfg.Writer(targetPath, []byte(summaryText), 0644); err != nil {
						return "", fmt.Errorf("failed to write summary file: %w", err)
					}
					return targetPath, nil
				})
				if err != nil {
					cfg.Progress.Fail(fmt.Sprintf("Failed to write summary: %v", err))
					return WorkflowOutput{}, err
				}
				cfg.Progress.Success(fmt.Sprintf("Summary saved to %s", savedPath))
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

func ptrFloat32(v float32) *float32 {
	return &v
}

// DefaultGenerationContentConfig returns the optimized model generation parameters
// (Temperature: 0.2, TopP: 0.85, TopK: 40, ThinkingLevel: MEDIUM)
// tuned for technical summaries, structured analysis, and Mermaid architecture diagrams.
func DefaultGenerationContentConfig() *genai.GenerateContentConfig {
	return &genai.GenerateContentConfig{
		Temperature: ptrFloat32(0.2),
		TopP:        ptrFloat32(0.85),
		TopK:        ptrFloat32(40.0),
		ThinkingConfig: &genai.ThinkingConfig{
			ThinkingLevel:   genai.ThinkingLevelMedium,
			IncludeThoughts: true,
		},
	}
}

// DefaultSummaryGenerator generates summary text using Genkit's Generate API with retries and fallback models.
func DefaultSummaryGenerator(ctx context.Context, g *genkit.Genkit, prompt string) (string, error) {
	meta := GenMetaFromContext(ctx)
	fallbackModel := ResolveGenkitFallbackModel("")
	if meta != nil && meta.FallbackModel != "" {
		fallbackModel = meta.FallbackModel
	}

	genConfig := DefaultGenerationContentConfig()

	var opts []ai.GenerateOption
	opts = append(opts, ai.WithPrompt(prompt))
	opts = append(opts, ai.WithConfig(genConfig))
	if meta != nil && meta.ModelName != "" {
		opts = append(opts, ai.WithModel(googlegenai.ModelRef(meta.ModelName, genConfig)))
	}
	opts = append(opts, ai.WithUse(
		&middleware.Retry{MaxRetries: 3, InitialDelayMs: 1000, BackoffFactor: 2},
		&middleware.Fallback{Models: []ai.ModelRef{googlegenai.ModelRef(fallbackModel, genConfig)}},
	))

	resp, err := genkit.Generate(ctx, g, opts...)
	if err != nil {
		return "", fmt.Errorf("failed to generate summary: %w", err)
	}
	if meta != nil && resp.Usage != nil {
		meta.ThoughtsTokens = resp.Usage.ThoughtsTokens
	}
	return resp.Text(), nil
}

// runPathAnalysisFlow executes the direct source file or directory analysis workflow.
func runPathAnalysisFlow(ctx context.Context, g *genkit.Genkit, cfg FlowConfig, input RepoCommitInput) (WorkflowOutput, error) {
	// --- STEP 1: Collect files ---
	cfg.Progress.Start(fmt.Sprintf("Collecting and reading source files from %s...", input.Path))
	collectedRes, err := genkit.Run(ctx, "collectSourceFiles", func() (CollectedFilesResult, error) {
		budget := input.MaxBytes
		if budget <= 0 {
			budget = DefaultMaxTextBytes
		}
		files, target, collectErr := CollectSourceFiles(input.Path, budget)
		if collectErr != nil {
			return CollectedFilesResult{}, collectErr
		}
		return CollectedFilesResult{Files: files, TargetName: target}, nil
	})
	if err != nil {
		cfg.Progress.Fail(fmt.Sprintf("Failed to collect files: %v", err))
		return WorkflowOutput{}, err
	}
	files := collectedRes.Files
	targetName := collectedRes.TargetName
	var totalBytes int64
	for _, f := range files {
		totalBytes += f.Size
	}
	cfg.Progress.Success(fmt.Sprintf("Collected %d file(s) for analysis [%s] (%s)", len(files), targetName, FormatBytes(totalBytes)))

	// --- STEP 2: Resolve user preferences ---
	prefs, err := genkit.Run(ctx, "promptUserPreferences", func() (UserPreferences, error) {
		prompter := cfg.PathPrompter
		if prompter == nil {
			prompter = DefaultCLIPathAnalysisPrompter
		}
		return ResolvePreferences(ctx, input, len(files), prompter)
	})
	if err != nil {
		return WorkflowOutput{}, err
	}

	// --- STEP 3: Secret scanning ---
	cfg.Progress.Start("Scanning source files for sensitive secrets...")
	vetted, err := genkit.Run(ctx, "vetAndSanitizeSecrets", func() (VettedSourceFiles, error) {
		changes := make([]github.FileChange, len(files))
		for i, f := range files {
			lines := strings.Split(f.Content, "\n")
			var patchBuilder strings.Builder
			fmt.Fprintf(&patchBuilder, "@@ -0,0 +1,%d @@\n", len(lines))
			for _, line := range lines {
				patchBuilder.WriteString("+")
				patchBuilder.WriteString(line)
				patchBuilder.WriteString("\n")
			}
			changes[i] = github.FileChange{
				Filename: f.Path,
				Patch:    patchBuilder.String(),
			}
		}
		dummyCommit := github.CommitDetail{
			SHA:     "source",
			Message: fmt.Sprintf("Source file analysis for %s", targetName),
			Files:   changes,
		}
		_, res, scanErr := cfg.Scanner.ScanAndSanitize(ctx, []github.CommitDetail{dummyCommit})
		if scanErr != nil {
			return VettedSourceFiles{}, fmt.Errorf("secret scanning failed: %w", scanErr)
		}
		if res.TotalLeaks > 0 && input.FailOnSecrets {
			return VettedSourceFiles{Scan: res}, fmt.Errorf("secret scanning failed: %d sensitive API key(s)/secret(s) detected in source files", res.TotalLeaks)
		}

		sanitizedFiles := make([]SourceFile, len(files))
		for i, f := range files {
			sanitizedContent := f.Content
			if len(res.Leaks) > 0 {
				sanitizedContent = scanner.RedactText(f.Content, res.Leaks)
			}
			sanitizedFiles[i] = SourceFile{
				Path:    f.Path,
				Content: sanitizedContent,
				Size:    int64(len(sanitizedContent)),
			}
		}
		return VettedSourceFiles{Files: sanitizedFiles, Scan: res}, nil
	})
	if err != nil {
		cfg.Progress.Fail(fmt.Sprintf("Secret scanning error: %v", err))
		return WorkflowOutput{}, err
	}
	sanitizedFiles := vetted.Files
	scanResult := vetted.Scan
	if scanResult.TotalLeaks > 0 {
		cfg.Progress.Success(fmt.Sprintf("Security audit completed (%d secret(s) detected and redacted in source files)", scanResult.TotalLeaks))
	} else {
		cfg.Progress.Success("Security audit completed (no secrets detected in source files)")
	}

	// --- STEP 4: Generate LLM analysis ---
	if prefs.SummaryMode == "short" {
		cfg.Progress.Start("Generating executive code summary with Gemini...")
	} else {
		cfg.Progress.Start("Generating detailed code breakdown and senior resume points with Gemini...")
	}
	prompt := BuildFileAnalysisPrompt(targetName, prefs.SummaryMode, sanitizedFiles)
	primaryModel := ResolveGenkitModel(input.Model)
	fallbackModel := ResolveGenkitFallbackModel(input.FallbackModel)
	genMeta := &GenerationMeta{
		ModelName:     primaryModel,
		FallbackModel: fallbackModel,
	}
	callCtx := ContextWithGenMeta(ctx, genMeta)

	rawSummary, err := genkit.Run(ctx, "generateSummaryText", func() (string, error) {
		return cfg.Generator(callCtx, g, prompt)
	})
	if err != nil {
		cfg.Progress.Fail(fmt.Sprintf("Analysis generation failed: %v", err))
		return WorkflowOutput{}, err
	}
	cfg.Progress.Success("Analysis generated successfully")

	header := BuildPathAnalysisMetadataHeader(input, sanitizedFiles, prefs.SummaryMode, scanResult.TotalLeaks, genMeta)
	summaryText := header + rawSummary

	// --- STEP 5: Optionally write to file ---
	var savedPath string
	if prefs.WriteToFile {
		cfg.Progress.Start("Writing analysis to file...")
		savedPath, err = genkit.Run(ctx, "writeSummaryToFile", func() (string, error) {
			targetPath := prefs.Filename
			if prefs.OutputDir != "" && !filepath.IsAbs(targetPath) {
				targetPath = filepath.Join(prefs.OutputDir, targetPath)
			}
			targetPath = ResolveUniqueFilePath(targetPath)
			targetDir := filepath.Dir(targetPath)
			if targetDir != "" && targetDir != "." {
				if err := os.MkdirAll(targetDir, 0755); err != nil {
					return "", fmt.Errorf("failed to create output directory %s: %w", targetDir, err)
				}
			}
			if err := cfg.Writer(targetPath, []byte(summaryText), 0644); err != nil {
				return "", fmt.Errorf("failed to write analysis file: %w", err)
			}
			return targetPath, nil
		})
		if err != nil {
			cfg.Progress.Fail(fmt.Sprintf("Failed to write analysis: %v", err))
			return WorkflowOutput{}, err
		}
		cfg.Progress.Success(fmt.Sprintf("Analysis saved to %s", savedPath))
	}

	return WorkflowOutput{
		Repo:            targetName,
		StartDate:       input.StartDate,
		EndDate:         input.EndDate,
		CommitCount:     len(sanitizedFiles),
		FileCount:       len(sanitizedFiles),
		SummaryType:     prefs.SummaryMode,
		Summary:         summaryText,
		SavedFilePath:   savedPath,
		SecretsDetected: scanResult.TotalLeaks,
		SecurityAudit:   scanResult.Audits,
		IsFileAnalysis:  true,
	}, nil
}

// cloneRemoteRepoShallow clones a git repository shallowly into a temporary directory for static analysis.
func cloneRemoteRepoShallow(ctx context.Context, repoSlug, branch string) (string, error) {
	tempDir, err := os.MkdirTemp("", "feature-trace-clone-*")
	if err != nil {
		return "", err
	}

	cloneURL := fmt.Sprintf("https://github.com/%s.git", repoSlug)
	if token := os.Getenv("GITHUB_TOKEN"); token != "" {
		cloneURL = fmt.Sprintf("https://x-access-token:%s@github.com/%s.git", token, repoSlug)
	}

	args := []string{"clone", "--depth", "1"}
	if branch != "" {
		args = append(args, "--branch", branch)
	}
	args = append(args, cloneURL, tempDir)

	cmd := exec.CommandContext(ctx, "git", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		os.RemoveAll(tempDir)
		return "", fmt.Errorf("git clone failed: %s (%w)", strings.TrimSpace(string(out)), err)
	}

	return tempDir, nil
}

// runFeatureTraceFlow executes symbol-aware transitive import tracing starting from an entry file.
func runFeatureTraceFlow(ctx context.Context, g *genkit.Genkit, cfg FlowConfig, repo github.Repository, input RepoCommitInput) (WorkflowOutput, error) {
	// --- STEP 1: Select and Initialize Dependency Tracer ---
	var tr tracer.DependencyTracer
	var displayTracer string
	maxBytes := input.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxTextBytes
	}
	tracerCfg := tracer.Config{
		MaxDepth:        input.MaxDepth,
		MaxBytes:        maxBytes,
		IncludeSiblings: input.IncludeSiblings,
		IncludeTests:    input.IncludeTests,
	}

	if cfg.Tracer != nil {
		tr = cfg.Tracer
		displayTracer = "Custom Injected Tracer"
	} else if input.UseCallGraph() {
		if input.IsLocal() {
			localDir := input.Repo
			if strings.TrimSpace(localDir) == "" {
				localDir = "."
			}
			displayTracer = "SSA/CHA Call Graph (local)"
			tr = tracer.NewCallGraphTracer(localDir, tracerCfg)
		} else {
			cfg.Progress.Start(fmt.Sprintf("Cloning %s shallowly for compiler-grade call graph analysis...", input.Repo))
			tempDir, cloneErr := cloneRemoteRepoShallow(ctx, input.Repo, input.Branch)
			if cloneErr == nil {
				defer os.RemoveAll(tempDir)
				displayTracer = "SSA/CHA Call Graph (shallow clone)"
				tr = tracer.NewCallGraphTracer(tempDir, tracerCfg)
			} else {
				// Fallback to remote GitHub tree reader with AST
				fmt.Printf("Notice: shallow clone failed (%v). Falling back to GitHub Tree Reader with AST.\n", cloneErr)
				httpRepo, ok := repo.(*github.HTTPRepository)
				if !ok || httpRepo == nil {
					httpRepo = github.NewHTTPRepository()
				}
				reader := github.NewTreeReader(httpRepo, input.Repo, input.Branch)
				displayTracer = "AST Syntax (remote tree fallback)"
				tr = tracer.NewTracer(reader, tracerCfg)
			}
		}
	} else {
		displayTracer = "AST Syntax"
		var reader tracer.FileReader
		if input.IsLocal() {
			localDir := input.Repo
			if strings.TrimSpace(localDir) == "" {
				localDir = "."
			}
			lr, err := tracer.NewLocalFileReader(localDir)
			if err != nil {
				return WorkflowOutput{}, fmt.Errorf("failed to open local repository: %w", err)
			}
			reader = lr
		} else {
			httpRepo, ok := repo.(*github.HTTPRepository)
			if !ok || httpRepo == nil {
				httpRepo = github.NewHTTPRepository()
			}
			reader = github.NewTreeReader(httpRepo, input.Repo, input.Branch)
		}
		tr = tracer.NewTracer(reader, tracerCfg)
	}

	// --- STEP 2: Trace Dependencies (Traced Sub-step) ---
	cfg.Progress.Start(fmt.Sprintf("Tracing end-to-end dependencies from %s [%s]...", input.EntryFile, displayTracer))
	traceRes, err := genkit.Run(ctx, "traceSourceFiles", func() (*tracer.TraceResult, error) {
		return tr.Trace(ctx, input.EntryFile)
	})
	if err != nil {
		cfg.Progress.Fail(fmt.Sprintf("Failed to trace dependencies: %v", err))
		return WorkflowOutput{}, err
	}

	files := make([]SourceFile, len(traceRes.Files))
	matchedFilePaths := make([]string, len(traceRes.Files))
	for i, tf := range traceRes.Files {
		files[i] = SourceFile{
			Path:    tf.Path,
			Content: tf.Content,
			Size:    tf.Size,
		}
		matchedFilePaths[i] = tf.Path
	}
	cfg.Progress.Success(fmt.Sprintf("Traced %d connected source file(s) across module %s (%s)",
		len(files), traceRes.ModulePath, FormatBytes(traceRes.TotalBytes)))

	// Log matched files for debugging
	fmt.Printf("\n📁 Matched Source Files (%d):\n", len(traceRes.Files))
	for i, tf := range traceRes.Files {
		if tf.Depth == 0 {
			fmt.Printf("   [%d] %s (entry point, %s)\n", i+1, tf.Path, FormatBytes(tf.Size))
		} else if len(tf.UsedSymbols) > 0 {
			fmt.Printf("   [%d] %s (depth %d, %s) -> matched symbols: [%s]\n",
				i+1, tf.Path, tf.Depth, FormatBytes(tf.Size), strings.Join(tf.UsedSymbols, ", "))
		} else {
			fmt.Printf("   [%d] %s (depth %d, %s)\n", i+1, tf.Path, tf.Depth, FormatBytes(tf.Size))
		}
	}
	if len(traceRes.SkippedFiles) > 0 {
		fmt.Printf("   ⊘ Pruned/Skipped (%d): %s\n", len(traceRes.SkippedFiles), strings.Join(traceRes.SkippedFiles, ", "))
	}
	fmt.Println()

	// --- STEP 3: Resolve User Preferences ---
	prefs, err := genkit.Run(ctx, "promptUserPreferences", func() (UserPreferences, error) {
		prompter := cfg.FeaturePrompter
		if prompter == nil {
			prompter = DefaultCLIFeatureFlowPrompter
		}
		return ResolvePreferences(ctx, input, len(files), prompter)
	})
	if err != nil {
		return WorkflowOutput{}, err
	}

	// --- STEP 4: Secret Scanning ---
	cfg.Progress.Start("Scanning traced source files for sensitive secrets...")
	vetted, err := genkit.Run(ctx, "vetAndSanitizeSecrets", func() (VettedSourceFiles, error) {
		changes := make([]github.FileChange, len(files))
		for i, f := range files {
			lines := strings.Split(f.Content, "\n")
			var patchBuilder strings.Builder
			fmt.Fprintf(&patchBuilder, "@@ -0,0 +1,%d @@\n", len(lines))
			for _, line := range lines {
				patchBuilder.WriteString("+")
				patchBuilder.WriteString(line)
				patchBuilder.WriteString("\n")
			}
			changes[i] = github.FileChange{
				Filename: f.Path,
				Patch:    patchBuilder.String(),
			}
		}
		dummyCommit := github.CommitDetail{
			SHA:     "trace",
			Message: fmt.Sprintf("Feature trace analysis for %s", input.EntryFile),
			Files:   changes,
		}
		_, res, scanErr := cfg.Scanner.ScanAndSanitize(ctx, []github.CommitDetail{dummyCommit})
		if scanErr != nil {
			return VettedSourceFiles{}, fmt.Errorf("secret scanning failed: %w", scanErr)
		}
		if res.TotalLeaks > 0 && input.FailOnSecrets {
			return VettedSourceFiles{Scan: res}, fmt.Errorf("secret scanning failed: %d sensitive API key(s)/secret(s) detected in source files", res.TotalLeaks)
		}

		sanitizedFiles := make([]SourceFile, len(files))
		for i, f := range files {
			sanitizedContent := f.Content
			if len(res.Leaks) > 0 {
				sanitizedContent = scanner.RedactText(f.Content, res.Leaks)
			}
			sanitizedFiles[i] = SourceFile{
				Path:    f.Path,
				Content: sanitizedContent,
				Size:    int64(len(sanitizedContent)),
			}
		}
		return VettedSourceFiles{Files: sanitizedFiles, Scan: res}, nil
	})
	if err != nil {
		cfg.Progress.Fail(fmt.Sprintf("Secret scanning error: %v", err))
		return WorkflowOutput{}, err
	}
	sanitizedFiles := vetted.Files
	scanResult := vetted.Scan
	if scanResult.TotalLeaks > 0 {
		cfg.Progress.Success(fmt.Sprintf("Security audit completed (%d secret(s) detected and redacted)", scanResult.TotalLeaks))
	} else {
		cfg.Progress.Success("Security audit completed (no secrets detected)")
	}

	// --- STEP 5: Generate Feature Flow Analysis ---
	if prefs.SummaryMode == "short" {
		cfg.Progress.Start("Generating executive architecture summary with Gemini...")
	} else {
		cfg.Progress.Start("Generating end-to-end architecture breakdown and Mermaid diagram with Gemini...")
	}
	prompt := BuildFeatureFlowPrompt(input.Repo, input.Branch, input.EntryFile, traceRes.ModulePath, prefs.SummaryMode, traceRes.CallGraph, sanitizedFiles)
	primaryModel := ResolveGenkitModel(input.Model)
	fallbackModel := ResolveGenkitFallbackModel(input.FallbackModel)
	genMeta := &GenerationMeta{
		ModelName:     primaryModel,
		FallbackModel: fallbackModel,
	}
	callCtx := ContextWithGenMeta(ctx, genMeta)

	rawSummary, err := genkit.Run(ctx, "generateSummaryText", func() (string, error) {
		return cfg.Generator(callCtx, g, prompt)
	})
	if err != nil {
		cfg.Progress.Fail(fmt.Sprintf("Analysis generation failed: %v", err))
		return WorkflowOutput{}, err
	}
	cfg.Progress.Success("Architecture analysis generated successfully")

	header := BuildFeatureFlowMetadataHeader(input, sanitizedFiles, prefs.SummaryMode, scanResult.TotalLeaks, genMeta)
	summaryText := header + rawSummary

	// --- STEP 6: Optionally Write to File ---
	var savedPath string
	if prefs.WriteToFile {
		cfg.Progress.Start("Writing architecture analysis to file...")
		savedPath, err = genkit.Run(ctx, "writeSummaryToFile", func() (string, error) {
			targetPath := prefs.Filename
			if targetPath == "" {
				targetPath = GenerateFeatureFlowFilename(input.EntryFile, prefs.SummaryMode)
			}
			if prefs.OutputDir != "" && !filepath.IsAbs(targetPath) {
				targetPath = filepath.Join(prefs.OutputDir, targetPath)
			}
			targetPath = ResolveUniqueFilePath(targetPath)
			targetDir := filepath.Dir(targetPath)
			if targetDir != "" && targetDir != "." {
				if err := os.MkdirAll(targetDir, 0755); err != nil {
					return "", fmt.Errorf("failed to create output directory %s: %w", targetDir, err)
				}
			}
			if err := cfg.Writer(targetPath, []byte(summaryText), 0644); err != nil {
				return "", fmt.Errorf("failed to write analysis file: %w", err)
			}
			return targetPath, nil
		})
		if err != nil {
			cfg.Progress.Fail(fmt.Sprintf("Failed to write analysis: %v", err))
			return WorkflowOutput{}, err
		}
		cfg.Progress.Success(fmt.Sprintf("Analysis saved to %s", savedPath))
	}

	return WorkflowOutput{
		Repo:            input.Repo,
		Branch:          input.Branch,
		StartDate:       input.StartDate,
		EndDate:         input.EndDate,
		CommitCount:     0,
		FileCount:       len(sanitizedFiles),
		MatchedFiles:    matchedFilePaths,
		SummaryType:     prefs.SummaryMode,
		Summary:         summaryText,
		SavedFilePath:   savedPath,
		SecretsDetected: scanResult.TotalLeaks,
		SecurityAudit:   scanResult.Audits,
		IsFileAnalysis:  true,
	}, nil
}
