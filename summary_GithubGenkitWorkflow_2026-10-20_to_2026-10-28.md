### TL;DR
* **Modular Architectural Decoupling**: Deconstructed a monolithic `main.go` entrypoint into single-responsibility domain files (`models.go`, `timezone.go`, `prompt.go`, `workflow.go`, and `cli.go`), paired with exhaustive unit and integration test suites.
* **GitHub CLI (`gh`) Integration**: Implemented `GHCLIRepository` adhering to the `github.Repository` interface, supporting automated `gh api --paginate` parsing, stdout JSON array concatenation handling, and defensive patch truncation (2,000 chars/file).
* **Configurable Timezone & Day-Window Boundaries**: Added robust timezone resolution with IST fixed-offset fallbacks and introduced late-night shift support (`DayWindow6AM`), ensuring late-night commits (12:00 AM–5:59 AM) attribute to the preceding workday.
* **Process Signal Handling & Interactive Resilience**: Registered dedicated `SIGINT`/`SIGTERM` traps with exit code 130, deferred Genkit SDK initialization until input gathering completes, and added standard EOF (`Ctrl+D`) detection for terminal sessions.

---

### Detailed Technical Breakdown & Code Changes

#### 1. Architecture Modularization & Domain Extraction
Commits `795bb57`, `83fe889`, `3254b44`, `abfbf0a`, `dd6b6af`, `ad769ce`, and `8a5f63a` decomposed a bloated `main.go` (+2/-137 in `795bb57`) into isolated domain modules:

* **Models & Schemas (`models.go` / `models_test.go` in `ad769ce`):** Extracted `RepoCommitInput` and `WorkflowOutput` schemas. Added source helper methods `IsLocal()` and `IsGH()`.
* **Timezone & Date Math (`timezone.go` / `timezone_test.go` in `dd6b6af`):** Extracted `GetTimezoneLocation` and `ValidateAndNormalizeInput`.
* **Prompt Engineering & Formatting (`prompt.go` / `prompt_test.go` in `abfbf0a`):** Extracted `BuildSummaryPrompt`, file naming logic (`GenerateSummaryFilename`), and formatting helpers (`FormatRepoDesc`, `FormatDateDesc`).
* **Genkit Flow Orchestration (`workflow.go` / `workflow_test.go` in `3254b44`):** Isolated `DefineSummarizeCommitsFlow`, functional option setters (`FlowOption`), and LLM invocation wrappers (`SummaryGenerator`).
* **CLI Terminal I/O (`cli.go` / `cli_test.go` in `83fe889`):** Centralized terminal readers, argument parsing, interactive loops, and user preference negotiation (`ResolvePreferences`).
* **Lean Entrypoint (`main.go` in `795bb57`):** Reduced the application entrypoint down to signal binding, flag execution checks, Genkit context setup, and invoking `ResolvePreferences` and `flow.Run`.

```go
// models.go (Commit ad769ce)
type RepoCommitInput struct {
	Repo          string `json:"repo" jsonschema:"description=GitHub repository in owner/repo format or local repository directory path"`
	SourceType    string `json:"sourceType,omitempty" jsonschema:"description=Source type: 'remote' (default) or 'local'"`
	Branch        string `json:"branch,omitempty" jsonschema:"description=Branch name (leave empty for default branch / current HEAD)"`
	StartDate     string `json:"startDate,omitempty" jsonschema:"description=Start date in YYYY-MM-DD format"`
	EndDate       string `json:"endDate,omitempty" jsonschema:"description=End date in YYYY-MM-DD format (leave empty for current date)"`
	DayWindow     string `json:"dayWindow,omitempty" jsonschema:"description=Day boundary window: 'standard' (12:00 AM - 11:59 PM) or '6am' (6:00 AM - 5:59 AM next day)"`
	Timezone      string `json:"timezone,omitempty" jsonschema:"description=Timezone name (e.g. 'Asia/Kolkata', 'IST', 'UTC'). Defaults to DefaultTimezone"`
	SummaryMode   string `json:"summaryMode,omitempty" jsonschema:"description=Summary mode: 'short' or 'detailed'"`
	WriteToFile   bool   `json:"writeToFile,omitempty" jsonschema:"description=Whether to write summary to a markdown file"`
	Filename      string `json:"filename,omitempty" jsonschema:"description=Optional filename when saving summary to file"`
	FailOnSecrets bool   `json:"failOnSecrets,omitempty" jsonschema:"description=Whether to abort workflow if sensitive API keys/secrets are detected"`
}
```

```go
// workflow.go (Commit 3254b44)
type FlowConfig struct {
	Prompter  PreferencePrompter
	Generator SummaryGenerator
	Writer    FileWriter
	LocalRepo github.Repository
	GHRepo    github.Repository
	Scanner   scanner.SecretScanner
}

type FlowOption func(*FlowConfig)

func WithGHRepository(ghRepo github.Repository) FlowOption {
	return func(cfg *FlowConfig) {
		cfg.GHRepo = ghRepo
	}
}
```

#### 2. GitHub CLI (`gh`) Integration & Transport Abstraction
Commits `40108b6` and `9c9d966` introduced `GHCLIRepository`, providing a zero-token-configuration path for developer workstations authenticated via GitHub CLI:

* **Paginated Output Splitting (`github/gh.go`):** `gh api --paginate` streams contiguous JSON arrays (e.g., `[...][...]`). `ListCommits` handles decoding multiple JSON arrays across page boundaries into a consolidated slice of `CommitItem`.
* **Prompt Protection & Token Budgeting:** File patches retrieved via `gh api` are inspected and clamped to a ceiling of 2,000 characters per file, preventing context window exhaustion during large diff ingestion.
* **Pluggable Testing Interface:** Injected a `CommandRunner` signature (`func(ctx context.Context, dir, name string, args ...string) ([]byte, error)`) to enable isolated unit testing in `github/gh_test.go` without spawning subshells.

```go
// github/gh.go (Commit 40108b6)
func (r *GHCLIRepository) ListCommits(ctx context.Context, repo string, branch string, since, until time.Time) ([]CommitItem, error) {
	// ... validation & param setup ...
	args := []string{"api", "--paginate", endpoint}
	out, err := r.runner(ctx, "", "gh", args...)
	if err != nil {
		return nil, fmt.Errorf("gh api commits failed: %w", err)
	}

	var items []CommitItem
	decoder := json.NewDecoder(bytes.NewReader(out))
	for decoder.More() {
		var pageItems []struct {
			SHA    string `json:"sha"`
			Commit struct {
				Author  CommitAuthor `json:"author"`
				Message string       `json:"message"`
			} `json:"commit"`
		}
		if err := decoder.Decode(&pageItems); err != nil {
			return nil, fmt.Errorf("failed to parse gh api output: %w", err)
		}
		for _, pi := range pageItems {
			items = append(items, CommitItem{
				SHA:     pi.SHA,
				Author:  pi.Commit.Author,
				Message: pi.Commit.Message,
			})
		}
	}
	return items, nil
}
```

```diff
// main.go (Commit 9c9d966)
@@ -202,6 +217,11 @@ func DefineSummarizeCommitsFlow(g *genkit.Genkit, repo github.Repository, opts .
 				if input.IsLocal() {
 					return cfg.LocalRepo.GetCommitsWithChangesInRange(ctx, input.Repo, input.Branch, dates.Since, dates.Until)
 				}
+				if input.IsGH() {
+					if cfg.GHRepo != nil {
+						return cfg.GHRepo.GetCommitsWithChangesInRange(ctx, input.Repo, input.Branch, dates.Since, dates.Until)
+					}
+				}
```

#### 3. Configurable Timezone & Shifted Day Boundaries
Commits `09e3914` and `9c0a557` addressed timezone skew and developer late-night working habits:

* **Fallback Location Engine:** Built `GetTimezoneLocation` supporting standard IANA locations with explicit string-matching fallbacks for `Asia/Kolkata` / `IST` (`time.FixedZone("IST", 5*3600+30*60)`).
* **Shifted Window Arithmetic (`DayWindow6AM`):** For engineering teams working past midnight, the `6am` window shifts the boundary such that hours between 12:00:00 AM and 5:59:59 AM correlate to the previous calendar date.

```go
// timezone.go (Commit dd6b6af / 09e3914)
const (
	DayWindowStandard = "standard"
	DayWindow6AM      = "6am"
)

func ValidateAndNormalizeInput(input *RepoCommitInput) (ValidatedDates, error) {
	// ... input sanitization ...
	loc := GetTimezoneLocation(input.Timezone)
	now := time.Now().In(loc)

	if input.DayWindow == DayWindow6AM {
		// If running in the early morning before 6 AM, default EndDate to yesterday
		if input.EndDate == "" && now.Hour() < 6 {
			input.EndDate = now.AddDate(0, 0, -1).Format("2006-01-02")
		}
	}
	// ... parse dates and compute UTC bounds ...
	if input.DayWindow == DayWindow6AM {
		since = parsedStart.Add(6 * time.Hour).UTC()
		until = parsedEnd.AddDate(0, 0, 1).Add(6*time.Hour - time.Second).UTC()
	} else {
		since = parsedStart.UTC()
		until = parsedEnd.Add(24*time.Hour - time.Second).UTC()
	}
	return ValidatedDates{Since: since, Until: until}, nil
}
```

#### 4. CLI Execution, Signal Lifecycle, and Prompt Refactoring
Commits `f0f441e`, `d268930`, `28683a5`, and `a8a0cf0` improved user interaction and error resilience:

* **Graceful Termination Signals:** Implemented a dedicated `os.Signal` listener intercepting `SIGINT` (`Ctrl+C`) and `SIGTERM`, terminating with status code `130`. Deferred `genkit.Init` initialization to prevent library signal interception from suppressing keyboard interrupts during terminal input.
* **Standard Stream EOF Handling:** Added `readLine` incorporating `io.EOF` checks to cleanly intercept `Ctrl+D` and trigger non-zero process exits without panicking.
* **Prompt Consolidation:** Refactored `BuildSummaryPrompt` to eliminate duplicate template declarations across local filesystem repositories and remote GitHub repositories.

```diff
// cli.go (Commit 83fe889) / main.go (Commit f0f441e)
+// readLine reads a single line from reader with the given prompt.
+// If the input stream is closed (EOF / Ctrl+D), it cleanly exits with code 0.
+func readLine(reader *bufio.Reader, prompt string) string {
+	fmt.Print(prompt)
+	val, err := reader.ReadString('\n')
+	if errors.Is(err, io.EOF) {
+		fmt.Println("\nInput stream closed. Exiting.")
+		exitFunc(0)
+		return ""
+	}
+	if err != nil {
+		log.Fatalf("Error reading input: %v", err)
+	}
+	return strings.TrimSpace(val)
+}
```

```diff
// main.go (Commit f0f441e)
+	// Listen for termination signals (Ctrl+C / SIGTERM) to exit cleanly at any point
+	sigChan := make(chan os.Signal, 1)
+	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
+	go func() {
+		<-sigChan
+		fmt.Println("\nOperation cancelled.")
+		exitFunc(130)
+	}()
```

#### 5. Module Renaming, Upstream Dependencies, and Reference Artifacts
Commits `7abe1e2`, `84c5db0`, `61277fc`, and `b2e4555` handled dependency maintenance and documentation:

* **Module Namespace Migration (`7abe1e2`):** Canonicalized module import paths from `genkit-github-summary` to `github.com/srthk29/git-changelog`.
* **SDK Dependency Bump (`84c5db0`):** Upgraded `github.com/firebase/genkit/go` from `v1.13.1` to `v1.14.0` along with indirect updates for `google.golang.org/genai` (`v1.75.0`).
* **Canonical Output Fixtures (`61277fc`, `b2e4555`):** Added markdown summary fixtures (`summary_GithubGenkitWorkflow_2026-10-18_to_2026-10-20.md`, `summary_sabrina_feat-stories_2026-10-18_to_2026-10-20.md`, and `summary_srthk29_rss-sqlite3_feat-articles-migration_2026-10-18_to_2026-10-20.md`) illustrating production LLM outputs.

---

### Resume Bullet Points (Senior Engineer Impact)

* **Architected** a modular Go domain architecture by decoupling a monolithic entrypoint into isolated subsystems (`cli`, `models`, `timezone`, `prompt`, `workflow`), improving codebase maintainability and enabling isolated unit test coverage across all workflow stages.
* **Engineered** an authenticated GitHub CLI integration (`GHCLIRepository`) implementing the core repository interface, enabling tokenless commit and diff fetching via `gh api --paginate` with streaming JSON array decoding and defensive 2,000-character patch truncation to prevent LLM token overflows.
* **Designed** a configurable timezone resolution and day-boundary calculation engine supporting IANA formats and late-night working sessions (`DayWindow6AM`), eliminating timezone skew and correctly attributing off-hours commits to the appropriate working date.
* **Streamlined** developer CLI ergonomics and system reliability by introducing non-interactive automation flags, resilient terminal EOF (`Ctrl+D`) detection, and dedicated `SIGINT`/`SIGTERM` process interception exiting cleanly with code 130 without signal swallowing.
* **Refactored** LLM prompt assembly pipelines to deduplicate prompt templates between local git checkouts and remote API targets, preventing prompt drift and standardizing structured Markdown outputs across diverse repository formats.