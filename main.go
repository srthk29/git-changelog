package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/genkit"
	"github.com/firebase/genkit/go/plugins/googlegenai"
)

// 1. Define Input & Output Schemas for the Genkit Flow
type RepoCommitInput struct {
	Repo string `json:"repo" jsonschema:"description=GitHub repository in owner/repo format,required"`
	Date string `json:"date" jsonschema:"description=Target date in YYYY-MM-DD format,required"`
}

type WorkflowOutput struct {
	Repo          string `json:"repo"`
	Date          string `json:"date"`
	CommitCount   int    `json:"commitCount"`
	SummaryType   string `json:"summaryType"`
	Summary       string `json:"summary"`
	SavedFilePath string `json:"savedFilePath,omitempty"`
}

// Data structures for GitHub REST API responses
type ghCommitListItem struct {
	SHA    string `json:"sha"`
	Commit struct {
		Author struct {
			Name string    `json:"name"`
			Date time.Time `json:"date"`
		} `json:"author"`
		Message string `json:"message"`
	} `json:"commit"`
}

type ghCommitDetail struct {
	SHA    string `json:"sha"`
	Commit struct {
		Message string `json:"message"`
		Author  struct {
			Name string `json:"name"`
		} `json:"author"`
	} `json:"commit"`
	Files []struct {
		Filename  string `json:"filename"`
		Status    string `json:"status"`
		Additions int    `json:"additions"`
		Deletions int    `json:"deletions"`
		Patch     string `json:"patch"`
	} `json:"files"`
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
	Date        string `json:"date"`
}

type UserPreferenceResponse struct {
	SummaryMode string `json:"summaryMode"` // "short" or "detailed"
	WriteToFile bool   `json:"writeToFile"`
}

func main() {
	ctx := context.Background()

	// Initialize Genkit with the Google AI plugin and default Gemini model
	g := genkit.Init(ctx,
		genkit.WithPlugins(&googlegenai.GoogleAI{}),
		genkit.WithDefaultModel("googleai/gemini-flash-latest"),
	)

	// Register an interruptible tool that pauses execution for user input
	// askUserTool := genkit.DefineTool(g, "askUserPreferences",
	_ = genkit.DefineTool(g, "askUserPreferences",
		"Asks the user whether they want a short or detailed summary and whether to save it to a file",
		func(ctx *ai.ToolContext, input AskPreferencesInput) (UserPreferenceResponse, error) {
			// First pass: pause the workflow and send metadata to the caller
			if !ctx.IsResumed() {
				return UserPreferenceResponse{}, ai.InterruptWith(ctx, map[string]any{
					"question":    fmt.Sprintf("Found %d commits for %s on %s. Choose 'short' or 'detailed', and whether to save to a file.", input.CommitCount, input.Repo, input.Date),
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

	// Define the workflow using genkit.DefineFlow
	summarizeCommitsFlow := genkit.DefineFlow(g, "summarizeGithubCommits",
		func(ctx context.Context, input RepoCommitInput) (WorkflowOutput, error) {
			// --- STEP 1: Validate Compulsory Inputs ---
			input.Repo = strings.TrimSpace(input.Repo)
			input.Date = strings.TrimSpace(input.Date)
			if input.Repo == "" || !strings.Contains(input.Repo, "/") {
				return WorkflowOutput{}, errors.New("compulsory input 'repo' must be in 'owner/repo' format")
			}
			parsedDate, err := time.Parse("2006-01-02", input.Date)
			if err != nil {
				return WorkflowOutput{}, fmt.Errorf("compulsory input 'date' must be in YYYY-MM-DD format: %w", err)
			}

			// --- STEP 2: Read All Commits & File Changes on That Date (Traced Sub-step) ---
			commitsDigest, err := genkit.Run(ctx, "fetchGithubCommitsAndDiffs", func() (string, error) {
				return fetchCommitsWithChanges(ctx, input.Repo, parsedDate)
			})
			if err != nil {
				return WorkflowOutput{}, err
			}

			if commitsDigest == "" {
				return WorkflowOutput{
					Repo:        input.Repo,
					Date:        input.Date,
					CommitCount: 0,
					Summary:     "No commits found on this date.",
				}, nil
			}

			// --- STEP 3A: Ask User for Summary Style & File Output Option ---
			prefs, err := genkit.Run(ctx, "promptUserPreferences", func() (UserPreferences, error) {
				return askUserPreferences(input.Repo, input.Date)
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

			prompt := fmt.Sprintf(`You are a senior staff engineer reviewing repository activity for %s on %s.

%s

Here are the commits and file diffs for that date:
%s`, input.Repo, input.Date, styleInstruction, commitsDigest)

			resp, err := genkit.Generate(ctx, g,
				ai.WithPrompt(prompt),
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
				Date:          input.Date,
				SummaryType:   prefs.SummaryMode,
				Summary:       summaryText,
				SavedFilePath: savedPath,
			}, nil
		},
	)

	// --- CLI Entrypoint: Collect Compulsory Repo & Date Inputs ---
	reader := bufio.NewReader(os.Stdin)

	fmt.Print("Enter GitHub repository (owner/repo) [required]: ")
	repoInput, _ := reader.ReadString('\n')

	fmt.Print("Enter target date (YYYY-MM-DD) [required]: ")
	dateInput, _ := reader.ReadString('\n')

	result, err := summarizeCommitsFlow.Run(ctx, RepoCommitInput{
		Repo: strings.TrimSpace(repoInput),
		Date: strings.TrimSpace(dateInput),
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

// fetchCommitsWithChanges queries the GitHub API for all commits on the target date
// and fetches the individual file changes (diffs/patches) for each commit.
func fetchCommitsWithChanges(ctx context.Context, repo string, date time.Time) (string, error) {
	since := date.UTC().Format(time.RFC3339)
	until := date.UTC().Add(24*time.Hour - time.Second).Format(time.RFC3339)

	listURL := fmt.Sprintf("https://api.github.com/repos/%s/commits?since=%s&until=%s&per_page=100", repo, since, until)
	body, err := githubGet(ctx, listURL)
	if err != nil {
		return "", err
	}

	var commits []ghCommitListItem
	if err := json.Unmarshal(body, &commits); err != nil {
		return "", fmt.Errorf("failed to parse commits list: %w", err)
	}
	if len(commits) == 0 {
		return "", nil
	}

	var builder strings.Builder
	fmt.Fprintf(&builder, "Total Commits Found: %d\n\n", len(commits))

	for i, c := range commits {
		detailURL := fmt.Sprintf("https://api.github.com/repos/%s/commits/%s", repo, c.SHA)
		detailBody, err := githubGet(ctx, detailURL)
		if err != nil {
			return "", err
		}

		var detail ghCommitDetail
		if err := json.Unmarshal(detailBody, &detail); err != nil {
			return "", fmt.Errorf("failed to parse commit detail for %s: %w", c.SHA, err)
		}

		fmt.Fprintf(&builder, "--- Commit #%d (%s) by %s ---\nMessage: %s\nFiles Changed:\n",
			i+1, detail.SHA[:7], detail.Commit.Author.Name, detail.Commit.Message)

		for _, f := range detail.Files {
			patch := f.Patch
			// Truncate overly huge patches to stay within reasonable token budgets
			if len(patch) > 2000 {
				patch = patch[:2000] + "\n... [patch truncated]"
			}
			fmt.Fprintf(&builder, "  * %s (%s: +%d / -%d)\n    Diff:\n%s\n",
				f.Filename, f.Status, f.Additions, f.Deletions, patch)
		}
		builder.WriteString("\n")
	}

	return builder.String(), nil
}

func githubGet(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if token := os.Getenv("GITHUB_TOKEN"); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("GitHub API error (%d): %s", resp.StatusCode, string(errBody))
	}
	return io.ReadAll(resp.Body)
}

func askUserPreferences(repo, date string) (UserPreferences, error) {
	reader := bufio.NewReader(os.Stdin)

	fmt.Println("\nCommits and file changes fetched! How would you like the summary?")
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
	filename := fmt.Sprintf("summary_%s_%s.md", safeRepoName, date)

	return UserPreferences{
		SummaryMode: mode,
		WriteToFile: writeToFile,
		Filename:    filename,
	}, nil
}
