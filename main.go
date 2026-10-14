package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"genkit-github-summary/github"

	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/core"
	"github.com/firebase/genkit/go/genkit"
	"github.com/firebase/genkit/go/plugins/googlegenai"
	"github.com/firebase/genkit/go/plugins/middleware"
)

// 1. Define Input & Output Schemas for the Genkit Flow
type RepoCommitInput struct {
	Repo   string `json:"repo" jsonschema:"description=GitHub repository in owner/repo format,required"`
	Branch string `json:"branch,omitempty" jsonschema:"description=Branch name (leave empty for default branch)"`
	Date   string `json:"date" jsonschema:"description=Target date in YYYY-MM-DD format,required"`
}

type WorkflowOutput struct {
	Repo          string `json:"repo"`
	Branch        string `json:"branch,omitempty"`
	Date          string `json:"date"`
	CommitCount   int    `json:"commitCount"`
	SummaryType   string `json:"summaryType"`
	Summary       string `json:"summary"`
	SavedFilePath string `json:"savedFilePath,omitempty"`
}

// UserPreferences holds the interactive choices made in Step 3
type UserPreferences struct {
	SummaryMode string // "short" or "detailed"
	WriteToFile bool
	Filename    string
}

type AskPreferencesInput struct {
	CommitCount int    `json:"commitCount"`
	Repo        string `json:"repo"`
	Branch      string `json:"branch,omitempty"`
	Date        string `json:"date"`
}

type UserPreferenceResponse struct {
	SummaryMode string `json:"summaryMode"` // "short" or "detailed"
	WriteToFile bool   `json:"writeToFile"`
}

// DefineSummarizeCommitsFlow registers and returns the Genkit flow for summarizing GitHub commits.
// It accepts a github.Repository interface, enabling idiomatic Go dependency injection and effortless testing.
func DefineSummarizeCommitsFlow(g *genkit.Genkit, repo github.Repository) *core.Flow[RepoCommitInput, WorkflowOutput, struct{}] {
	return genkit.DefineFlow(g, "summarizeGithubCommits",
		func(ctx context.Context, input RepoCommitInput) (WorkflowOutput, error) {
			// --- STEP 1: Validate Compulsory Inputs ---
			input.Repo = strings.TrimSpace(input.Repo)
			input.Branch = strings.TrimSpace(input.Branch)
			input.Date = strings.TrimSpace(input.Date)
			if input.Repo == "" || !strings.Contains(input.Repo, "/") {
				return WorkflowOutput{}, errors.New("compulsory input 'repo' must be in 'owner/repo' format")
			}
			parsedDate, err := time.Parse("2006-01-02", input.Date)
			if err != nil {
				return WorkflowOutput{}, fmt.Errorf("compulsory input 'date' must be in YYYY-MM-DD format: %w", err)
			}

			// --- STEP 2: Read All Commits & File Changes on That Date (Traced Sub-step) ---
			commits, err := genkit.Run(ctx, "fetchGithubCommitsAndDiffs", func() ([]github.CommitDetail, error) {
				return repo.GetCommitsWithChanges(ctx, input.Repo, input.Branch, parsedDate)
			})
			if err != nil {
				return WorkflowOutput{}, err
			}

			if len(commits) == 0 {
				return WorkflowOutput{
					Repo:        input.Repo,
					Branch:      input.Branch,
					Date:        input.Date,
					CommitCount: 0,
					Summary:     "No commits found on this date.",
				}, nil
			}

			commitsDigest := github.FormatCommitsDigest(commits)

			// --- STEP 3A: Ask User for Summary Style & File Output Option ---
			prefs, err := genkit.Run(ctx, "promptUserPreferences", func() (UserPreferences, error) {
				return askUserPreferences(input.Repo, input.Branch, input.Date, len(commits))
			})
			if err != nil {
				return WorkflowOutput{}, err
			}

			// --- STEP 3B: Generate Short or Detailed Summary via Gemini ---
			var styleInstruction string
			if prefs.SummaryMode == "detailed" {
				styleInstruction = `Provide a comprehensive, detailed technical summary:
- Group changes logically or commit-by-commit.
- Explain what changed in each modified file and the architectural or functional impact.
- Highlight notable additions, bug fixes, or refactorings.`
			} else {
				styleInstruction = `Provide a concise, high-level executive summary (3-5 bullet points maximum) capturing the core changes made on this date without low-level file clutter.`
			}

			repoDesc := input.Repo
			if input.Branch != "" {
				repoDesc = fmt.Sprintf("%s (branch: %s)", input.Repo, input.Branch)
			}

			prompt := fmt.Sprintf(`You are a senior staff engineer reviewing repository activity for %s on %s.

%s

Here are the commits and file diffs for that date:
%s`, repoDesc, input.Date, styleInstruction, commitsDigest)

			resp, err := genkit.Generate(ctx, g,
				ai.WithPrompt(prompt),
				ai.WithUse(
					&middleware.Retry{MaxRetries: 3, InitialDelayMs: 1000, BackoffFactor: 2},
					&middleware.Fallback{Models: []ai.ModelRef{googlegenai.ModelRef("googleai/gemini-3.5-flash-lite", nil)}},
				),
			)
			if err != nil {
				return WorkflowOutput{}, fmt.Errorf("failed to generate summary: %w", err)
			}

			summaryText := resp.Text()

			// --- STEP 3C: Optionally Write Summary to a File (Traced Sub-step) ---
			var savedPath string
			if prefs.WriteToFile {
				savedPath, err = genkit.Run(ctx, "writeSummaryToFile", func() (string, error) {
					if err := os.WriteFile(prefs.Filename, []byte(summaryText), 0644); err != nil {
						return "", fmt.Errorf("failed to write summary file: %w", err)
					}
					return prefs.Filename, nil
				})
				if err != nil {
					return WorkflowOutput{}, err
				}
			}

			return WorkflowOutput{
				Repo:          input.Repo,
				Branch:        input.Branch,
				Date:          input.Date,
				CommitCount:   len(commits),
				SummaryType:   prefs.SummaryMode,
				Summary:       summaryText,
				SavedFilePath: savedPath,
			}, nil
		},
	)
}

func main() {
	ctx := context.Background()

	// Initialize Genkit with the Google AI plugin and default Gemini model
	g := genkit.Init(ctx,
		genkit.WithPlugins(&googlegenai.GoogleAI{}),
		genkit.WithDefaultModel("googleai/gemini-flash-latest"),
	)

	// Register an interruptible tool that pauses execution for user input
	_ = genkit.DefineTool(g, "askUserPreferences",
		"Asks the user whether they want a short or detailed summary and whether to save it to a file",
		func(ctx *ai.ToolContext, input AskPreferencesInput) (UserPreferenceResponse, error) {
			// First pass: pause the workflow and send metadata to the caller
			if !ctx.IsResumed() {
				repoDesc := input.Repo
				if input.Branch != "" {
					repoDesc = fmt.Sprintf("%s (branch: %s)", input.Repo, input.Branch)
				}
				return UserPreferenceResponse{}, ai.InterruptWith(ctx, map[string]any{
					"question":    fmt.Sprintf("Found %d commits for %s on %s. Choose 'short' or 'detailed', and whether to save to a file.", input.CommitCount, repoDesc, input.Date),
					"options":     []string{"short", "detailed"},
					"writeToFile": true,
				})
			}

			// Resumed pass: extract the user's answer from ctx.Resumed
			mode, _ := ctx.Resumed["summaryMode"].(string)
			writeFile, _ := ctx.Resumed["writeToFile"].(bool)
			return UserPreferenceResponse{
				SummaryMode: mode,
				WriteToFile: writeFile,
			}, nil
		},
	)

	// Initialize GitHub repository client
	repo := github.NewRepository()
	summarizeCommitsFlow := DefineSummarizeCommitsFlow(g, repo)

	// --- CLI Entrypoint: Collect Compulsory Repo & Date Inputs, and Branch ---
	reader := bufio.NewReader(os.Stdin)

	fmt.Print("Enter GitHub repository (owner/repo) [required]: ")
	repoInput, _ := reader.ReadString('\n')

	fmt.Print("Enter branch name (leave blank for default branch): ")
	branchInput, _ := reader.ReadString('\n')

	fmt.Print("Enter target date (YYYY-MM-DD) [required]: ")
	dateInput, _ := reader.ReadString('\n')

	result, err := summarizeCommitsFlow.Run(ctx, RepoCommitInput{
		Repo:   strings.TrimSpace(repoInput),
		Branch: strings.TrimSpace(branchInput),
		Date:   strings.TrimSpace(dateInput),
	})
	if err != nil {
		log.Fatalf("Workflow error: %v", err)
	}

	fmt.Println("\n================ GENERATED SUMMARY ================")
	fmt.Println(result.Summary)
	fmt.Println("===================================================")
	if result.SavedFilePath != "" {
		fmt.Printf("\nSummary successfully written to: %s\n", result.SavedFilePath)
	}
}

func askUserPreferences(repo, branch, date string, commitCount int) (UserPreferences, error) {
	reader := bufio.NewReader(os.Stdin)

	repoDesc := repo
	if branch != "" {
		repoDesc = fmt.Sprintf("%s (branch: %s)", repo, branch)
	}

	fmt.Printf("\nFound %d commit(s) for %s on %s. How would you like the summary?\n", commitCount, repoDesc, date)
	fmt.Print("Choose [1] Short summary or [2] Detailed summary (default 1): ")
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
	safeRepoName := strings.ReplaceAll(repo, "/", "_")
	var filename string
	if branch != "" {
		safeBranchName := strings.ReplaceAll(branch, "/", "_")
		filename = fmt.Sprintf("summary_%s_%s_%s.md", safeRepoName, safeBranchName, date)
	} else {
		filename = fmt.Sprintf("summary_%s_%s.md", safeRepoName, date)
	}

	return UserPreferences{
		SummaryMode: mode,
		WriteToFile: writeToFile,
		Filename:    filename,
	}, nil
}
