# `git-changelog`

> **AI Disclosure:** This project was built collaboratively by a human developer and AI using **Antigravity CLI** powered by **Google Gemini** models (Gemini 3.8 Flash and Gemini 4 Hydrogen).

An AI-powered Go CLI and [Firebase Genkit](https://github.com/firebase/genkit) workflow for summarizing Git commit activity, analyzing source files and directories, and tracing end-to-end Go feature call graphs using Google Gemini.

Outputs structured technical reports with ordered TL;DRs, non-technical plain English overviews, diff/code breakdowns, Mermaid architecture diagrams, and CV-ready resume bullet points in STAR and CARL formats.

---

## Key Features

* **Three Distinct Analysis Flows:**
  1. **Git Commits Summarization:** Fetch commits and diffs across a date range from GitHub CLI (`gh`), GitHub REST API (`http`), or a local Git repository (`local`), with support for branch targeting, custom timezones, and late-night 6 AM day boundary windows.
  2. **Direct File(s) & Directory Code Analysis:** Ingest single files, comma-separated file lists, glob patterns, or entire directories within configurable byte budgets.
  3. **End-to-End Go Feature & Call-Graph Trace:** Trace transitive dependencies from a Go entry-point file using compiler-grade SSA/CHA whole-program call graphs (`callgraph`) or syntax-level AST matching (`ast`), generating Mermaid flowcharts and sequence diagrams.
* **Pre-LLM Secret Scanning & Redaction:** Automatically scans commits, diffs, and source files via `gitleaks` (if installed) with a built-in zero-dependency Go fallback scanner, masking sensitive tokens before any data reaches the LLM, plus an optional `-fail-on-secrets` gate.
* **CV-Ready Resume Bullet Points (STAR & CARL):** Generates ordered resume bullet points split into **STAR** (Execution & Quantifiable Impact) and **CARL** (Strategic Leadership & Systemic Learning) subsections without referencing raw file names.
* **Deterministic Commit Linking & Lockfile Collapsing:** Automatically converts commit SHAs to clickable GitHub commit links in remote mode and collapses noisy lockfiles (`go.sum`, `package-lock.json`, etc.) to preserve token budgets.
* **Configurable Models & Automatic Fallback:** Override primary and fallback Gemini models via CLI flags or environment variables.
* **Filesystem Auditing & Selective Caching:** Persists GitHub API/CLI request audits and caches immutable commit details under `.cache/github` with credential redaction.

---

## Setup & Installation

### Prerequisites

* **Go 1.24+**
* **Gemini API Key** (`GEMINI_API_KEY`)
* **Git CLI** (required for local repository commit history and remote shallow-clone feature tracing)
* *(Optional, recommended)* **GitHub CLI (`gh`)** installed and authenticated (`gh auth login`)
* *(Optional, recommended)* **Gitleaks CLI** (`brew install gitleaks`) for extended secret scanning
* *(Optional)* **GitHub Token** (`GITHUB_TOKEN`) — only needed when using direct HTTP REST mode without `gh`

### Build

```bash
git clone https://github.com/srthk29/GithubGenkitWorkflow.git
cd GithubGenkitWorkflow
go build -o git-changelog .
```

You can run commands either with `./git-changelog` or directly via `go run .`.

### Environment Variables

```bash
export GEMINI_API_KEY="your-gemini-api-key"
export GITHUB_TOKEN="ghp_yourPersonalAccessToken"             # Optional: only needed for HTTP REST mode
export GITHUB_USER_AGENT="YourAppOrUsername/1.0"              # Optional: defaults to GithubGenkitWorkflow/1.0
export GENKIT_MODEL="googleai/gemini-4-hydrogen"              # Optional: override default primary model
export GENKIT_FALLBACK_MODEL="googleai/gemini-3.5-flash-lite" # Optional: override default fallback model
```

---

## Running the Workflows

The CLI can be run interactively or fully automated via command-line flags across all three flows.

### 1. Interactive Mode

Run without arguments to launch the step-by-step interactive wizard:

```bash
./git-changelog
# or
go run .
```

The interactive menu prompts for:
1. **Analysis Source:**
   * `[1] GitHub CLI (gh)` (uses `gh auth` login)
   * `[2] GitHub REST API (http)` (uses `GITHUB_TOKEN`)
   * `[3] Local Git repository (commit history)`
   * `[4] Direct File(s) / Directory analysis`
   * `[5] End-to-End Feature Trace from Go Entry File`
2. **Parameters:** Repository or file paths, branches, date ranges, tracer engine, summary mode (`short` vs `detailed`), and Markdown export options.

---

### 2. Command Line Options by Workflow Flow

Passing compulsory flags for any flow bypasses interactive prompts and executes the workflow directly.

#### Flow 1: Git Commits Summarization Flow

Fetches Git commits and diffs across a date range, vets code for secrets, links commit hashes, and generates a structured summary with TL;DR, Plain English Overview, code snippets, and STAR/CARL resume points.

**Trigger Conditions:** Provide `-start` (or `-date`) along with a repository (`-repo` or `-local`). If running inside a Git repository, `-repo` defaults to `.`.

##### Flow 1 Supported Options

| Flag | Aliases | Type | Required | Default | Description |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `-repo` | | `string` | Optional* | Current git directory (`.`) | GitHub repository (`owner/repo`) or local repository directory path (`.` or `/path/to/repo`). |
| `-local` | | `bool` | Optional | `false` | Shorthand to analyze local git repository in current directory (sets `-source local -repo .`). |
| `-source` | | `string` | Optional | Auto-detected (`gh` if installed, else `remote`) | Source provider: `gh` (GitHub CLI), `http` (GitHub REST API), or `local` (local git directory). |
| `-branch` | | `string` | Optional | Repository default / `HEAD` | Branch name to fetch commits from. |
| `-start` | `-start-date` | `string` | Required* | `""` | Start date in `YYYY-MM-DD` format. |
| `-date` | | `string` | Optional | `""` | Shorthand for single-day summarization. Sets both start and end date to this date. |
| `-end` | `-end-date` | `string` | Optional | Current calendar date | End date in `YYYY-MM-DD` format. If omitted with `-start`, queries up to today. If omitted with `-date`, defaults to that single date. |
| `-day-window` | `-window` | `string` | Optional | `standard` | Day boundary window: `standard` (12:00 AM - 11:59 PM) or `6am` (6:00 AM - 5:59 AM next day for late-night work). |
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

##### Flow 1 CLI Examples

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
  go run . -repo /path/to/your/project -source local -start 2026-10-12 -end 2026-10-15 -mode detailed -write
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

Directly ingests standalone source files, comma-separated lists, glob patterns, or entire directories, enforces token/byte budgets, scans for secrets, and produces an architectural breakdown with code snippets and STAR/CARL resume points.

**Trigger Conditions:** Provide `-path <target>`.

##### Flow 2 Supported Options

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

##### Flow 2 CLI Examples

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

Traces execution flow and transitive dependencies from a Go entry point (e.g., CLI command or HTTP handler) to leaf modules, generating Mermaid sequence & flow charts, layer-by-layer architectural breakdowns, error-handling reviews, and STAR/CARL resume points.

**Trigger Conditions:** Provide `-entry <file>`.

##### Flow 3 Supported Options

| Flag | Aliases | Type | Required | Default | Description |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `-entry` | | `string` | Required | `""` | Entry-point Go file path (e.g., `cmd/api/handler.go` or `main.go`). |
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

##### Flow 3 CLI Examples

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

##### 1. Configurable LLM Models & Fallbacks

Customize the primary Genkit model and automatic fallback model on any flow:

```bash
# Specify custom primary Gemini model
go run . -repo owner/repo -date 2026-10-18 -model "googleai/gemini-2.5-pro" -write

# Specify primary and fallback models together
go run . -entry "main.go" -model "googleai/gemini-2.5-flash" -fallback-model "googleai/gemini-2.5-flash-lite" -write
```

##### 2. Secret Scanning & Security Enforcement

Active on all flows by default with automatic credential masking. To fail fast and prevent report generation if any secret is found:

```bash
go run . -repo owner/repo -start 2026-10-18 -fail-on-secrets
go run . -path "./scanner" -fail-on-secrets -write
go run . -entry "cmd/api/handler.go" -fail-on-secrets -write
```

##### 3. Custom Output Directory & File Overrides

Control Markdown report persistence locations for CI/CD or documentation pipelines:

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
| `-day-window` | `-window` | Flow 1 | `string` | `standard` | Day boundary window: `standard` (12:00 AM - 11:59 PM) or `6am` (6:00 AM - 5:59 AM next day for late-night work). |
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

## Output & Report Archiving

When `-write` is enabled without `-out-dir`, reports are automatically organized by date, repository owner/user, and project:

* **Commit Summaries (Flow 1):** `report/{year}/{month}/{user}/{repo}/commits_{mode}_{branch}_{dates}.md`
* **Code & Feature Trace Analysis (Flow 2 & 3):** `report/{year}/{month}/{user}/{repo}/analysis/{type}_{mode}_{target}_{timestamp}.md`

All detected credentials are redacted to `[REDACTED_API_KEY: <RuleID>]` prior to LLM invocation, and audit summaries are displayed in the CLI output.

---

## Running Tests

```bash
go test -v ./...
```
