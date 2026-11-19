package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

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
	start := strings.TrimSpace(startDate)
	end := strings.TrimSpace(endDate)
	if start == "" && end == "" {
		return ""
	}
	if start != "" && (end == "" || start == end) {
		return start
	}
	if start == "" {
		return end
	}
	return fmt.Sprintf("%s_to_%s", start, end)
}

// GenerateCommitSummaryFilename produces the standard summary markdown filename for git commit history:
// commits_{summary_type}_{branch}_{dates}_{HHMMSS}.md (or commits_{summary_type}_{dates}_{HHMMSS}.md if branch is empty or HEAD).
func GenerateCommitSummaryFilename(summaryMode, branch, startDate, endDate string, genTime ...time.Time) string {
	mode := strings.ToLower(strings.TrimSpace(summaryMode))
	if mode == "2" || strings.EqualFold(mode, "detailed") {
		mode = "detailed"
	} else {
		mode = "short"
	}

	t := time.Now()
	if len(genTime) > 0 && !genTime[0].IsZero() {
		t = genTime[0]
	}
	timeSlug := t.Format("150405")

	dateSlug := FormatDateTag(startDate, endDate)
	if dateSlug == "" {
		dateSlug = t.Format("2006-01-02")
	}

	trimmedBranch := strings.TrimSpace(branch)
	if trimmedBranch != "" && !strings.EqualFold(trimmedBranch, "head") {
		safeBranch := strings.ReplaceAll(trimmedBranch, "/", "_")
		safeBranch = strings.ReplaceAll(safeBranch, `\`, "_")
		return fmt.Sprintf("commits_%s_%s_%s_%s.md", mode, safeBranch, dateSlug, timeSlug)
	}
	return fmt.Sprintf("commits_%s_%s_%s.md", mode, dateSlug, timeSlug)
}

// GenerateAnalysisSummaryFilename produces the standard summary markdown filename for direct file/codebase analysis:
// analysis_{summary_type}_{target}_{date}_{HHMMSS}.md
func GenerateAnalysisSummaryFilename(summaryMode, targetName, date string, genTime ...time.Time) string {
	mode := strings.ToLower(strings.TrimSpace(summaryMode))
	if mode == "2" || strings.EqualFold(mode, "detailed") {
		mode = "detailed"
	} else {
		mode = "short"
	}

	t := time.Now()
	if len(genTime) > 0 && !genTime[0].IsZero() {
		t = genTime[0]
	}
	timeSlug := t.Format("150405")

	cleanDate := strings.TrimSpace(date)
	if cleanDate == "" {
		cleanDate = t.Format("2006-01-02")
	}

	cleanTarget := strings.TrimSpace(targetName)
	if cleanTarget == "" || cleanTarget == "." || cleanTarget == "/" {
		cleanTarget = "project"
	}
	cleanTarget = strings.ReplaceAll(cleanTarget, "/", "_")
	cleanTarget = strings.ReplaceAll(cleanTarget, `\`, "_")
	cleanTarget = strings.ReplaceAll(cleanTarget, ",", "_")

	return fmt.Sprintf("analysis_%s_%s_%s_%s.md", mode, cleanTarget, cleanDate, timeSlug)
}

// GenerateSummaryFilename provides backward compatibility, defaulting to commit summary naming.
func GenerateSummaryFilename(summaryMode, branch, startDate, endDate string, genTime ...time.Time) string {
	return GenerateCommitSummaryFilename(summaryMode, branch, startDate, endDate, genTime...)
}

// DefaultSummaryOutputDir returns the default output directory structure for commit summaries:
// report/{year}/{month}/{user}/{repo}
// where year and month are derived from generation time (with full lowercase month name).
func DefaultSummaryOutputDir(repo string, genTime ...time.Time) string {
	t := time.Now()
	if len(genTime) > 0 && !genTime[0].IsZero() {
		t = genTime[0]
	}
	year := fmt.Sprintf("%04d", t.Year())
	month := strings.ToLower(t.Month().String())
	user, repoName := ExtractUserAndRepo(repo)
	return filepath.Join("report", year, month, user, repoName)
}

// gitRootFinder locates the enclosing git repository root, mockable for unit testing.
var gitRootFinder = func(path string) string {
	dir := path
	if dir == "" {
		dir = "."
	}
	info, err := os.Stat(dir)
	if err == nil && !info.IsDir() {
		dir = filepath.Dir(dir)
	}
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ExtractUserAndRepoForPath determines the user and repository for a file or directory path.
// If the path resides inside a git repository, it extracts the repo owner and name.
// Otherwise, it returns ("standalone", "").
func ExtractUserAndRepoForPath(pathInput string) (string, string) {
	trimmed := strings.TrimSpace(pathInput)
	if trimmed == "" {
		trimmed = "."
	}
	if strings.Contains(trimmed, ",") {
		parts := strings.Split(trimmed, ",")
		if len(parts) > 0 {
			trimmed = strings.TrimSpace(parts[0])
		}
	}

	gitRoot := gitRootFinder(trimmed)
	if gitRoot != "" {
		return ExtractUserAndRepo(gitRoot)
	}
	return "standalone", ""
}

// DefaultAnalysisOutputDir returns the output directory structure for direct file/directory code analysis:
// report/{year}/{month}/{user}/{repo}/analysis (if inside a git repository)
// or report/{year}/{month}/standalone/analysis (if standalone)
func DefaultAnalysisOutputDir(targetPath string, genTime ...time.Time) string {
	t := time.Now()
	if len(genTime) > 0 && !genTime[0].IsZero() {
		t = genTime[0]
	}
	year := fmt.Sprintf("%04d", t.Year())
	month := strings.ToLower(t.Month().String())

	user, repoName := ExtractUserAndRepoForPath(targetPath)
	if user == "standalone" || repoName == "" {
		return filepath.Join("report", year, month, "standalone", "analysis")
	}
	return filepath.Join("report", year, month, user, repoName, "analysis")
}

var gitRemoteOwnerFinder = getGitRemoteOwner

// ExtractUserAndRepo parses user/owner and repository name from a repo string.
// For remote repos (e.g. "owner/repo"), it returns ("owner", "repo").
// For local repository directory paths, it attempts to extract the owner from git remote origin;
// if unavailable, it uses the current user (e.g. os.Getenv("USER")) and the directory basename.
func ExtractUserAndRepo(repo string) (string, string) {
	trimmed := strings.TrimSpace(repo)
	if filepath.IsAbs(trimmed) || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, ".") || strings.HasPrefix(trimmed, "~") {
		repoName := filepath.Base(trimmed)
		if repoName == "" || repoName == "." || repoName == "/" {
			repoName = "local"
		}
		if owner := gitRemoteOwnerFinder(trimmed); owner != "" {
			return owner, repoName
		}
		if u := os.Getenv("USER"); strings.TrimSpace(u) != "" {
			return strings.TrimSpace(u), repoName
		}
		return "local", repoName
	}

	clean := strings.Trim(trimmed, "/")
	parts := strings.Split(clean, "/")
	if len(parts) == 2 && !strings.ContainsAny(parts[0], `\`) && !strings.ContainsAny(parts[1], `\`) {
		return parts[0], parts[1]
	}

	repoName := filepath.Base(trimmed)
	if repoName == "" || repoName == "." || repoName == "/" {
		repoName = "local"
	}
	if owner := gitRemoteOwnerFinder(trimmed); owner != "" {
		return owner, repoName
	}
	if u := os.Getenv("USER"); strings.TrimSpace(u) != "" {
		return strings.TrimSpace(u), repoName
	}
	return "local", repoName
}

func getGitRemoteOwner(dir string) string {
	if dir == "" {
		dir = "."
	}
	info, err := os.Stat(dir)
	if err == nil && !info.IsDir() {
		dir = filepath.Dir(dir)
	}
	cmd := exec.Command("git", "-C", dir, "config", "--get", "remote.origin.url")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	rawURL := strings.TrimSpace(string(out))
	if rawURL == "" {
		return ""
	}
	rawURL = strings.TrimSuffix(rawURL, ".git")
	if strings.Contains(rawURL, "github.com") {
		idx := strings.Index(rawURL, "github.com")
		after := rawURL[idx+len("github.com"):]
		after = strings.TrimPrefix(after, ":")
		after = strings.TrimPrefix(after, "/")
		parts := strings.Split(after, "/")
		if len(parts) >= 2 && parts[0] != "" {
			return parts[0]
		}
	}
	return ""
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
			commitFormatting = `3. Detailed Technical Breakdown & Code Changes (Middle Section - Required):
   - Group the changes logically by module/theme or commit-by-commit.
   - For every commit mentioned, reference its commit ID or short hash formatted as inline code (e.g. ` + "`1d3ae6f`" + `). Do NOT generate URLs or markdown links for commit hashes.
   - Clearly explain what changed in each modified file and describe the architectural, functional, and system design impact.
   - MANDATORY CODE CHANGES: For each modified file or key commit, you MUST include representative code snippets or diff blocks (formatted using markdown code blocks such as ` + "```go" + ` or ` + "```diff" + `) illustrating the exact code changes made (e.g., before/after changes, new structs, modified function signatures, or critical business logic) directly from the provided file diffs.

4. Commit Reference Formatting:
   - Any commit ID or hash mentioned anywhere throughout the summary should be formatted as inline code (e.g. ` + "`1d3ae6f`" + `). Do not create hyperlinks or URLs.`
		} else {
			commitFormatting = fmt.Sprintf(`3. Detailed Technical Breakdown & Code Changes (Middle Section - Required):
   - Group the changes logically by module/theme or commit-by-commit.
   - For every commit mentioned, you MUST format its commit ID as a markdown link pointing directly to its GitHub commit page using the format [<short-sha>](https://github.com/%s/commit/<sha>) (for example, [`+"`1d3ae6f`"+`](https://github.com/%s/commit/1d3ae6f)). Never output bare unlinked commit hashes.
   - Clearly explain what changed in each modified file and describe the architectural, functional, and system design impact.
   - MANDATORY CODE CHANGES: For each modified file or key commit, you MUST include representative code snippets or diff blocks (formatted using markdown code blocks such as `+"```go"+` or `+"```diff"+`) illustrating the exact code changes made (e.g., before/after changes, new structs, modified function signatures, or critical business logic) directly from the provided file diffs.

4. Commit Links Integrity:
   - Any commit ID or hash mentioned anywhere throughout the summary (including in tables, lists, or headers) MUST be a clickable markdown link to the exact GitHub commit URL: [<short-sha>](https://github.com/%s/commit/<sha>).`, repo, repo, repo)
		}

		styleInstruction = fmt.Sprintf(`Provide a comprehensive, senior staff engineer-level technical summary of the activity for %s %s.
Strictly adhere to the following 5 structural requirements:

LIST FORMATTING MANDATE: All bullet points and list items across ALL sections (including TL;DR, Plain English Overview, and Resume Bullet Points) MUST be formatted as numbered/ordered lists ("1.", "2.", "3.", etc.) rather than unordered bullets ("*" or "-").

1. TL;DR (Top Section - Required):
   - Begin immediately at the very top with a "### TL;DR" section.
   - Provide exactly 3 to 4 concise, high-impact bullet points as an ordered list (1., 2., 3., 4.) summarizing the core changes, engineering milestones, and primary accomplishments at a glance.

2. Plain English Overview (Required):
   - Immediately follow with a section titled: "### Plain English Overview".
   - Provide 3 to 5 clear bullet points as an ordered list (1., 2., 3., etc.) summarizing the changes in plain English.
   - Explain what was changed, added, or fixed in simple, accessible language that non-technical stakeholders (such as product managers, clients, or executives) can easily understand, without relying on dense technical jargon.

%s

5. Resume Bullet Points for Senior Engineers (Bottom Section - Required):
   - Conclude with a dedicated section at the very bottom titled: "### Resume Bullet Points (Senior Engineer Impact)".
   - You MUST divide this section into TWO distinct subsections:
     1. "#### STAR Format (Execution & Quantifiable Impact)"
     2. "#### CARL Format (Strategic Leadership & Systemic Learning)"
   - Under "#### STAR Format (Execution & Quantifiable Impact)", provide 2 to 3 high-impact bullet points as an ordered list (1., 2., 3.) following the Google X-Y-Z formula ("Accomplished [X] as measured by [Y] by doing [Z]") focusing on immediate technical execution and measurable outcomes:
     `+"`1. **[Action Verb + Technical Domain]**: Addressed [Situation/Task] by implementing [Action/Tech Stack], resulting in / achieving [Measurable Outcome / Architectural Result].`"+`
   - Under "#### CARL Format (Strategic Leadership & Systemic Learning)", provide 2 to 3 high-impact bullet points as an ordered list (1., 2., 3.) focusing on architectural leadership, problem context, and lasting systemic learning:
     `+"`1. **[Action Verb + Technical Domain]**: Navigated [Context/Challenge] by engineering [Action/Tech Stack], delivering [Result], which established [Long-term Learning / Team-wide Standard / Reusable Pattern].`"+`
   - Strictly adhere to modern FAANG / Tier-1 engineering resume and ATS standards across BOTH subsections:
     * Structure & Numbering: Format each point as an ordered list item (1., 2., etc.) beginning with a bolded action verb and technical domain hook.
     * ZERO FILE PATHS / CV-READY: DO NOT cite specific source code file names, script names, directory paths, or file extensions (e.g., never mention 'main.go', 'tracer/tracer.go', 'service.go', '.yaml', etc.). Translate code changes into system architectures, domain services, engines, pipelines, or architectural components (e.g., "AST dependency resolution engine", "high-throughput streaming pipeline", "model orchestration layer").
     * Anti-Hallucination for Metrics: Ground all metrics strictly in verifiable facts from the commits and diffs (e.g. lines of boilerplate eliminated, batch sizes or capacity increased, test cases added). If no quantitative production metrics are present in the diff, articulate concrete architectural outcomes (e.g., eliminated race conditions, enabled non-interactive CI automation, prevented secret exposure, ensured thread safety) instead of fabricating synthetic percentages or latency numbers.
     * Senior/Staff Competencies: Emphasize technical leadership, architectural decisions, system reliability, maintainability, scalability, and developer velocity.
     * Technical Keyword Density: Explicitly embed specific technologies, packages, protocols, design patterns, and Go primitives used (e.g., streaming decoders, concurrency primitives, middleware, worker pools, interfaces).
     * Power Action Verbs: Use strong senior engineering verbs (e.g. "Architected", "Spearheaded", "Engineered", "Designed", "Hardened", "Decoupled", "Orchestrated", "Standardized", "Pioneered", "Automated", "Optimized", "Refactored").`,
			repoDesc, dateDesc, commitFormatting)
	} else {
		if local {
			styleInstruction = `Provide a concise, high-level executive summary in plain English as a numbered list (1-3 ordered points: 1., 2., 3.) capturing the core changes made without low-level file clutter.
Include a dedicated "### Plain English Overview" section with ordered points (1., 2., 3.) summarizing the changes in plain English for non-technical readers.
Conclude with a dedicated "### Resume Bullet Points (Senior Engineer Impact)" section containing two distinct subsections:
- "#### STAR Format (Execution & Quantifiable Impact)" with 1-2 ordered points (1., 2.) following the Google X-Y-Z formula: ` + "`1. **[Action Verb + Technical Domain]**: Addressed [Task] by implementing [Action], resulting in [Result].`" + `
- "#### CARL Format (Strategic Leadership & Systemic Learning)" with 1-2 ordered points (1., 2.): ` + "`1. **[Action Verb + Technical Domain]**: Resolved [Context] by engineering [Action], delivering [Result], establishing [Learning/Standard].`" + `
- ORDERED LISTS ONLY: All list items across all sections MUST be formatted as numbered/ordered lists (1., 2., 3.) rather than unordered bullets (* or -).
- ZERO FILE PATHS: NEVER mention specific file names, directory paths, or file extensions (e.g. no .go, .json files); describe changes in terms of high-level architectural components, systems, and domain capabilities.
- Ground metrics strictly in verifiable facts from the commits/diffs, avoiding fabricated percentages or latency numbers.
- Emphasize architectural decisions, concrete technologies/patterns used, and tangible engineering outcomes.
- Use strong senior action verbs (e.g. "Architected", "Engineered", "Hardened", "Decoupled", "Optimized", "Standardized").
If you mention any commit ID or hash, format it as inline code (e.g. ` + "`1d3ae6f`" + `). Do not create hyperlinks or URLs.`
		} else {
			styleInstruction = fmt.Sprintf(`Provide a concise, high-level executive summary in plain English as a numbered list (1-3 ordered points: 1., 2., 3.) capturing the core changes made without low-level file clutter.
Include a dedicated "### Plain English Overview" section with ordered points (1., 2., 3.) summarizing the changes in plain English for non-technical readers.
Conclude with a dedicated "### Resume Bullet Points (Senior Engineer Impact)" section containing two distinct subsections:
- "#### STAR Format (Execution & Quantifiable Impact)" with 1-2 ordered points (1., 2.) following the Google X-Y-Z formula: `+"`1. **[Action Verb + Technical Domain]**: Addressed [Task] by implementing [Action], resulting in [Result].`"+`
- "#### CARL Format (Strategic Leadership & Systemic Learning)" with 1-2 ordered points (1., 2.): `+"`1. **[Action Verb + Technical Domain]**: Resolved [Context] by engineering [Action], delivering [Result], establishing [Learning/Standard].`"+`
- ORDERED LISTS ONLY: All list items across all sections MUST be formatted as numbered/ordered lists (1., 2., 3.) rather than unordered bullets (* or -).
- ZERO FILE PATHS: NEVER mention specific file names, directory paths, or file extensions (e.g. no .go, .json files); describe changes in terms of high-level architectural components, systems, and domain capabilities.
- Ground metrics strictly in verifiable facts from the commits/diffs, avoiding fabricated percentages or latency numbers.
- Emphasize architectural decisions, concrete technologies/patterns used, and tangible engineering outcomes.
- Use strong senior action verbs (e.g. "Architected", "Engineered", "Hardened", "Decoupled", "Optimized", "Standardized").
IMPORTANT: If you mention any commit ID or hash, it MUST be formatted as a clickable markdown link to the exact GitHub commit page: [<short-sha>](https://github.com/%s/commit/<sha>). Never output bare unlinked commit hashes.`, repo)
		}
	}

	return fmt.Sprintf(`You are a senior staff engineer reviewing repository activity for %s %s.

%s

Here are the commits and file diffs:
%s`, repoDesc, dateDesc, styleInstruction, commitsDigest)
}

// BuildFileAnalysisPrompt constructs the LLM prompt for analyzing direct source files or directories.
// It mandates an in-depth architectural breakdown and senior staff engineer resume bullet points.
func BuildFileAnalysisPrompt(targetName, summaryMode string, files []SourceFile) string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "Total Files Analyzed: %d (Target: %s)\n\n", len(files), targetName)

	for i, f := range files {
		fmt.Fprintf(&builder, "=== File #%d: %s (%d bytes) ===\n", i+1, f.Path, f.Size)
		builder.WriteString("```\n")
		builder.WriteString(f.Content)
		if !strings.HasSuffix(f.Content, "\n") {
			builder.WriteString("\n")
		}
		builder.WriteString("```\n\n")
	}

	var styleInstruction string
	if summaryMode == "detailed" {
		styleInstruction = fmt.Sprintf(`Provide a comprehensive, senior staff engineer-level technical breakdown of %s based strictly on the provided file contents.
Strictly adhere to the following 5 structural requirements:

LIST FORMATTING MANDATE: All bullet points and list items across ALL sections (including TL;DR, Plain English Overview, and Resume Bullet Points) MUST be formatted as numbered/ordered lists ("1.", "2.", "3.", etc.) rather than unordered bullets ("*" or "-").

1. TL;DR (Top Section - Required):
   - Begin immediately at the very top with a "### TL;DR" section.
   - Provide exactly 3 to 4 concise, high-impact bullet points as an ordered list (1., 2., 3., 4.) summarizing the core responsibilities, technology stack, and primary engineering architecture of the component at a glance.

2. Plain English Overview (Required):
   - Immediately follow with a section titled: "### Plain English Overview".
   - Provide 3 to 5 clear bullet points as an ordered list (1., 2., 3., etc.) summarizing the codebase and component in plain English.
   - Explain what the code does, its purpose, and core workflows in simple, accessible language that non-technical stakeholders (such as product managers, clients, or executives) can easily understand, without relying on dense technical jargon.

3. In-Depth Component & Codebase Breakdown (Middle Section - Required):
   - Group the analysis logically by file, package, or functional module.
   - Clearly explain what each file or module does, its public interfaces/APIs, core structs/types, key functions, and business logic.
   - MANDATORY CODE SNIPPETS: For each core component, you MUST include representative code snippets or blocks illustrating key structs, interfaces, algorithms, or execution flows directly from the analyzed files.

4. System Architecture, Patterns & Reliability (Required):
   - Detail the architectural and software design patterns used (e.g. Dependency Injection, Worker Pools, Observer, Middleware, Pipeline).
   - Describe error handling strategies, concurrency models/thread safety, and system scalability or maintainability boundaries.

5. Resume Bullet Points for Senior Engineers (Bottom Section - Required):
   - Conclude with a dedicated section at the very bottom titled: "### Resume Bullet Points (Senior Engineer Impact)".
   - You MUST divide this section into TWO distinct subsections:
     1. "#### STAR Format (Execution & Quantifiable Impact)"
     2. "#### CARL Format (Strategic Leadership & Systemic Learning)"
   - Under "#### STAR Format (Execution & Quantifiable Impact)", provide 2 to 3 high-impact bullet points as an ordered list (1., 2., 3.) following the Google X-Y-Z formula ("Accomplished [X] as measured by [Y] by doing [Z]") focusing on immediate technical execution and measurable outcomes:
     `+"`1. **[Action Verb + Technical Domain]**: Addressed [Situation/Task] by implementing [Action/Tech Stack], resulting in / achieving [Measurable Outcome / Architectural Result].`"+`
   - Under "#### CARL Format (Strategic Leadership & Systemic Learning)", provide 2 to 3 high-impact bullet points as an ordered list (1., 2., 3.) focusing on architectural leadership, problem context, and lasting systemic learning:
     `+"`1. **[Action Verb + Technical Domain]**: Navigated [Context/Challenge] by engineering [Action/Tech Stack], delivering [Result], which established [Long-term Learning / Team-wide Standard / Reusable Pattern].`"+`
   - Strictly adhere to modern FAANG / Tier-1 engineering resume and ATS standards across BOTH subsections:
     * Structure & Numbering: Format each point as an ordered list item (1., 2., etc.) beginning with a bolded action verb and technical domain hook.
     * ZERO FILE PATHS / CV-READY: DO NOT cite specific source code file names, script names, directory paths, or file extensions (e.g., never mention 'main.go', 'tracer.go', '.yaml', etc.). Translate code structures into system architectures, domain services, or architectural components.
     * Anti-Hallucination for Metrics: Ground all metrics strictly in verifiable facts from the analyzed code (e.g. lines eliminated, APIs exposed, concurrency limits, test coverage). If no quantitative production metrics are present in the code, articulate concrete architectural outcomes (e.g., thread safety, clean domain abstractions, loose coupling, deterministic error handling) instead of fabricating synthetic percentages or latency numbers.
     * Senior/Staff Competencies: Emphasize technical leadership, architectural decisions, system reliability, maintainability, scalability, and developer velocity.
     * Technical Keyword Density: Explicitly embed specific technologies, packages, protocols, design patterns, and Go primitives used (e.g., streaming decoders, concurrency primitives, middleware, worker pools, interfaces).
     * Power Action Verbs: Use strong senior engineering verbs (e.g. "Architected", "Spearheaded", "Engineered", "Designed", "Hardened", "Decoupled", "Orchestrated", "Standardized", "Pioneered", "Automated", "Optimized", "Refactored").`, targetName)
	} else {
		styleInstruction = fmt.Sprintf(`Provide a concise, high-level executive summary as a numbered list (3-5 ordered points: 1., 2., 3.) capturing what %s does, its primary modules, and core architectural responsibilities without low-level file clutter.
Include a dedicated "### Plain English Overview" section with ordered points (1., 2., 3.) summarizing the code/component in plain English for non-technical stakeholders.
Conclude with a dedicated "### Resume Bullet Points (Senior Engineer Impact)" section containing two distinct subsections:
- "#### STAR Format (Execution & Quantifiable Impact)" with 1-2 ordered points (1., 2.) following the Google X-Y-Z formula: `+"`1. **[Action Verb + Technical Domain]**: Addressed [Task] by implementing [Action], resulting in [Result].`"+`
- "#### CARL Format (Strategic Leadership & Systemic Learning)" with 1-2 ordered points (1., 2.): `+"`1. **[Action Verb + Technical Domain]**: Resolved [Context] by engineering [Action], delivering [Result], establishing [Learning/Standard].`"+`
- ORDERED LISTS ONLY: All list items across all sections MUST be formatted as numbered/ordered lists (1., 2., 3.) rather than unordered bullets (* or -).
- ZERO FILE PATHS: NEVER mention specific file names, directory paths, or file extensions (e.g. no .go files); describe components in terms of architectural systems, domain responsibilities, and design patterns.
- Ground metrics strictly in verifiable facts from the analyzed code, avoiding fabricated percentages or latency numbers.
- Emphasize architectural decisions, concrete technologies/patterns used, and tangible engineering outcomes.
- Use strong senior action verbs (e.g. "Architected", "Engineered", "Hardened", "Decoupled", "Optimized", "Standardized").`, targetName)
	}

	return fmt.Sprintf(`You are a senior staff engineer reviewing and explaining the codebase for %s.

%s

Here are the source files:
%s`, targetName, styleInstruction, builder.String())
}

// GenerateFeatureFlowFilename produces the standard markdown filename for feature flow analysis:
// feature_flow_{entry_slug}_{summary_type}_{date}_{HHMMSS}.md.
func GenerateFeatureFlowFilename(entryFile, summaryMode string, genTime ...time.Time) string {
	mode := strings.ToLower(strings.TrimSpace(summaryMode))
	if mode == "2" || strings.EqualFold(mode, "detailed") {
		mode = "detailed"
	} else {
		mode = "short"
	}

	t := time.Now()
	if len(genTime) > 0 && !genTime[0].IsZero() {
		t = genTime[0]
	}
	timeSlug := t.Format("150405")
	dateSlug := t.Format("2006-01-02")

	base := filepath.Base(entryFile)
	slug := strings.TrimSuffix(base, filepath.Ext(base))
	slug = strings.ReplaceAll(slug, " ", "_")
	if slug == "" {
		slug = "feature"
	}

	return fmt.Sprintf("feature_flow_%s_%s_%s_%s.md", slug, mode, dateSlug, timeSlug)
}

// BuildFeatureFlowPrompt constructs the LLM prompt for analyzing an end-to-end feature trace starting from an entry file.
// It mandates a holistic architectural breakdown, execution lifecycle with Mermaid diagram, and senior resume points.
func BuildFeatureFlowPrompt(repo, branch, entryFile, modulePath, summaryMode string, callGraph map[string][]string, files []SourceFile) string {
	var builder strings.Builder

	repoDesc := repo
	if branch != "" {
		repoDesc = fmt.Sprintf("%s (branch: %s)", repo, branch)
	}
	fmt.Fprintf(&builder, "Feature Trace Target: %s\n", entryFile)
	fmt.Fprintf(&builder, "Repository / Context: %s\n", repoDesc)
	fmt.Fprintf(&builder, "Root Module: %s\n", modulePath)
	fmt.Fprintf(&builder, "Total Connected Source Files in Slice: %d\n\n", len(files))

	if len(callGraph) > 0 {
		builder.WriteString("=== Dependency Call Graph ===\n")
		for caller, callees := range callGraph {
			if len(callees) > 0 {
				fmt.Fprintf(&builder, "- %s -> %s\n", caller, strings.Join(callees, ", "))
			}
		}
		builder.WriteString("\n")
	}

	for i, f := range files {
		fmt.Fprintf(&builder, "=== Source File #%d: %s (%d bytes) ===\n", i+1, f.Path, f.Size)
		builder.WriteString("```go\n")
		builder.WriteString(f.Content)
		if !strings.HasSuffix(f.Content, "\n") {
			builder.WriteString("\n")
		}
		builder.WriteString("```\n\n")
	}

	var styleInstruction string
	if summaryMode == "detailed" {
		styleInstruction = fmt.Sprintf(`Provide a comprehensive, senior staff architect-level technical explanation and end-to-end feature documentation of %s based strictly on the provided file slice.
Strictly adhere to the following 7 structural requirements:

LIST FORMATTING MANDATE: All bullet points and list items across ALL sections (including TL;DR, Plain English Overview, and Resume Bullet Points) MUST be formatted as numbered/ordered lists ("1.", "2.", "3.", etc.) rather than unordered bullets ("*" or "-").

1. TL;DR (Top Section - Required):
   - Begin immediately at the very top with a "### TL;DR" section.
   - Provide exactly 3 to 4 concise, high-impact bullet points as an ordered list (1., 2., 3., 4.) summarizing what this feature does, its architectural slice, technology stack, and primary design pattern at a glance.

2. Plain English Overview (Required):
   - Immediately follow with a section titled: "### Plain English Overview".
   - Provide 3 to 5 clear bullet points as an ordered list (1., 2., 3., etc.) explaining what this feature does in plain English.
   - Clarify the business and functional purpose for non-technical stakeholders (product managers, clients, or executives) without technical jargon.

3. End-to-End Execution Flow & Call Graph (Required):
   - Section titled: "### End-to-End Execution Flow".
   - Provide a sequential, step-by-step walkthrough of the entire lifecycle starting from the entry point (%s) down to the leaf functions, database repositories, or external clients.
   - MANDATORY MERMAID DIAGRAM: Include a valid, formatted Mermaid sequence diagram or flowchart (using `+"```mermaid"+` code block) visualizing component interactions, request/data flow, and dependency relationships.

4. Layer-by-Layer Architectural Breakdown (Required):
   - Section titled: "### Layer-by-Layer Architectural Breakdown".
   - Break down each layer represented in the traced slice:
     * **Entry / Transport Layer**: Handler, CLI entry, or API endpoint; request parsing, parameter extraction, validation.
     * **Domain / Business Logic Layer**: Core services, business rules, calculations, and domain orchestrations.
     * **Data / Persistence & External Client Layer**: Repositories, database interactions, third-party clients, caching, or message brokers.
     * **Core Data Models & State Transitions**: Key structs, DTOs, interfaces, and state changes.

5. Error Handling, Reliability & Concurrency (Required):
   - Section titled: "### Error Handling & Reliability Strategy".
   - Detail how errors are wrapped, propagated, and surfaced across layers.
   - Explain concurrency safety, goroutines, mutexes, timeouts, context propagation, and failure recovery.

6. Implementation Highlights & Code Snippets (Required):
   - Section titled: "### Implementation Highlights".
   - MANDATORY CODE SNIPPETS: For each core layer, you MUST include representative code snippets (in formatted markdown code blocks like `+"`go`"+`) illustrating key structs, interfaces, algorithms, or execution flows directly from the analyzed files.

7. Resume Bullet Points for Senior Engineers (Bottom Section - Required):
   - Conclude with a dedicated section at the very bottom titled: "### Resume Bullet Points (Senior Engineer Impact)".
   - You MUST divide this section into TWO distinct subsections:
     1. "#### STAR Format (Execution & Quantifiable Impact)"
     2. "#### CARL Format (Strategic Leadership & Systemic Learning)"
   - Under "#### STAR Format (Execution & Quantifiable Impact)", provide 2 to 3 high-impact bullet points as an ordered list (1., 2., 3.) following the Google X-Y-Z formula ("Accomplished [X] as measured by [Y] by doing [Z]") focusing on immediate technical execution and measurable outcomes:
     `+"`1. **[Action Verb + Technical Domain]**: Addressed [Situation/Task] by implementing [Action/Tech Stack], resulting in / achieving [Measurable Outcome / Architectural Result].`"+`
   - Under "#### CARL Format (Strategic Leadership & Systemic Learning)", provide 2 to 3 high-impact bullet points as an ordered list (1., 2., 3.) focusing on architectural leadership, problem context, and lasting systemic learning:
     `+"`1. **[Action Verb + Technical Domain]**: Navigated [Context/Challenge] by engineering [Action/Tech Stack], delivering [Result], which established [Long-term Learning / Team-wide Standard / Reusable Pattern].`"+`
   - Strictly adhere to modern FAANG / Tier-1 engineering resume and ATS standards across BOTH subsections:
     * Structure & Numbering: Format each point as an ordered list item (1., 2., etc.) beginning with a bolded action verb and technical domain hook.
     * ZERO FILE PATHS / CV-READY: DO NOT cite specific source code file names, script names, directory paths, or file extensions (e.g., never mention 'main.go', 'entry.go', '.yaml', etc.). Frame achievements in terms of end-to-end domain capabilities, subsystems, protocols, and architectural workflows.
     * Anti-Hallucination for Metrics: Ground all metrics strictly in verifiable facts from the analyzed code (e.g., API contracts established, lines refactored, architectural isolation achieved). Avoid fabricating synthetic percentages or latency numbers.
     * Senior/Staff Competencies: Emphasize technical leadership, architectural decisions, system reliability, maintainability, scalability, and clean abstractions.
     * Technical Keyword Density: Explicitly embed specific Go primitives, interfaces, concurrency constructs, and design patterns used.
     * Power Action Verbs: Use strong senior engineering verbs (e.g. "Architected", "Spearheaded", "Engineered", "Designed", "Hardened", "Decoupled", "Orchestrated", "Standardized", "Pioneered", "Automated", "Optimized", "Refactored").`, entryFile, entryFile)
	} else {
		styleInstruction = fmt.Sprintf(`Provide a concise, high-level executive architectural summary of %s as a numbered list (3-5 ordered points: 1., 2., 3.) capturing what this feature does, its primary modules, and core architectural responsibilities without low-level code clutter.
Include a dedicated "### Plain English Overview" section with 3-5 ordered points (1., 2., 3.) explaining the feature in plain English for non-technical stakeholders.
Include a concise Mermaid flowchart or sequence diagram showing the component flow from %s.
Conclude with a dedicated "### Resume Bullet Points (Senior Engineer Impact)" section containing two distinct subsections:
- "#### STAR Format (Execution & Quantifiable Impact)" with 1-2 ordered points (1., 2.) following the Google X-Y-Z formula: `+"`1. **[Action Verb + Technical Domain]**: Addressed [Task] by implementing [Action], resulting in [Result].`"+`
- "#### CARL Format (Strategic Leadership & Systemic Learning)" with 1-2 ordered points (1., 2.): `+"`1. **[Action Verb + Technical Domain]**: Resolved [Context] by engineering [Action], delivering [Result], establishing [Learning/Standard].`"+`
- ORDERED LISTS ONLY: All list items across all sections MUST be formatted as numbered/ordered lists (1., 2., 3.) rather than unordered bullets (* or -).
- ZERO FILE PATHS: NEVER mention specific file names, directory paths, or file extensions (e.g. no .go files); describe the feature in terms of architectural workflows, subsystems, and domain capabilities.
- Ground metrics strictly in verifiable facts from the analyzed code.
- Emphasize architectural decisions and concrete technologies/patterns used.`, entryFile, entryFile)
	}

	return fmt.Sprintf(`You are a senior staff engineer and software architect explaining an end-to-end Go feature implementation starting from %s.

%s

Here is the holistic slice of source code files:
%s`, entryFile, styleInstruction, builder.String())
}
