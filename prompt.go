package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/srthk29/git-changelog/github"
)

// GenerateEmptyCommitsSummary returns the standardized message when no commits are found.
func GenerateEmptyCommitsSummary(startDate, endDate string) string {
	if startDate == endDate {
		return "No commits found on this date."
	}
	return fmt.Sprintf("No commits found in the date range %s to %s.", startDate, endDate)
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
