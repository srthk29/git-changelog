### Executive Summary

On 2026-08-10, work on the `feat-detailed-summary` branch focused on building out an end-to-end "Long Summary" and one-off processing pipeline for YouTube videos and audio files. Key developments included:

1. **YouTube Data API Integration**: Added YouTube v3 service initialization and snippet metadata extraction to ingest video metadata alongside transcripts.
2. **"Long Summary" Chunking & LLM Ingestion**: Sized a new chunking task (`Task.LongSummary`) for the `gemma-4-E4B-it` model (32,200 tokens chunk size with a 1,000 token overlap targeting a 32k context window), supplemented with Go-side API methods (`GetLongSummary`, `GetMergedLongSummary`).
3. **Pipeline Construction & DB Persistence**: Built and refined `RunOneOffTranscriptAndSummaryPipeline` to fetch YouTube metadata, download transcripts/subtitles (or fall back to Whisper), write feed items/articles/chunks into SQLite, and orchestrate summarization.
4. **Data Integrity & Python Script Fixes**: Resolved ambiguous column references in SQLite joins (`e.uuid`), applied `INSERT OR IGNORE` deduplication strategies, and simplified SQL chunk lookups to query directly by UUID.

---

### Detailed Thematic Breakdown

#### 1. YouTube Data API v3 Integration
* **Commits**: `1a99a91` (Commit #5), `1c0736c` (Commit #7)
* **Key Files Modified/Added**:
  * `internal/youtube/youtube.go` (Added)
  * `internal/config/config.go`
  * `internal/runner/runner.go`
  * `go.mod`
  * `README.md`
* **Architectural & Functional Impact**:
  * **Service Initialization**: Added `youtube.NewServiceWithAPIKey` utilizing Google’s API transport with `YOUTUBE_API_KEY` configured via environment variables and loaded into `config.Config`. The service is initialized during runner startup in `runner.go`.
  * **Metadata Extraction**: `youtube.VideoDetails` calls `Videos.List([]string{"snippet"}).Id(...)` to extract channel titles, video titles, and publication dates, mapping them cleanly to `models.FeedItem`.
  * **System Documentation**: `README.md` was updated detailing the complete pipeline architecture for YouTube/Audio content: subtitle extraction via `yt-dlp` vs. Whisper audio transcription fallback, token-budgeted chunking, map-reduce summarization, and table ingestion.

#### 2. "Long Summary" Tokenization & Summarizer API
* **Commits**: `00044ea` (Commit #11), `9e2c497` (Commit #10), `c428d7a` (Commit #9)
* **Key Files Modified**:
  * `scripts/python/chunks.py`
  * `scripts/python/main.py`
  * `internal/summary/summary.go`
  * `internal/request/request.go`
* **Architectural & Functional Impact**:
  * **Token Budgeting for Gemma 4**: Introduced `long_summary_text_splitter_g4` in `chunks.py` using Hugging Face tokenizers with `chunk_size=32200` and `chunk_overlap=1000`. This is explicitly tuned for the Gemma 4 32,768 context length, leaving ~500 tokens of headroom for system prompt overhead.
  * **CLI & Param Plumbing**: Expanded `request.FilterParams` to support `UUID string` and serialized `--uuid <val>` into the CLI arguments dispatched to Python processes.
  * **Go Interface Expansion**: Extended `summary.Summarizer` to include `GetLongSummary` and `GetMergedLongSummary`. Implemented on `GoogleGemmaIVSummarizer` using parameterized chat completion payloads targeting `gemma-4-E4B-it` (temp: 0.1, top_p: 1.0, max_tokens: 1024).

#### 3. One-Off Pipeline & Database Persistence
* **Commits**: `5952b3f` (Commit #8), `cf3e2f3` (Commit #6), `03e118f` (Commit #4), `b69d4d5` (Commit #1)
* **Key Files Modified/Added**:
  * `internal/pipelines/audio.go` (Added)
  * `internal/pipelines/oneoff.go` (Modified / Renamed)
  * `scripts/python/sqlite.py`
* **Architectural & Functional Impact**:
  * **Pipeline Orchestration**: `RunOneOffTranscriptAndSummaryPipeline` parses incoming YouTube URLs via `matcher.ExtractVideoID`, sets up UUIDs, retrieves subtitles (falling back to auto-generated subs or Whisper transcription if missing), executes the Python chunking script via IPC, loads the resulting chunks, and calls LLM summarization.
  * **Relational Persistence**: Added `insertFeedItem` and `insertArticle` to persist root video details to SQLite tables using `INSERT OR IGNORE ... ON CONFLICT (uuid) DO NOTHING RETURNING id`.
  * **Query Simplification**: In `internal/pipelines/oneoff.go`, `readerTranscriptChunks` eliminated dynamic where-clause assembly (`chunks.task = 'summary'`, `NOT EXISTS` subqueries against `summaries`) in favor of a fast, direct lookup on `WHERE uuid=?`, shifting deduplication and state filtering upstream.

#### 4. Python Subprocess Fixes & Schema/Join Alignment
* **Commits**: `03e118f` (Commit #4), `683756a` (Commit #3), `e4cc945` (Commit #2)
* **Key Files Modified**:
  * `scripts/python/sqlite.py`
* **Architectural & Functional Impact**:
  * **Enclosure / Article Schema Join**: Shifted `transcript_query` from selecting directly from `enclosures` to joining `articles AS a JOIN enclosures AS e ON e.uuid = a.uuid`. This allows chunks to carry accurate article metadata (`inserted_ts`, `link`, `item_published`, `title`) into the `chunks` table instead of hardcoded placeholder `-1` values.
  * **Ambiguity Bug Fix**: Corrected `WHERE uuid = ...` to `WHERE e.uuid = ...` to resolve ambiguous column syntax errors produced by the join.
  * **Idempotent Inserts**: Updated the chunk insertion statement to `INSERT OR IGNORE INTO chunks(...)` to prevent fatal unique constraint violations during re-runs.

---

### Commit Review Log

| Hash | Author | Summary | Primary Components |
| :--- | :--- | :--- | :--- |
| `00044ea` | Sarthak Kushwaha | Python \| LongSummary | `scripts/python/chunks.py`, `scripts/python/sqlite.py` |
| `9e2c497` | Sarthak Kushwaha | Summarizer \| LongSummary | `internal/summary/summary.go` |
| `c428d7a` | Sarthak Kushwaha | FilterParams \| UUID | `internal/request/request.go` |
| `5952b3f` | Sarthak Kushwaha | OneOff Request \| Testing | `internal/pipelines/audio.go` |
| `1c0736c` | Sarthak Kushwaha | README.md | `README.md` |
| `cf3e2f3` | Sarthak Kushwaha | Testing OneOff Pipelines | `internal/pipelines/oneoff.go`, `scripts/python/sqlite.py` |
| `1a99a91` | Sarthak Kushwaha | Youtube Service \| Videos Details | `internal/youtube/`, `internal/config/`, `runner/` |
| `03e118f` | Sarthak Kushwaha | feeditem and article insert \| python scripts changes | `internal/pipelines/oneoff.go`, `scripts/python/sqlite.py` |
| `683756a` | Sarthak Kushwaha | BUG FIX: uuid to e.uuid | `scripts/python/sqlite.py` |
| `e4cc945` | Sarthak Kushwaha | python: sql INSERT OR IGNORE | `scripts/python/sqlite.py` |
| `b69d4d5` | Sarthak Kushwaha | Pipeline \| ReadChunks Query Simplified | `internal/pipelines/oneoff.go` |

---

### Engineering Assessment & Recommendations

1. **Hardcoded Test Fixtures in Pipelines**: In `internal/pipelines/oneoff.go`, `URL := "https://www.youtube.com/watch?v=cRPz405LWgE"` was committed directly into the pipeline execution path. This must be replaced with the dynamically passed parameter before merging into main.
2. **Transaction Boundaries**: In `insertFeedItem` and `insertArticle`, inserts use raw `db.QueryContext` and scan the returned ID. If a video insertion fails halfway through (e.g., feed item succeeds, article fails), orphan records may occur. These operations should be wrapped inside a single database transaction (`sql.Tx`).
3. **SQL String Interpolation in Python Scripts**: `scripts/python/sqlite.py` still formats queries using f-strings (`WHERE e.uuid = '{args.uuid}'`). Even in internal CLI utilities, parameterized queries (`WHERE e.uuid = ?`) should be strictly enforced to prevent syntax breakage on unescaped characters or SQL injection vulnerabilities.