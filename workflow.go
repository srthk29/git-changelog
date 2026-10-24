package main

import (
	"context"
	"fmt"
	"os"

	"github.com/srthk29/git-changelog/github"
	"github.com/srthk29/git-changelog/scanner"

	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/core"
	"github.com/firebase/genkit/go/genkit"
	"github.com/firebase/genkit/go/plugins/googlegenai"
	"github.com/firebase/genkit/go/plugins/middleware"
)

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
