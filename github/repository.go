package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Repository defines the contract for interacting with GitHub repositories.
// Decoupling GitHub HTTP operations behind this interface increases testability,
// maintainability, and readability by isolating API concerns from business logic.
type Repository interface {
	// ListCommits retrieves commits for a repository and branch within the specified date/time window.
	// If branch is empty, the repository's default branch is used.
	// It automatically traverses pagination via GitHub Link headers.
	ListCommits(ctx context.Context, repo string, branch string, since, until time.Time) ([]CommitItem, error)

	// GetCommit retrieves detailed commit information, including changed files and diff patches.
	GetCommit(ctx context.Context, repo string, sha string) (*CommitDetail, error)

	// GetCommitsWithChanges retrieves all commits along with their file changes for a specific date and branch.
	// If branch is empty, the repository's default branch is used.
	GetCommitsWithChanges(ctx context.Context, repo string, branch string, date time.Time) ([]CommitDetail, error)

	// GetCommitsWithChangesInRange retrieves all commits along with their file changes for a date range and branch.
	// If branch is empty, the repository's default branch is used.
	GetCommitsWithChangesInRange(ctx context.Context, repo string, branch string, since, until time.Time) ([]CommitDetail, error)
}

// HTTPRepository is the default implementation of Repository using the official GitHub REST API.
type HTTPRepository struct {
	client      HTTPClient
	baseURL     string
	apiVersion  string
	userAgent   string
	token       string
	workerCount int
	cache       *FileAuditStore
}

// Compile-time check to verify HTTPRepository implements Repository.
var _ Repository = (*HTTPRepository)(nil)

// NewRepository initializes and returns a Repository interface backed by HTTPRepository.
func NewRepository(opts ...Option) Repository {
	return NewHTTPRepository(opts...)
}

// NewHTTPRepository initializes and returns a concrete *HTTPRepository.
func NewHTTPRepository(opts ...Option) *HTTPRepository {
	repo := defaultRepository()
	for _, opt := range opts {
		opt(repo)
	}
	return repo
}

// SetCacheStore configures the FileAuditStore on the repository.
func (r *HTTPRepository) SetCacheStore(cache *FileAuditStore) {
	r.cache = cache
}

// CacheStore returns the repository's configured FileAuditStore.
func (r *HTTPRepository) CacheStore() *FileAuditStore {
	return r.cache
}

// ListCommits fetches all commits within the given time range, handling Link header pagination.
// If branch is specified, commits are listed starting from that branch or ref; otherwise the default branch is used.
func (r *HTTPRepository) ListCommits(ctx context.Context, repo string, branch string, since, until time.Time) ([]CommitItem, error) {
	params := url.Values{}
	if branch != "" {
		params.Set("sha", branch)
	}
	params.Set("since", since.UTC().Format(time.RFC3339))
	params.Set("until", until.UTC().Format(time.RFC3339))
	params.Set("per_page", "100")

	nextURL := fmt.Sprintf("%s/repos/%s/commits?%s", strings.TrimRight(r.baseURL, "/"), repo, params.Encode())
	var commits []CommitItem

	for nextURL != "" {
		start := time.Now()
		body, headers, err := r.get(ctx, nextURL)
		duration := time.Since(start)

		if r.cache != nil {
			statusCode := http.StatusOK
			if err != nil {
				statusCode = http.StatusInternalServerError
			}
			reqHeaders := map[string]string{
				"Accept":               "application/vnd.github+json",
				"X-GitHub-Api-Version": r.apiVersion,
			}
			if r.token != "" {
				reqHeaders["Authorization"] = "Bearer " + r.token
			}
			_ = r.cache.SaveQuery(
				"http",
				repo,
				fmt.Sprintf("/repos/%s/commits", repo),
				nextURL,
				reqHeaders,
				statusCode,
				SanitizeHTTPHeaders(headers),
				body,
				duration,
			)
		}

		if err != nil {
			return nil, err
		}

		var pageItems []rawCommitListItem
		if err := json.Unmarshal(body, &pageItems); err != nil {
			return nil, fmt.Errorf("failed to parse commits list: %w", err)
		}

		for _, item := range pageItems {
			ci := CommitItem{
				SHA:     item.SHA,
				Message: item.Commit.Message,
			}
			if item.Commit.Author != nil {
				ci.Author = CommitAuthor{
					Name: item.Commit.Author.Name,
					Date: item.Commit.Author.Date,
				}
			}
			commits = append(commits, ci)
		}

		nextURL = ParseNextPageURL(headers.Get("Link"))
	}

	return commits, nil
}

// GetCommit retrieves full details and file diffs for a given commit SHA.
func (r *HTTPRepository) GetCommit(ctx context.Context, repo string, sha string) (*CommitDetail, error) {
	cleanSHA := strings.TrimSpace(sha)
	if cleanSHA == "" {
		return nil, fmt.Errorf("commit SHA cannot be empty")
	}

	// Requirement 2: Only /commits/{sha} is checked for cache hits
	if r.cache != nil {
		cachedBody, hit, err := r.cache.GetCommitDetail(repo, cleanSHA)
		if hit && err == nil {
			var raw rawCommitDetail
			if err := json.Unmarshal(cachedBody, &raw); err == nil {
				return buildCommitDetail(raw), nil
			}
		}
	}

	detailURL := fmt.Sprintf("%s/repos/%s/commits/%s", strings.TrimRight(r.baseURL, "/"), repo, cleanSHA)
	start := time.Now()
	body, headers, err := r.get(ctx, detailURL)
	duration := time.Since(start)

	if r.cache != nil {
		statusCode := http.StatusOK
		if err != nil {
			statusCode = http.StatusInternalServerError
		}
		reqHeaders := map[string]string{
			"Accept":               "application/vnd.github+json",
			"X-GitHub-Api-Version": r.apiVersion,
		}
		if r.token != "" {
			reqHeaders["Authorization"] = "Bearer " + r.token
		}
		_ = r.cache.SaveCommitDetail(
			"http",
			repo,
			cleanSHA,
			fmt.Sprintf("/repos/%s/commits/%s", repo, cleanSHA),
			detailURL,
			reqHeaders,
			statusCode,
			SanitizeHTTPHeaders(headers),
			body,
			duration,
		)
	}

	if err != nil {
		return nil, err
	}

	var raw rawCommitDetail
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("failed to parse commit detail for %s: %w", cleanSHA, err)
	}

	return buildCommitDetail(raw), nil
}

// GetCommitsWithChanges queries all commits for a given date and branch, and fetches individual file changes.
func (r *HTTPRepository) GetCommitsWithChanges(ctx context.Context, repo string, branch string, date time.Time) ([]CommitDetail, error) {
	since := date.UTC()
	until := date.UTC().Add(24*time.Hour - time.Second)

	return r.GetCommitsWithChangesInRange(ctx, repo, branch, since, until)
}

// GetCommitsWithChangesInRange queries all commits for a given time window (since to until) and branch,
// fetching individual file changes concurrently using a worker pool.
func (r *HTTPRepository) GetCommitsWithChangesInRange(ctx context.Context, repo string, branch string, since, until time.Time) ([]CommitDetail, error) {
	commits, err := r.ListCommits(ctx, repo, branch, since, until)
	if err != nil {
		return nil, err
	}

	if len(commits) == 0 {
		return nil, nil
	}

	workers := r.workerCount
	if workers <= 0 {
		workers = defaultWorkerCount
	}

	return fetchCommitsConcurrently(ctx, commits, workers, func(ctx context.Context, sha string) (*CommitDetail, error) {
		return r.GetCommit(ctx, repo, sha)
	})
}

// FetchCommitsWithChanges is an alias for GetCommitsWithChanges.
func (r *HTTPRepository) FetchCommitsWithChanges(ctx context.Context, repo string, branch string, date time.Time) ([]CommitDetail, error) {
	return r.GetCommitsWithChanges(ctx, repo, branch, date)
}

// FetchCommitsWithChangesInRange is an alias for GetCommitsWithChangesInRange.
func (r *HTTPRepository) FetchCommitsWithChangesInRange(ctx context.Context, repo string, branch string, since, until time.Time) ([]CommitDetail, error) {
	return r.GetCommitsWithChangesInRange(ctx, repo, branch, since, until)
}

// Get executes an authenticated HTTP GET request against the GitHub API.
func (r *HTTPRepository) Get(ctx context.Context, reqURL string) ([]byte, http.Header, error) {
	return r.get(ctx, reqURL)
}

func (r *HTTPRepository) get(ctx context.Context, reqURL string) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", r.apiVersion)

	ua := r.userAgent
	if ua == "" {
		ua = DefaultUserAgent
	}
	req.Header.Set("User-Agent", ua)

	if r.token != "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}

	resp, err := r.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.Header, fmt.Errorf("failed to read response body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
			rateLimitRemaining := resp.Header.Get("X-Ratelimit-Remaining")
			rateLimitReset := resp.Header.Get("X-Ratelimit-Reset")
			retryAfter := resp.Header.Get("Retry-After")
			var resetInfo string
			if rateLimitReset != "" {
				if resetEpoch, parseErr := strconv.ParseInt(rateLimitReset, 10, 64); parseErr == nil {
					resetTime := time.Unix(resetEpoch, 0).UTC().Format(time.RFC3339)
					resetInfo = fmt.Sprintf(" (rate limit resets at %s)", resetTime)
				}
			}
			if retryAfter != "" {
				resetInfo += fmt.Sprintf(" (retry after %s seconds)", retryAfter)
			}
			return nil, resp.Header, fmt.Errorf("GitHub API rate limit exceeded (%d): %s%s, remaining: %s",
				resp.StatusCode, string(body), resetInfo, rateLimitRemaining)
		}
		return nil, resp.Header, fmt.Errorf("GitHub API error (%d): %s", resp.StatusCode, string(body))
	}

	return body, resp.Header, nil
}

// ParseNextPageURL extracts the URL for rel="next" from the GitHub REST API Link header.
func ParseNextPageURL(linkHeader string) string {
	if linkHeader == "" {
		return ""
	}
	for _, part := range strings.Split(linkHeader, ",") {
		section := strings.Split(strings.TrimSpace(part), ";")
		if len(section) < 2 {
			continue
		}
		urlPart := strings.Trim(section[0], "<> ")
		for _, param := range section[1:] {
			param = strings.TrimSpace(param)
			if param == `rel="next"` {
				return urlPart
			}
		}
	}
	return ""
}

// FormatCommitsDigest formats a list of CommitDetail into a textual summary
// suitable for prompt engineering and LLM review.
// An optional repo argument ("owner/repo") can be passed to include GitHub commit URLs.
func FormatCommitsDigest(commits []CommitDetail, repo ...string) string {
	if len(commits) == 0 {
		return ""
	}

	var builder strings.Builder
	fmt.Fprintf(&builder, "Total Commits Found: %d\n\n", len(commits))

	repoName := ""
	if len(repo) > 0 && repo[0] != "" {
		repoName = strings.Trim(strings.TrimSpace(repo[0]), "/")
	}

	for i, detail := range commits {
		authorName := "Unknown Author"
		if detail.Author.Name != "" {
			authorName = detail.Author.Name
		}

		fmt.Fprintf(&builder, "--- Commit #%d (%s) by %s ---\n", i+1, detail.ShortSHA(), authorName)
		if repoName != "" {
			fmt.Fprintf(&builder, "Commit URL: https://github.com/%s/commit/%s\n", repoName, detail.SHA)
		}
		fmt.Fprintf(&builder, "Message: %s\nFiles Changed:\n", detail.Message)

		for _, f := range detail.Files {
			var patch string
			if IsLockfile(f.Filename) {
				patch = "[lockfile changes collapsed - dependency checksums updated]"
			} else if f.Patch == "" {
				patch = "[no patch available - binary or unmodified]"
			} else if len(f.Patch) > 2000 {
				patch = truncatePatch(f.Patch, 2000)
			} else {
				patch = f.Patch
			}
			fmt.Fprintf(&builder, "  * %s (%s: +%d / -%d)\n    Diff:\n%s\n",
				f.Filename, f.Status, f.Additions, f.Deletions, patch)
		}
		builder.WriteString("\n")
	}

	return builder.String()
}
