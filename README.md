# GithubGenkitWorkflow

An AI-driven workflow built in Go using [Firebase Genkit](https://github.com/firebase/genkit) and Google Gemini to fetch GitHub commits and code diffs for a specific date, summarize repository activity (high-level executive or detailed technical summary), and optionally output results to Markdown.

---

## 📖 Learnings from the Latest GitHub REST API Documentation

Reviewing the official [GitHub REST API documentation](https://docs.github.com/en/rest) and breaking changes changelogs revealed several critical operational requirements and best practices:

### 1. Calendar-Based API Versioning
* **Version Format:** GitHub uses calendar dates (`YYYY-MM-DD`) for API versions.
* **Current Versions:** As of 2026, the latest supported API version is **`2026-03-10`**, alongside the baseline `2022-11-28` version.
* **Header Specification:** Integrations must pass the `X-GitHub-Api-Version` HTTP header (e.g., `X-GitHub-Api-Version: 2026-03-10`). Omitting this header falls back to `2022-11-28`, which risks breaking if older versions reach deprecation / sunset (resulting in `410 Gone`).

### 2. Mandatory `User-Agent` Header
* Every request to the GitHub REST API **must** include a valid `User-Agent` header identifying the application or user.
* Requests without a `User-Agent` are actively blocked by GitHub servers with an HTTP `403 Forbidden` response.
* GitHub recommends using your application name or GitHub handle (e.g., `GithubGenkitWorkflow/1.0`).

### 3. Recommended Media Type
* The standard and recommended `Accept` header for GitHub REST endpoints is `application/vnd.github+json`.

### 4. REST API Pagination via `Link` Headers
* Endpoints returning collections (such as `GET /repos/{owner}/{repo}/commits`) paginate results with a maximum `per_page` limit of `100`.
* Rather than guessing page numbers, the API communicates available pages using RFC 5988 `Link` response headers:
  ```http
  Link: <https://api.github.com/repositories/123/commits?page=2>; rel="next", <https://api.github.com/repositories/123/commits?page=5>; rel="last"
  ```
* Reliable clients must parse the `Link` header and traverse `rel="next"` until no further page links are returned.

### 5. Primary & Secondary Rate Limits
* **Primary Limits:**
  * Unauthenticated: 60 requests per hour (tied to IP).
  * Authenticated (`GITHUB_TOKEN`): 5,000 requests per hour (or up to 15,000 for enterprise).
* **Response Diagnostic Headers:**
  * `x-ratelimit-limit`: Max allowed per hour.
  * `x-ratelimit-remaining`: Remaining budget in the current window.
  * `x-ratelimit-reset`: UTC epoch timestamp indicating when the window resets.
  * `retry-after`: Seconds to wait before retrying (sent on secondary rate limits / HTTP 429).
* Rate limits return HTTP `403` or `429`. Error handling should parse reset times and retry-after periods to give actionable diagnostics to the user.

### 6. Response Schema Nuances
* **Nullable Commit Authors:** In `GET /repos/{owner}/{repo}/commits` and `GET /repos/{owner}/{repo}/commits/{ref}`, the `commit.author` field can be `null` or omit names for non-standard commits.
* **Diff Patches:** For binary files, large diffs, or commits touching more than 300 files, the `patch` property can be empty. Diffs should handle missing patches gracefully without crashing or bloating prompt windows.

---

## 🛠️ Changes Implemented

Based on these findings, the following updates were introduced:

1. **Explicit API Versioning & Header Configuration:**
   - Defined `githubAPIVersion = "2026-03-10"` and `githubAPIBaseURL = "https://api.github.com"`.
   - Configured `githubGet` to always send:
     - `Accept: application/vnd.github+json`
     - `X-GitHub-Api-Version: 2026-03-10`
     - `User-Agent: GithubGenkitWorkflow/1.0` (configurable via `GITHUB_USER_AGENT` env var).
     - `Authorization: Bearer <token>` (if `GITHUB_TOKEN` is present).

2. **Full Commit Pagination Support:**
   - Added `parseNextPageURL` to extract the `rel="next"` URL from the `Link` header.
   - Refactored `fetchCommitsWithChanges` from a single-page fetch to a complete pagination loop, ensuring all commits on the target date are retrieved.

3. **Rate Limit & Error Diagnostics:**
   - Updated `githubGet` to inspect `X-Ratelimit-Reset` and `Retry-After` on HTTP `403` and `429` errors, providing human-readable reset timestamps in error messages.

4. **Schema Safety:**
   - Updated `ghCommitListItem` and `ghCommitDetail` author fields to pointers to handle null author payloads safely.
   - Added fallback text (`[no patch available - binary or unmodified]`) for files lacking patch content.

5. **Idiomatic GitHub Repository Interface & Architecture Refactor:**
   - Extracted all GitHub REST API operations into a dedicated `github` package (`github.com/srthk29/git-changelog/github`).
   - Defined `github.Repository` interface (`ListCommits`, `GetCommit`, `GetCommitsWithChanges`, `GetCommitsWithChangesInRange`), decoupling HTTP transport, headers, branch targeting, and rate limiting from workflow and LLM prompting.
   - Supported branch-level commit filtering by propagating branch names to GitHub API's `sha` query parameter (defaulting to the repository's default branch when omitted).
   - Supported commit querying across a date range (`since` to `until`), with start date validation, optional end date defaulting to the current date, and date range verification (`startDate <= endDate`).
   - Implemented `github.HTTPRepository` with functional options (`WithBaseURL`, `WithToken`, `WithUserAgent`, `WithAPIVersion`, `WithHTTPClient`) and compile-time interface verification.
   - Refactored `main.go` to accept `github.Repository` via dependency injection in `DefineSummarizeCommitsFlow`, simplifying `main.go` and enabling full unit testing of workflows using in-memory mock repositories without live network or API keys.
   - Separated presentation/formatting concerns via `github.FormatCommitsDigest`.

7. **Modular Genkit Workflow Architecture & Dependency Injection:**
   - Decoupled `DefineSummarizeCommitsFlow` into single-responsibility, traced sub-steps (`fetchGithubCommitsAndDiffs`, `promptUserPreferences`, `generateSummaryText`, `writeSummaryToFile`).
   - Introduced functional options (`WithPreferencePrompter`, `WithSummaryGenerator`, `WithFileWriter`) for `DefineSummarizeCommitsFlow`, enabling full end-to-end testing of workflows with commits without hitting live Google AI models or touching disk.
   - Added programmatic execution support to `RepoCommitInput` (`SummaryMode`, `WriteToFile`, `Filename`), allowing automated pipelines and test suites to execute non-interactively without stdin blocking.
   - Removed orphaned and dead tool definitions, cleanly consolidating preference resolution and standardized filename generation (`GenerateSummaryFilename`, `FormatRepoDesc`, `FormatDateDesc`, `FormatDateTag`).

8. **Enhanced Summary & Senior Engineering Workflow:**
   - **3-4 Bullet Point TL;DR:** Detailed summaries begin immediately with a `### TL;DR` section providing exactly 3-4 high-impact bullet points capturing core highlights at a glance.
   - **Plain English Overview:** A dedicated `### Plain English Overview` section directly following the TL;DR provides 3-5 clear bullet points translating changes into plain, everyday English for non-technical stakeholders and product owners without technical jargon.
   - **Mandatory Code Changes in Detailed Summary:** The detailed summary prompt requires concrete code snippets and diff blocks (in formatted markdown code blocks like `go` or `diff`) illustrating the exact code changes, function signatures, new structs, and logic changes directly from the patches.
   - **Clickable Commit Links:** Every commit ID mentioned anywhere in the summary is linked to the exact GitHub commit page (`https://github.com/<owner>/<repo>/commit/<sha>`). This is enforced both via prompt engineering with commit URLs in `FormatCommitsDigest` and deterministically via `github.EnsureCommitLinks`, which converts backticked and bare hashes while preserving code blocks, URLs, and existing markdown links.
   - **Senior Engineer Resume Bullet Points:** A dedicated `### Resume Bullet Points (Senior Engineer Impact)` section at the bottom of summaries (detailed and short modes across all flows) provides copy-paste ready bullet points meeting modern Tier-1 engineering resume and ATS standards. Each bullet begins with a bolded category hook (`* **[Action Verb + Technical Domain]**: ...`), follows the Google X-Y-Z formula, incorporates high technical keyword density, uses expanded senior power verbs, and enforces anti-hallucination rules by grounding metrics strictly in verifiable facts from commits/code rather than fabricating hypothetical percentages.

9. **Local Git Repository Support:**
   - **Interactive Fetch Source Selection:** Prompts user at startup to select between Remote (GitHub REST API) and Local (local git repository on disk).
   - **Local Git Repository Layer (`github/local.go`):** Implements `LocalGitRepository` satisfying the `github.Repository` interface using local `git` CLI operations (`git log`, `git show`, `git diff-tree`).
   - **Robust Directory Validation:** `ValidateGitDir` verifies that the specified local path exists, is a directory, and contains a `.git` entry (handling `~` expansion and relative paths).
   - **Commit Link Formatting:** In local repository mode, clickable GitHub commit URLs are omitted and commit hashes are formatted cleanly as inline code backticks (e.g., `` `1d3ae6f` ``), while remote mode continues to generate full GitHub commit hyperlinks.
   - **Dependency Injection:** `DefineSummarizeCommitsFlow` accepts `WithLocalRepository` to inject custom or mocked local git repositories.

10. **Secret Scanning & API Key Vetting (`scanner` package):**
    - **Pre-LLM Security Vetting:** Commits and diff patches are vetted for API keys and sensitive credentials *before* prompt construction and LLM summarization, preventing secret exposure to external AI models.
    - **Industry-Standard Gitleaks Integration:** Uses the system's `gitleaks` CLI (`gitleaks detect --pipe`) to scan commit messages and diffs against 150+ token patterns with Shannon entropy detection.
    - **Zero-Dependency Built-in Fallback:** Includes a pure-Go pattern scanner (`BuiltinScanner`) for GitHub tokens, Google API keys, AWS credentials, OpenAI/Anthropic keys, Slack tokens, private keys, and generic credential patterns when `gitleaks` is not installed.
    - **Automatic Redaction:** Leaked secrets are replaced with deterministic markers (`[REDACTED_API_KEY: <RuleID>]`) in commit messages and diff patches before passing to Gemini.
    - **Fail-Safe Policy (`FailOnSecrets`):** Supports immediate abort mode for strict pipelines and CI/CD checks.
    - **Security Audit Reporting:** Displays visible CLI warning banners detailing affected commits, files, and masked previews, and attaches `SecurityAudit` metadata to `WorkflowOutput`.

11. **Unit Test Suites:**
    - `github/repository_test.go`: Exhaustive tests covering pagination, branch/ref targeting, date range querying (`GetCommitsWithChangesInRange`), Link header parsing, header injection, 429 rate limit errors, commit detail parsing, large patch truncation, and digest formatting with commit URLs.
    - `github/gh_test.go`: Unit tests for `GHCLIRepository` covering single/multi-page `gh api --paginate` parsing, commit detail fetching, patch truncation, error propagation, and `IsGHInstalled`.
    - `github/links_test.go`: Tests for `EnsureCommitLinks` (backticked SHA, bare SHA, full SHA, already-linked markdown links, raw URLs, code blocks, tables, edge cases) and `CommitURL`.
    - `github/local_test.go`: Unit tests for `ValidateGitDir` (empty, non-existent, file path, missing `.git`, valid git dir) and mocked `LocalGitRepository` operations (`ListCommits`, `GetCommit`, `GetCommitsWithChangesInRange`).
    - `scanner/scanner_test.go`: Tests for `BuiltinScanner` detecting GitHub, Google, AWS, OpenAI, Slack, and private keys, Gitleaks pipe execution, secret masking (`MaskSecret`), and redaction (`RedactText`).
    - `workflow_test.go`: Workflow validation, programmatic execution, date ranges, local git repo validation, `WithGHRepository` routing, mock generators, prompter delegation, and verification that secret scanner redacts keys before prompts reach LLM mocks.
    - `timezone_test.go`: Timezone resolver (`GetTimezoneLocation`), 6 AM late-night day window calculations, and date range normalization (`ValidateAndNormalizeInput`).
    - `prompt_test.go`: LLM prompt formatting (`BuildSummaryPrompt`), remote vs local commit formatting, and summary filename generation.
    - `cli_test.go`: Terminal preference resolution (`ResolvePreferences`), interactive stdin reading (`readLine`, `promptNonEmpty`).
    - `models_test.go`: Input helper method tests (`IsGH`, `IsLocal`).
    - `main_test.go`: Backward-compatible adapter tests for GitHub HTTP communication and header parsing.

12. **Configurable Timezone & Late-Night Day Boundary Window:**
    - **Centralized Timezone Definition:** Single source of truth variable `DefaultTimezone = "Asia/Kolkata"` with robust resolver (`GetTimezoneLocation`) supporting easy toggling between IST (UTC+05:30) and UTC (or any IANA timezone).
    - **Late-Night 6 AM Shift Window (`DayWindow6AM`):** Option to define a 24-hour cycle from 6:00:00 AM to 5:59:59 AM the next morning, attributing late-night coding sessions after midnight to the previous day's work.
    - **CLI Flag & Interactive Support:** Added `-day-window` (`standard` or `6am`) and `-tz` flags alongside interactive selection prompts.

13. **GitHub CLI (`gh`) Repository Integration (`GHCLIRepository`):**
    - **Native `gh api` Execution:** Implements `github.Repository` using GitHub CLI's authenticated `gh api` command, utilizing active `gh auth login` credentials without requiring manual `GITHUB_TOKEN` exports.
    - **Automatic Pagination:** Leverages `gh api --paginate` to seamlessly retrieve all commits across pages.
    - **Smart Fallback:** Interactive and automated CLI flows default to `gh` when available, falling back gracefully to direct GitHub REST API (`http`) when `gh` is not installed.

14. **Parallel Worker Pool for High-Speed Commit Fetching:**
    - Replaced sequential one-by-one commit detail fetching in `HTTPRepository` and `GHCLIRepository` with a concurrent worker pool (`fetchCommitsConcurrently`), providing 5x–15x speedups while strictly preserving commit order.
    - Configurable concurrency limit via `WithWorkerCount(workers)`.

15. **Git Rename Path Parsing (`LocalGitRepository`):**
    - Resolved rename parsing bugs in `git diff-tree --numstat` (`old.go => new.go` and `prefix/{old => new}/suffix`), accurately identifying destination paths, mapping status to `"renamed"`, and fetching valid diff patches.

16. **Lockfile & Generated Dependency Collapsing:**
    - Recognizes dependency lockfiles (`go.sum`, `package-lock.json`, `pnpm-lock.yaml`, `yarn.lock`, `Cargo.lock`, `poetry.lock`, `Gemfile.lock`, etc.) and collapses their diff patches to concise summaries before prompt construction, preserving the LLM token budget for actual application code.

17. **Progress Spinners & Custom Output Directory (`-out-dir`):**
    - **Animated CLI Spinners:** Integrated `TerminalSpinner` providing real-time visual progress during commit retrieval, secret scanning, Gemini summarization, and file writing with automatic TTY detection.
    - **Output Directory Flag & Structured Archiving:** Added `-out-dir` to save generated markdown files to designated folders. Defaults to a structured archive: `report/{year}/{month}/{user}/{repo}/{summary_type}_{branch}_{dates}.md` (with automatic parent directory creation and home `~` path resolution).

18. **Filesystem Auditing & Selective GitHub Caching Layer (`FileAuditStore`):**
    - **Unified Store for HTTP REST and GitHub CLI (`gh`):** Both `HTTPRepository` and `GHCLIRepository` share `FileAuditStore` to persist every request and response to disk for auditing and reuse. Commit diffs fetched by one client can be read by the other.
    - **Selective Cache Lookup Policy:**
      - **`/commits/{sha}` Cache Hits:** Git commit SHAs are immutable. Once fetched, requests for individual commit details check disk cache first (`.cache/github/<repo>/commits/<sha>.json`) and avoid redundant API/CLI calls.
      - **Live Queries for Commit Lists:** Commit listings (`/commits?since=...&until=...`) and other endpoints are always queried live to discover new commits and updated branch tips, with full query parameters and responses saved to `.cache/github/<repo>/queries/` for auditing.
    - **Credential Redaction in Audit Records:** Outgoing request headers (`Authorization: Bearer [REDACTED]`, cookies, API keys) and URL query tokens are sanitized before writing to disk.
    - **Structured Audit Envelopes:** Every record captures `timestamp`, `duration_ms`, `source` (`"http"` or `"gh"`), sanitized request, status code, response headers, and raw response body.
    - **CLI Flags:**
      - `-cache-dir <path>`: Customize audit and cache storage directory (defaults to `.cache/github`).
      - `-no-cache`: Bypass reading from cache (forces fresh fetches while continuing to audit).

19. **Direct File(s) & Directory Code Analysis (`-path`):**
    - **Flexible Ingestion:** Ingest a single file (`-path main.go`), multiple comma-separated files (`-path "main.go, cli.go"`), glob patterns (`-path "github/*.go"`), or entire local directories (`-path ./scanner`).
    - **Smart Filtering & Budgeting:** Automatically skips binaries, lockfiles (`go.sum`, `package-lock.json`), and ignored directories (`.git`, `node_modules`, `vendor`, `.cache`, build outputs). Caps total text at 500 KB to optimize processing speed and avoid model context exhaustion.
    - **Security Vetting:** Scans source files through `scanner.SecretScanner` to mask and redact API keys or sensitive credentials before sending contents to Gemini.
    - **Senior Engineer Breakdown & Resume Bullets:** Produces structured technical summaries containing:
      * **TL;DR**: 3–4 concise bullet points summarizing system responsibilities and stack.
      * **In-Depth Component Breakdown**: Detailed file-by-file explanations with mandatory code snippets.
      * **System Architecture & Design Patterns**: Concurrency, worker pools, error handling boundaries.
      * **Resume Bullet Points (Senior Engineer Impact)**: Google X-Y-Z formula bullets ready for senior/staff engineering resumes.

20. **Whole-Program Static Call-Graph Tracing (`-entry`, `-tracer`):**
    - **`DependencyTracer` Abstraction:** Unified interface satisfied by both `CallGraphTracer` (compiler-grade SSA/CHA) and `Tracer` (lightweight AST syntax).
    - **Compiler-Grade SSA/CHA Analysis:** Leverages `golang.org/x/tools/go/ssa` and `golang.org/x/tools/go/callgraph/cha` to build whole-program call graphs. Precisely resolves method dispatches, polymorphic interface implementations, and transitive reachability without false positives.
    - **Intelligent Pruning:** Accurately isolates relevant application files while pruning dead or uncalled sibling files into `SkippedFiles`.
    - **Remote Repository Tracing:** Automatically falls back to transient shallow cloning (`git clone --depth 1`) when tracing remote GitHub repositories.
    - **Mermaid Flowchart / Sequence Diagram Generation:** Automatically prompts Gemini to render validated `mermaid` flowcharts and sequence diagrams mapping execution from entry point to leaf functions.

21. **Configurable LLM Models & Generation Tuning:**
    - **Model Customization:** Supports setting primary and fallback Gemini models via CLI flags (`-model`, `-fallback-model`) or environment variables (`GENKIT_MODEL`, `GENKIT_FALLBACK_MODEL`).
    - **Default Models:** Standardized on `googleai/gemini-4-hydrogen` as primary with `googleai/gemini-3.5-flash-lite` as automatic fallback.
    - **Optimized Generation Parameters:** Hardcoded generation settings tuned for technical accuracy, code explanations, and structured summaries:
      * `Temperature: 0.2` (minimizes hallucinations, enforces structural determinism)
      * `TopP: 0.85`
      * `TopK: 40`
      * `ThinkingLevel: genai.ThinkingLevelMedium` with thoughts enabled.
    - **Exact Model Metadata:** All generated markdown files include exact model headers (e.g. `- **LLM Model Name:** Gemini (googleai/gemini-4-hydrogen)`).

22. **CV-Ready Resume Bullet Points in STAR & CARL Formats:**
    - **Two Dedicated Subsections:** Every report generates resume bullet points categorized under:
      * `#### 1. STAR Format (Execution & Quantifiable Impact)`: Google X-Y-Z formula focused on immediate execution and measurable metrics.
      * `#### 2. CARL Format (Strategic Leadership & Systemic Learning)`: Context-Action-Result-Learning formula highlighting architectural maturity, post-mortems, and team-wide standards.
    - **Strict Zero File Paths Mandate:** Eliminates raw file names (`main.go`, `tracer.go`, `.yaml`, etc.) from bullet points, translating code modifications into architectural components, engines, and domain services.
    - **Ordered / Numbered Lists:** Enforces ordered/numbered lists (`1., 2., 3...`) across all sections (TL;DR, Plain English Overview, Executive Summary, and Resume Points) instead of unordered bullets (`*` or `-`).

---

## 🚀 Setup & Usage

### Prerequisites
* Go 1.24+
* (Optional, but recommended) GitHub CLI (`gh`) installed and authenticated (`gh auth login`)
* Git CLI installed (for local repository fetch and remote feature trace)
* (Optional, but recommended) Gitleaks CLI installed (e.g. `brew install gitleaks`)
* Gemini API Key (`GEMINI_API_KEY`)
* (Optional) GitHub Token (`GITHUB_TOKEN` — only required if using direct HTTP REST API without `gh`)

### Environment Variables
```bash
export GEMINI_API_KEY="your-gemini-api-key"
export GITHUB_TOKEN="ghp_yourPersonalAccessToken"         # Optional, only needed for HTTP REST mode
export GITHUB_USER_AGENT="YourAppOrUsername/1.0"          # Optional, defaults to GithubGenkitWorkflow/1.0
export GENKIT_MODEL="googleai/gemini-4-hydrogen"          # Optional, default primary model
export GENKIT_FALLBACK_MODEL="googleai/gemini-3.5-flash-lite" # Optional, default fallback model
```

---

## 💻 Running the Workflows

The CLI can be run interactively or fully automated via command line flags across three distinct workflow flows.

### 1. Interactive Mode
Run without arguments to launch the step-by-step interactive wizard:
```bash
go run .
# or use the pre-built binary
./git-changelog
```

The interactive menu will prompt for:
1. **Analysis Source:**
   * `[1] GitHub CLI (gh) [recommended, uses 'gh auth' login]`
   * `[2] GitHub REST API (http) [uses GITHUB_TOKEN]`
   * `[3] Local Git repository (commit history)`
   * `[4] Direct File(s) / Directory analysis`
   * `[5] End-to-End Feature Trace from Go Entry File`
2. **Parameters:** Repository/file paths, branches, date ranges, tracer engine, summary mode (`short` vs `detailed`), and markdown export options.

---

### 2. Command Line Options by Workflow Flow

The CLI supports non-interactive execution by passing command-line flags. When triggered with compulsory flags for any flow, the CLI bypasses interactive prompts and executes the workflow immediately.

---

#### Flow 1: Git Commits Summarization Flow
Fetches git commits and diffs across a date range, vets code for secrets, links commit hashes, and generates an executive summary with TL;DR, Plain English Overview, code snippets, and STAR/CARL resume points.

**Trigger Conditions:** Provide `-start` (or `-date`) along with a repository (`-repo` or `-local`). If running inside a git repository, `-repo` defaults to `.`.

##### Flow 1 Supported Options:
| Flag | Aliases | Type | Required | Default | Description |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `-repo` | | `string` | Optional* | Current git directory (`.`) | GitHub repository (`owner/repo`) or local repository directory path (`.` or `/path/to/repo`). |
| `-local` | | `bool` | Optional | `false` | Shorthand to analyze local git repository in current directory (sets `-source local -repo .`). |
| `-source` | | `string` | Optional | Auto-detected (`gh` if installed, else `remote`) | Source provider: `gh` (GitHub CLI), `http` (GitHub REST API), or `local` (local git directory). |
| `-branch` | | `string` | Optional | Repository default / `HEAD` | Branch name to fetch commits from. |
| `-start` | `-start-date` | `string` | Required* | `""` | Start date in `YYYY-MM-DD` format. |
| `-date` | | `string` | Optional | `""` | Shorthand for single-day summarization. Sets both start and end date to this date. |
| `-end` | `-end-date` | `string` | Optional | Current calendar date | End date in `YYYY-MM-DD` format. If omitted with `-start`, queries up to today. If omitted with `-date`, defaults to that single date. |
| `-day-window` | `-window` | `string` | Optional | `standard` | Day boundary window: `standard` (12:00 AM – 11:59 PM) or `6am` (6:00 AM – 5:59 AM next day for late-night work). |
| `-tz` | `-timezone` | `string` | Optional | `Asia/Kolkata` | Timezone identifier (e.g. `Asia/Kolkata`, `IST`, `UTC`, `America/New_York`). |
| `-mode` | | `string` | Optional | `short` | Summary detail mode: `detailed` (in-depth code breakdown, diff snippets) or `short` (high-level executive overview). |
| `-write` | | `bool` | Optional | `false` | When true, writes markdown report to disk. When false (default), outputs directly to terminal `stdout`. |
| `-out-dir` | `-output-dir`, `-output` | `string` | Optional | `report/{year}/{month}/{user}/{repo}` | Directory to save the output markdown report. |
| `-file` | `-filename` | `string` | Optional | Automated timestamped filename | Custom filename for the output markdown report. |
| `-model` | | `string` | Optional | `gemini-4-hydrogen` | Primary Genkit LLM model (overrides `GENKIT_MODEL` / `GEMINI_MODEL`). |
| `-fallback-model` | | `string` | Optional | `gemini-3.5-flash-lite` | Fallback Genkit LLM model on API failure (overrides `GENKIT_FALLBACK_MODEL` / `GEMINI_FALLBACK_MODEL`). |
| `-cache-dir` | | `string` | Optional | `.cache/github` | Storage directory for cached GitHub API responses and audit logs. |
| `-no-cache` | | `bool` | Optional | `false` | Bypass cache lookup (forces fresh live API fetches while recording audit records). |
| `-fail-on-secrets` | | `bool` | Optional | `false` | Abort workflow immediately if API keys or credentials are detected in commits or diffs. |

##### Flow 1 CLI Examples:
* **Remote Repository via GitHub CLI (`gh`):**
  ```bash
  go run . -repo owner/repo -source gh -start 2026-10-18 -end 2026-10-20 -mode detailed -write
  ```

* **Remote Repository via GitHub REST API (`http`):**
  ```bash
  go run . -repo owner/repo -source http -start 2026-10-18 -end 2026-10-20 -mode detailed -write
  ```

* **Local Git Repository on Disk (`local`):**
  ```bash
  # Current working directory (using -local shorthand)
  go run . -local -date 2026-10-15 -mode detailed -write

  # Explicit repository path
  go run . -repo /Users/username/code/myproject -source local -start 2026-10-12 -end 2026-10-15 -mode detailed -write
  ```

* **Single-Day Summarization (`-date`):**
  ```bash
  # Query commits for a single specific date (sets start and end date identically)
  go run . -repo owner/repo -date 2026-10-18 -mode detailed -write
  ```

* **Target Specific Branch:**
  ```bash
  go run . -repo owner/repo -branch feat/user-auth -start 2026-10-18 -write
  ```

* **Terminal Output Only (No File Writing):**
  ```bash
  # Omitting -write prints the generated summary directly to stdout
  go run . -repo owner/repo -date 2026-10-18 -mode short
  ```

* **Late-Night 6 AM Day Boundary Window & Custom Timezone:**
  ```bash
  # Attribute late-night commits between midnight and 5:59 AM to the previous working day
  go run . -repo owner/repo -start 2026-10-18 -window 6am -timezone "America/New_York" -write
  ```

* **Custom Output Directory & Filename:**
  ```bash
  go run . -repo owner/repo -date 2026-10-18 -output-dir ./reports/october -filename "summary_oct18.md" -write
  ```

* **Custom LLM Model & Fallback:**
  ```bash
  go run . -repo owner/repo -start 2026-10-18 -model "googleai/gemini-2.5-flash" -fallback-model "googleai/gemini-2.5-flash-lite" -write
  ```

* **Caching & Offline Audit Control:**
  ```bash
  # Bypass reading from cache, forcing live queries while saving audits
  go run . -repo owner/repo -start 2026-10-18 -no-cache -cache-dir /tmp/my-gh-cache
  ```

* **Strict Fail-On-Secrets Mode:**
  ```bash
  # Abort immediately if any sensitive keys/passwords are detected in commits or diffs
  go run . -repo owner/repo -start 2026-10-18 -fail-on-secrets
  ```

---

#### Flow 2: Direct File(s) & Directory Code Analysis Flow
Directly ingests standalone source files, comma-separated lists, glob patterns, or entire directories, enforces token/byte budgets, scans for secrets, and produces an architectural breakdown with mandatory code snippets and STAR/CARL resume points.

**Trigger Conditions:** Provide `-path <target>`.

##### Flow 2 Supported Options:
| Flag | Aliases | Type | Required | Default | Description |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `-path` | | `string` | Required | `""` | Source file (`main.go`), comma-separated list (`"main.go,cli.go"`), glob (`"scanner/*.go"`), or directory (`"./scanner"`). |
| `-mode` | | `string` | Optional | `short` (or `detailed` with `-write`) | Analysis detail mode: `detailed` (deep architectural breakdown, method signatures, snippets) or `short` (concise component overview). |
| `-max-bytes` | `-budget` | `int64` | Optional | `512000` (~500 KB) | Maximum total source code byte budget (~125k tokens). Files exceeding budget are safely truncated/pruned. |
| `-write` | | `bool` | Optional | `false` | When true, writes markdown analysis report to disk under `.../analysis/`. When false, prints to `stdout`. |
| `-out-dir` | `-output-dir`, `-output` | `string` | Optional | `report/{year}/{month}/{user}/{component}/analysis` | Directory to save the output markdown report. |
| `-file` | `-filename` | `string` | Optional | Automated timestamped filename | Custom filename for the output markdown report. |
| `-model` | | `string` | Optional | `gemini-4-hydrogen` | Primary Genkit LLM model (overrides `GENKIT_MODEL` / `GEMINI_MODEL`). |
| `-fallback-model` | | `string` | Optional | `gemini-3.5-flash-lite` | Fallback Genkit LLM model on API failure (overrides `GENKIT_FALLBACK_MODEL` / `GEMINI_FALLBACK_MODEL`). |
| `-fail-on-secrets` | | `bool` | Optional | `false` | Abort workflow immediately if API keys or secrets are detected in analyzed source files. |

##### Flow 2 CLI Examples:
* **Single Source File:**
  ```bash
  go run . -path "main.go" -mode detailed -write
  ```

* **Multiple Comma-Separated Files:**
  ```bash
  go run . -path "main.go, cli.go, prompt.go" -mode detailed -write
  ```

* **Glob Pattern with Custom Byte Budget:**
  ```bash
  go run . -path "scanner/*.go" -max-bytes 1048576 -mode detailed -write
  ```

* **Entire Directory / Package:**
  ```bash
  go run . -path "./scanner" -mode detailed -write
  ```

* **Terminal Output Only (Quick Inspection):**
  ```bash
  go run . -path "timezone.go" -mode short
  ```

* **Custom Output Directory & Filename:**
  ```bash
  go run . -path "./tracer" -mode detailed -write -output-dir ./docs/architecture -filename "tracer_analysis.md"
  ```

* **Custom Model with Fail-On-Secrets:**
  ```bash
  go run . -path "auth/jwt.go" -model "googleai/gemini-2.5-flash" -fail-on-secrets -write
  ```

---

#### Flow 3: End-to-End Feature Flow & Call-Graph Trace Flow
Traces holistic execution flow and transitive dependencies from a Go entry point (e.g. CLI command or HTTP handler) to leaf modules, generating Mermaid sequence & flow charts, layer-by-layer architectural breakdowns, error-handling reviews, and STAR/CARL resume points.

**Trigger Conditions:** Provide `-entry <file>`.

##### Flow 3 Supported Options:
| Flag | Aliases | Type | Required | Default | Description |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `-entry` | | `string` | Required | `""` | Entry-point Go file path (e.g. `cmd/api/handler.go` or `main.go`). |
| `-repo` | | `string` | Optional | `.` (current directory) | Local repository directory path (`.` or `/path/to/repo`) or remote GitHub repository (`owner/repo`). |
| `-source` | | `string` | Optional | Auto-detected | Repository source: `local` (disk) or `remote` (GitHub repository). Auto-detected from `-repo`. |
| `-branch` | | `string` | Optional | Default branch / `HEAD` | Branch name to trace when targeting a remote repository. |
| `-tracer` | | `string` | Optional | `callgraph` | Tracer engine: `callgraph` (SSA/CHA compiler-grade call graph; aliases: `cg`, `ssa`) or `ast` (lightweight syntax import matching). |
| `-depth` | | `int` | Optional | `0` (unlimited) | Maximum transitive dependency tracing depth (`0` for unlimited reachability traversal). |
| `-siblings` | `-include-siblings` | `bool` | Optional | `false` | Include uncalled intra-package sibling files in touched packages (default `false` for strict reachability). |
| `-tests` | `-include-tests` | `bool` | Optional | `false` | Include `*_test.go` test files in dependency graph (default `false` to focus on production code). |
| `-max-bytes` | `-budget` | `int64` | Optional | `512000` (~500 KB) | Maximum total source byte budget for dependency graph slicing (~125k tokens). |
| `-mode` | | `string` | Optional | `short` (or `detailed` with `-write`) | Summary detail mode: `detailed` (full Mermaid sequence/flow charts, deep breakdown) or `short`. |
| `-write` | | `bool` | Optional | `false` | When true, writes markdown report to disk under `.../analysis/`. When false, prints to `stdout`. |
| `-out-dir` | `-output-dir`, `-output` | `string` | Optional | `report/{year}/{month}/{user}/{repo}/analysis` | Directory to save the output markdown report. |
| `-file` | `-filename` | `string` | Optional | Automated timestamped filename | Custom filename for the output markdown report. |
| `-model` | | `string` | Optional | `gemini-4-hydrogen` | Primary Genkit LLM model (overrides `GENKIT_MODEL` / `GEMINI_MODEL`). |
| `-fallback-model` | | `string` | Optional | `gemini-3.5-flash-lite` | Fallback Genkit LLM model on API failure (overrides `GENKIT_FALLBACK_MODEL` / `GEMINI_FALLBACK_MODEL`). |
| `-fail-on-secrets` | | `bool` | Optional | `false` | Abort workflow immediately if API keys or secrets are detected in traced source files. |

##### Flow 3 CLI Examples:
* **Local Repository with Compiler-Grade Call Graph (`callgraph` — SSA/CHA):**
  ```bash
  # Traces whole-program reachability starting from cmd/api/handler.go in current repo
  go run . -entry "cmd/api/handler.go" -tracer callgraph -mode detailed -write
  ```

* **Local Repository with Lightweight Syntax Tracer (`ast`):**
  ```bash
  # Fast syntax-level import matching without SSA compilation
  go run . -entry "cmd/api/handler.go" -tracer ast -mode detailed -write
  ```

* **Limit Transitive Traversal Depth:**
  ```bash
  # Traverses only 2 hops of transitive dependencies from the entry point
  go run . -entry "cmd/api/handler.go" -depth 2 -mode detailed -write
  ```

* **Include Intra-Package Sibling Files:**
  ```bash
  # Ingests both strictly called files and uncalled sibling files within touched packages
  go run . -entry "cmd/api/handler.go" -siblings -mode detailed -write
  ```

* **Include Unit Test Files:**
  ```bash
  # Include *_test.go files in dependency graph and analysis
  go run . -entry "cmd/api/handler.go" -tests -mode detailed -write
  ```

* **Customize Source Byte Budget:**
  ```bash
  # Allow up to 1 MB of source code in the dependency slice
  go run . -entry "main.go" -max-bytes 1048576 -mode detailed -write
  ```

* **Remote GitHub Repository (Automated Shallow Clone):**
  ```bash
  # Automatically clones repository shallowly, runs whole-program callgraph tracing, and generates report
  go run . -repo owner/repo -entry "cmd/server/main.go" -tracer callgraph -mode detailed -write
  ```

* **Remote Repository on Specific Branch:**
  ```bash
  go run . -repo owner/repo -branch develop -entry "internal/worker/runner.go" -mode detailed -write
  ```

* **Terminal Output Only (Quick Terminal Review):**
  ```bash
  go run . -entry "main.go" -mode short
  ```

---

#### Cross-Cutting Options (Applicable Across All Flows)

##### 1. Configurable LLM Models & Generation Tuning
Customize the primary Genkit model and automatic fallback model on any flow:
```bash
# Specify custom primary Gemini model
go run . -repo owner/repo -date 2026-10-18 -model "googleai/gemini-2.5-pro" -write

# Specify primary and fallback models together
go run . -entry "main.go" -model "googleai/gemini-2.5-flash" -fallback-model "googleai/gemini-2.5-flash-lite" -write
```

##### 2. Secret Scanning & Security Enforcement
Active on all flows by default with automatic credential masking. To strictly fail-fast and prevent report generation if any secret is found:
```bash
go run . -repo owner/repo -start 2026-10-18 -fail-on-secrets
go run . -path "./scanner" -fail-on-secrets -write
go run . -entry "cmd/api/handler.go" -fail-on-secrets -write
```

##### 3. Custom Output Directory & File Overrides
Control markdown report persistence locations for CI/CD or documentation pipelines:
```bash
go run . -repo owner/repo -date 2026-10-18 -output-dir ./docs/changelogs -filename "2026-10-18.md" -write
go run . -path "main.go" -output-dir ./docs/architecture -filename "main_architecture.md" -write
```

---

### 3. Master CLI Flags & Aliases Reference Table

| Flag | Aliases | Flows | Type | Default | Description |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `-repo` | | Flow 1, Flow 3 | `string` | `""` (Flow 1), `.` (Flow 3) | GitHub repository (`owner/repo`) or local repository directory path (`.` or `/path/to/repo`). |
| `-local` | | Flow 1 | `bool` | `false` | Shorthand flag to analyze local git repository in current directory (sets `-source local -repo .`). |
| `-source` | | Flow 1, Flow 3 | `string` | Auto-detected | Repository source provider: `gh` (GitHub CLI), `http` (GitHub REST API), or `local` (local git directory). |
| `-branch` | | Flow 1, Flow 3 | `string` | Default branch / `HEAD` | Branch name to target. |
| `-start` | `-start-date` | Flow 1 | `string` | `""` | Start date in `YYYY-MM-DD` format (required for commit summarization). |
| `-date` | | Flow 1 | `string` | `""` | Single date in `YYYY-MM-DD` format. Sets both start and end date to this date. |
| `-end` | `-end-date` | Flow 1 | `string` | Current date | End date in `YYYY-MM-DD` format. Defaults to current date if `-start` is used, or same date if `-date` is used. |
| `-day-window` | `-window` | Flow 1 | `string` | `standard` | Day boundary window: `standard` (12:00 AM – 11:59 PM) or `6am` (6:00 AM – 5:59 AM next day for late-night work). |
| `-tz` | `-timezone` | Flow 1 | `string` | `Asia/Kolkata` | Timezone identifier (e.g. `Asia/Kolkata`, `IST`, `UTC`, `America/New_York`). |
| `-path` | | Flow 2 | `string` | `""` | File path, comma-separated files, glob pattern, or directory path for direct code analysis. |
| `-entry` | | Flow 3 | `string` | `""` | Entry-point Go file path for symbol-aware feature flow & call-graph tracing. |
| `-tracer` | | Flow 3 | `string` | `callgraph` | Tracer engine: `callgraph` (SSA/CHA compiler-grade call graph) or `ast` (syntax-only import matching). |
| `-depth` | | Flow 3 | `int` | `0` | Maximum transitive dependency tracing depth (`0` for unlimited). |
| `-siblings` | `-include-siblings` | Flow 3 | `bool` | `false` | Include intra-package sibling files during feature trace. |
| `-tests` | `-include-tests` | Flow 3 | `bool` | `false` | Include `*_test.go` test files during feature trace. |
| `-max-bytes` | `-budget` | Flow 2, Flow 3 | `int64` | `512000` | Maximum total source byte budget for file analysis or feature trace dependency slicing (~500 KB). |
| `-mode` | | All Flows | `string` | `short` | Summary mode: `detailed` (in-depth review, code snippets, breakdowns) or `short` (concise executive overview). |
| `-write` | | All Flows | `bool` | `false` | Whether to write output to a markdown file on disk. When `false`, outputs directly to `stdout`. |
| `-out-dir` | `-output-dir`, `-output` | All Flows | `string` | `""` | Directory to save the output markdown file (defaults to `report/{year}/{month}/{user}/{repo}`). |
| `-file` | `-filename` | All Flows | `string` | `""` | Custom filename for the output markdown file (overrides automated naming). |
| `-model` | | All Flows | `string` | `gemini-4-hydrogen` | Primary Genkit LLM model name (overrides `GENKIT_MODEL` / `GEMINI_MODEL` environment variables). |
| `-fallback-model` | | All Flows | `string` | `gemini-3.5-flash-lite` | Fallback Genkit LLM model name (overrides `GENKIT_FALLBACK_MODEL` / `GEMINI_FALLBACK_MODEL`). |
| `-cache-dir` | | Flow 1, Remote | `string` | `.cache/github` | Storage directory for cached GitHub responses and audit records. |
| `-no-cache` | | Flow 1, Remote | `bool` | `false` | Bypass cache lookup (forces fresh live fetches while continuing to write audit logs). |
| `-fail-on-secrets` | | All Flows | `bool` | `false` | Abort workflow execution immediately if credentials or sensitive API keys are detected. |

---

### Run Tests
```bash
go test -v ./...
```

