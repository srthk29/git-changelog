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
	Repo      string `json:"repo" jsonschema:"description=GitHub repository in owner/repo format"`
	Branch    string `json:"branch,omitempty" jsonschema:"description=Branch name (leave empty for default branch)"`
	StartDate string `json:"startDate,omitempty" jsonschema:"description=Start date in YYYY-MM-DD format"`
	EndDate   string `json:"endDate,omitempty" jsonschema:"description=End date in YYYY-MM-DD format (leave empty for current date)"`
}

type WorkflowOutput struct {
	Repo          string `json:"repo"`
	Branch        string `json:"branch,omitempty"`
	StartDate     string `json:"startDate"`
	EndDate       string `json:"endDate"`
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
	StartDate   string `json:"startDate"`
	EndDate     string `json:"endDate"`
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
			// --- STEP 1: Validate Compulsory Inputs & Date Range ---
			input.Repo = strings.TrimSpace(input.Repo)
			input.Branch = strings.TrimSpace(input.Branch)
			input.StartDate = strings.TrimSpace(input.StartDate)
			input.EndDate = strings.TrimSpace(input.EndDate)

			if input.Repo == "" || !strings.Contains(input.Repo, "/") {
				return WorkflowOutput{}, errors.New("compulsory input 'repo' must be in 'owner/repo' format")
			}

			if input.StartDate == "" {
				return WorkflowOutput{}, errors.New("compulsory input 'startDate' cannot be empty")
			}

			parsedStartDate, err := time.Parse("2006-01-02", input.StartDate)
			if err != nil {
				return WorkflowOutput{}, fmt.Errorf("compulsory input 'startDate' must be in YYYY-MM-DD format: %w", err)
			}

			if input.EndDate == "" {
				input.EndDate = time.Now().Format("2006-01-02")
			}

			parsedEndDate, err := time.Parse("2006-01-02", input.EndDate)
			if err != nil {
				return WorkflowOutput{}, fmt.Errorf("input 'endDate' must be in YYYY-MM-DD format: %w", err)
			}

			if parsedStartDate.After(parsedEndDate) {
				return WorkflowOutput{}, fmt.Errorf("startDate (%s) cannot be after endDate (%s)", input.StartDate, input.EndDate)
			}

			since := parsedStartDate.UTC()
			until := parsedEndDate.UTC().Add(24*time.Hour - time.Second)

			// --- STEP 2: Read All Commits & File Changes in Date Range (Traced Sub-step) ---
			commits, err := genkit.Run(ctx, "fetchGithubCommitsAndDiffs", func() ([]github.CommitDetail, error) {
				return repo.GetCommitsWithChangesInRange(ctx, input.Repo, input.Branch, since, until)
			})
			if err != nil {
				return WorkflowOutput{}, err
			}

			if len(commits) == 0 {
				var summaryMsg string
				if input.StartDate == input.EndDate {
					summaryMsg = "No commits found on this date."
				} else {
					summaryMsg = fmt.Sprintf("No commits found in the date range %s to %s.", input.StartDate, input.EndDate)
				}
				return WorkflowOutput{
					Repo:        input.Repo,
					Branch:      input.Branch,
					StartDate:   input.StartDate,
					EndDate:     input.EndDate,
					CommitCount: 0,
					Summary:     summaryMsg,
				}, nil
			}
			// --- STEP 3A: Ask User for Summary Style & File Output Option ---
			prefs, err := genkit.Run(ctx, "promptUserPreferences", func() (UserPreferences, error) {
				return askUserPreferences(input.Repo, input.Branch, input.StartDate, input.EndDate, len(commits))
			})
			if err != nil {
				return WorkflowOutput{}, err
			}

			// --- STEP 3B: Generate Short or Detailed Summary via Gemini ---
			prompt := BuildSummaryPrompt(input.Repo, input.Branch, input.StartDate, input.EndDate, prefs.SummaryMode, commits)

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
			summaryText = github.EnsureCommitLinks(summaryText, input.Repo, commits)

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
				StartDate:     input.StartDate,
				EndDate:       input.EndDate,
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
				var dateDesc string
				if input.StartDate == input.EndDate {
					dateDesc = fmt.Sprintf("on %s", input.StartDate)
				} else {
					dateDesc = fmt.Sprintf("from %s to %s", input.StartDate, input.EndDate)
				}
				return UserPreferenceResponse{}, ai.InterruptWith(ctx, map[string]any{
					"question":    fmt.Sprintf("Found %d commits for %s %s. Choose 'short' or 'detailed' (with TLDR, code changes & resume points), and whether to save to a file.", input.CommitCount, repoDesc, dateDesc),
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

	// --- CLI Entrypoint: Collect Compulsory Repo, Start Date, End Date Inputs, and Branch ---
	reader := bufio.NewReader(os.Stdin)

	fmt.Print("Enter GitHub repository (owner/repo) [required]: ")
	repoInput, _ := reader.ReadString('\n')

	fmt.Print("Enter branch name (leave blank for default branch): ")
	branchInput, _ := reader.ReadString('\n')

	var startDateInput string
	for {
		fmt.Print("Enter start date (YYYY-MM-DD) [required]: ")
		var readErr error
		startDateInput, readErr = reader.ReadString('\n')
		if strings.TrimSpace(startDateInput) != "" || readErr != nil {
			break
		}
		fmt.Println("Start date cannot be empty. Please enter a valid start date.")
	}

	fmt.Print("Enter end date (YYYY-MM-DD) [leave blank for current date]: ")
	endDateInput, _ := reader.ReadString('\n')

	result, err := summarizeCommitsFlow.Run(ctx, RepoCommitInput{
		Repo:      strings.TrimSpace(repoInput),
		Branch:    strings.TrimSpace(branchInput),
		StartDate: strings.TrimSpace(startDateInput),
		EndDate:   strings.TrimSpace(endDateInput),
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

func askUserPreferences(repo, branch, startDate, endDate string, commitCount int) (UserPreferences, error) {
	reader := bufio.NewReader(os.Stdin)

	repoDesc := repo
	if branch != "" {
		repoDesc = fmt.Sprintf("%s (branch: %s)", repo, branch)
	}

	var dateDesc, dateTag string
	if startDate == endDate {
		dateDesc = fmt.Sprintf("on %s", startDate)
		dateTag = startDate
	} else {
		dateDesc = fmt.Sprintf("from %s to %s", startDate, endDate)
		dateTag = fmt.Sprintf("%s_to_%s", startDate, endDate)
	}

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
	safeRepoName := strings.ReplaceAll(repo, "/", "_")
	var filename string
	if branch != "" {
		safeBranchName := strings.ReplaceAll(branch, "/", "_")
		filename = fmt.Sprintf("summary_%s_%s_%s.md", safeRepoName, safeBranchName, dateTag)
	} else {
		filename = fmt.Sprintf("summary_%s_%s.md", safeRepoName, dateTag)
	}

	return UserPreferences{
		SummaryMode: mode,
		WriteToFile: writeToFile,
		Filename:    filename,
	}, nil
}

// BuildSummaryPrompt constructs the LLM prompt for generating repository activity summaries.
func BuildSummaryPrompt(repo, branch, startDate, endDate, summaryMode string, commits []github.CommitDetail) string {
	commitsDigest := github.FormatCommitsDigest(commits, repo)

	repoDesc := repo
	if branch != "" {
		repoDesc = fmt.Sprintf("%s (branch: %s)", repo, branch)
	}

	var dateDesc string
	if startDate == endDate {
		dateDesc = fmt.Sprintf("on %s", startDate)
	} else {
		dateDesc = fmt.Sprintf("from %s to %s", startDate, endDate)
	}

	var styleInstruction string
	if summaryMode == "detailed" {
		styleInstruction = fmt.Sprintf(`Provide a comprehensive, senior staff engineer-level technical summary of the activity for %s %s.
Strictly adhere to the following 4 structural requirements:

1. TL;DR (Top Section - Required):
   - Begin immediately at the very top with a "### TL;DR" section.
   - Provide exactly 3 to 4 concise, high-impact bullet points summarizing the core changes, engineering milestones, and primary accomplishments at a glance.

2. Detailed Technical Breakdown & Code Changes (Middle Section - Required):
   - Group the changes logically by module/theme or commit-by-commit.
   - For every commit mentioned, you MUST format its commit ID as a markdown link pointing directly to its GitHub commit page using the format [<short-sha>](https://github.com/%s/commit/<sha>) (for example, [`+"`1d3ae6f`"+`](https://github.com/%s/commit/1d3ae6f)). Never output bare unlinked commit hashes.
   - Clearly explain what changed in each modified file and describe the architectural, functional, and system design impact.
   - MANDATORY CODE CHANGES: For each modified file or key commit, you MUST include representative code snippets or diff blocks (formatted using markdown code blocks such as `+"```go"+` or `+"```diff"+`) illustrating the exact code changes made (e.g., before/after changes, new structs, modified function signatures, or critical business logic) directly from the provided file diffs.

3. Commit Links Integrity:
   - Any commit ID or hash mentioned anywhere throughout the summary (including in tables, lists, or headers) MUST be a clickable markdown link to the exact GitHub commit URL: [<short-sha>](https://github.com/%s/commit/<sha>).

4. Resume Bullet Points for Senior Engineers (Bottom Section - Required):
   - Conclude with a dedicated section at the very bottom titled: "### Resume Bullet Points (Senior Engineer Impact)".
   - Provide 3 to 5 bullet points that an engineer can directly add to their resume for these changes.
   - These bullet points must strictly reflect what technical recruiters and engineering hiring managers look for in Senior / Staff Engineers:
     * Focus on technical leadership, architectural decisions, system reliability, maintainability, scalability, and developer velocity.
     * Use strong, active senior engineering action verbs (e.g. "Architected", "Spearheaded", "Engineered", "Designed", "Streamlined", "Refactored", "Optimized").
     * Follow the Google X-Y-Z formula ("Accomplished [X] as measured by [Y] by doing [Z]") incorporating specific technologies and measurable engineering outcomes derived from the commits and diffs.`,
			repoDesc, dateDesc, repo, repo, repo)
	} else {
		styleInstruction = fmt.Sprintf(`Provide a concise, high-level executive summary (3-5 bullet points maximum) capturing the core changes made without low-level file clutter.
IMPORTANT: If you mention any commit ID or hash, it MUST be formatted as a clickable markdown link to the exact GitHub commit page: [<short-sha>](https://github.com/%s/commit/<sha>). Never output bare unlinked commit hashes.`, repo)
	}

	return fmt.Sprintf(`You are a senior staff engineer reviewing repository activity for %s %s.

%s

Here are the commits and file diffs:
%s`, repoDesc, dateDesc, styleInstruction, commitsDigest)
}
