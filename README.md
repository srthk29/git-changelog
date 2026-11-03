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
      * **Resume Bullet Points (Senior Engineer Impact)**: 3–5 Google X-Y-Z formula bullets ready for senior/staff engineering resumes.



---

## 🚀 Setup & Usage

### Prerequisites
* Go 1.24+
* (Optional, but recommended) GitHub CLI (`gh`) installed and authenticated (`gh auth login`)
* Git CLI installed (for local repository fetch)
* (Optional, but recommended) Gitleaks CLI installed (e.g. `brew install gitleaks`)
* Gemini API Key (`GEMINI_API_KEY`)
* (Optional) GitHub Token (`GITHUB_TOKEN` — only required if using direct HTTP REST API without `gh`)

### Environment Variables
```bash
export GEMINI_API_KEY="your-gemini-api-key"
export GITHUB_TOKEN="ghp_yourPersonalAccessToken"     # Optional, only needed for HTTP REST mode
export GITHUB_USER_AGENT="YourAppOrUsername/1.0"      # Optional, defaults to GithubGenkitWorkflow/1.0
```

### Run the Application

#### Interactive Mode
```bash
go run .
```

When prompted:
1. Choose analysis source: `[1] GitHub CLI (gh) [recommended]`, `[2] GitHub REST API (http)`, `[3] Local (Git repository)`, or `[4] Direct File(s) / Directory analysis`.
2. Depending on the selected mode:
   - **GitHub CLI / REST**: Enter GitHub repository in `owner/repo` format (e.g., `golang/go`) and branch name (or leave blank for default branch).
   - **Local Git Repository**: Enter local repository directory path (e.g., `/path/to/myrepo` or `.`), which is validated for directory existence and `.git` presence, followed by branch name (or leave blank for current `HEAD`).
   - **Direct File(s) / Directory**: Enter a file path, comma-separated files, or directory path (e.g., `main.go,cli.go` or `./scanner`).
3. For git commit sources: enter start date in `YYYY-MM-DD` format and optional end date, followed by day boundary window.
4. Choose summary mode (`short` executive summary or `detailed` technical review with code snippets & resume points).
5. Optionally choose whether to export the output to a markdown file.

#### Non-Interactive / Scripted Mode
```bash
# Direct File / Directory Code Analysis
go run . -path "./scanner" -mode detailed -write
go run . -path "main.go, cli.go, prompt.go" -mode detailed -write

# Standard run with automatic GitHub CLI fetch and caching to .cache/github
go run . -repo srthk29/rss-sqlite3 -source gh -start 2026-10-18 -end 2026-10-20 -day-window 6am -mode detailed -write -out-dir reports

# Custom cache directory or bypass cache reading
go run . -repo srthk29/rss-sqlite3 -start 2026-10-18 -cache-dir /tmp/my-gh-cache
go run . -repo srthk29/rss-sqlite3 -start 2026-10-18 -no-cache
```

### Run Tests
```bash
go test -v ./...
```

