package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

// GHCLIRepository interacts with GitHub repositories using the GitHub CLI (gh).
// GHCLIRepository interacts with GitHub repositories using the GitHub CLI (gh).
// It implements the Repository interface using authenticated 'gh api' calls.
type GHCLIRepository struct {
	runner      CommandRunner
	workerCount int
	cache       *FileAuditStore
}

// Compile-time check to verify GHCLIRepository implements Repository.
var _ Repository = (*GHCLIRepository)(nil)

// GHOption configures a GHCLIRepository.
type GHOption func(*GHCLIRepository)

// WithGHRunner configures a custom CommandRunner for GHCLIRepository.
func WithGHRunner(runner CommandRunner) GHOption {
	return func(r *GHCLIRepository) {
		if runner != nil {
			r.runner = runner
		}
	}
}

// WithGHCacheStore configures the audit and cache store for GHCLIRepository.
func WithGHCacheStore(cache *FileAuditStore) GHOption {
	return func(r *GHCLIRepository) {
		r.cache = cache
	}
}

// WithGHWorkerCount configures the concurrency worker limit for GHCLIRepository.
func WithGHWorkerCount(workers int) GHOption {
	return func(r *GHCLIRepository) {
		if workers > 0 {
			r.workerCount = workers
		}
	}
}

// NewGHCLIRepository initializes and returns a GHCLIRepository with DefaultCommandRunner.
func NewGHCLIRepository(opts ...GHOption) *GHCLIRepository {
	repo := &GHCLIRepository{
		runner:      DefaultCommandRunner,
		workerCount: defaultWorkerCount,
		cache:       NewFileAuditStore(DefaultCacheDir, false),
	}
	for _, opt := range opts {
		opt(repo)
	}
	return repo
}

// NewGHCLIRepositoryWithRunner initializes a GHCLIRepository with a custom CommandRunner.
func NewGHCLIRepositoryWithRunner(runner CommandRunner, opts ...GHOption) *GHCLIRepository {
	if runner == nil {
		runner = DefaultCommandRunner
	}
	repo := &GHCLIRepository{
		runner:      runner,
		workerCount: defaultWorkerCount,
		cache:       NewFileAuditStore(DefaultCacheDir, false),
	}
	for _, opt := range opts {
		opt(repo)
	}
	return repo
}

// SetCacheStore configures the FileAuditStore on an existing GHCLIRepository.
func (r *GHCLIRepository) SetCacheStore(cache *FileAuditStore) {
	r.cache = cache
}

// CacheStore returns the repository's configured FileAuditStore.
func (r *GHCLIRepository) CacheStore() *FileAuditStore {
	return r.cache
}

// SetWorkerCount configures the concurrency limit for parallel commit fetching.
func (r *GHCLIRepository) SetWorkerCount(workers int) {
	if workers > 0 {
		r.workerCount = workers
	}
}

// IsGHInstalled reports whether the gh CLI executable is available in PATH.
func IsGHInstalled() bool {
	_, err := exec.LookPath("gh")
	return err == nil
}

// Equivalent bash command:
// gh api --paginate "repos/{owner}/{repo}/commits?since={since}&until={until}&sha={branch}&per_page=100"
//
// ListCommits retrieves commit items for a repository and branch within the specified time window using gh api.
func (r *GHCLIRepository) ListCommits(ctx context.Context, repo string, branch string, since, until time.Time) ([]CommitItem, error) {
	cleanRepo := strings.Trim(strings.TrimSpace(repo), "/")
	if cleanRepo == "" || !strings.Contains(cleanRepo, "/") {
		return nil, fmt.Errorf("invalid repository format %q; must be 'owner/repo'", repo)
	}

	params := url.Values{}
	if strings.TrimSpace(branch) != "" {
		params.Set("sha", strings.TrimSpace(branch))
	}
	params.Set("since", since.UTC().Format(time.RFC3339))
	params.Set("until", until.UTC().Format(time.RFC3339))
	params.Set("per_page", "100")

	endpoint := fmt.Sprintf("repos/%s/commits?%s", cleanRepo, params.Encode())

	start := time.Now()
	out, err := r.runner(ctx, "", "gh", "api", "--paginate", endpoint)
	duration := time.Since(start)

	if r.cache != nil {
		statusCode := 200
		if err != nil {
			statusCode = 500
		}
		_ = r.cache.SaveQuery(
			"gh",
			cleanRepo,
			endpoint,
			"gh api --paginate "+endpoint,
			nil,
			statusCode,
			nil,
			out,
			duration,
		)
	}

	if err != nil {
		return nil, fmt.Errorf("gh api list commits failed: %w", err)
	}

	trimmed := bytes.TrimSpace(out)
	if len(trimmed) == 0 {
		return nil, nil
	}

	// gh api --paginate outputs multiple JSON arrays concatenated (one per page) or a single array
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var commits []CommitItem

	for dec.More() {
		var pageItems []rawCommitListItem
		if err := dec.Decode(&pageItems); err != nil {
			return nil, fmt.Errorf("failed to parse gh api commits list: %w", err)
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
	}

	return commits, nil
}

// Equivalent bash command:
// gh api "repos/{owner}/{repo}/commits/{sha}"
//
// GetCommit retrieves detailed commit information, including changed files and diff patches using gh api.
func (r *GHCLIRepository) GetCommit(ctx context.Context, repo string, sha string) (*CommitDetail, error) {
	cleanRepo := strings.Trim(strings.TrimSpace(repo), "/")
	if cleanRepo == "" || !strings.Contains(cleanRepo, "/") {
		return nil, fmt.Errorf("invalid repository format %q; must be 'owner/repo'", repo)
	}
	cleanSHA := strings.TrimSpace(sha)
	if cleanSHA == "" {
		return nil, fmt.Errorf("commit SHA cannot be empty")
	}

	// Requirement 2: Only /commits/{sha} is checked for cache hits
	if r.cache != nil {
		cachedBody, hit, err := r.cache.GetCommitDetail(cleanRepo, cleanSHA)
		if hit && err == nil {
			var raw rawCommitDetail
			if err := json.Unmarshal(cachedBody, &raw); err == nil {
				return buildCommitDetail(raw), nil
			}
		}
	}

	endpoint := fmt.Sprintf("repos/%s/commits/%s", cleanRepo, cleanSHA)

	start := time.Now()
	out, err := r.runner(ctx, "", "gh", "api", endpoint)
	duration := time.Since(start)

	if r.cache != nil {
		statusCode := 200
		if err != nil {
			statusCode = 500
		}
		_ = r.cache.SaveCommitDetail(
			"gh",
			cleanRepo,
			cleanSHA,
			endpoint,
			"gh api "+endpoint,
			nil,
			statusCode,
			nil,
			out,
			duration,
		)
	}

	if err != nil {
		return nil, fmt.Errorf("gh api get commit %s failed: %w", cleanSHA, err)
	}

	var raw rawCommitDetail
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("failed to parse gh api commit detail for %s: %w", cleanSHA, err)
	}

	return buildCommitDetail(raw), nil
}

// GetCommitsWithChanges queries all commits for a given date and branch using gh api.
func (r *GHCLIRepository) GetCommitsWithChanges(ctx context.Context, repo string, branch string, date time.Time) ([]CommitDetail, error) {
	since := date.UTC()
	until := date.UTC().Add(24*time.Hour - time.Second)
	return r.GetCommitsWithChangesInRange(ctx, repo, branch, since, until)
}

// GetCommitsWithChangesInRange queries all commits for a time window and branch using gh api,
// fetching individual commit changes concurrently using a worker pool.
func (r *GHCLIRepository) GetCommitsWithChangesInRange(ctx context.Context, repo string, branch string, since, until time.Time) ([]CommitDetail, error) {
	items, err := r.ListCommits(ctx, repo, branch, since, until)
	if err != nil {
		return nil, err
	}

	if len(items) == 0 {
		return nil, nil
	}

	workers := r.workerCount
	if workers <= 0 {
		workers = defaultWorkerCount
	}

	return fetchCommitsConcurrently(ctx, items, workers, func(ctx context.Context, sha string) (*CommitDetail, error) {
		detail, err := r.GetCommit(ctx, repo, sha)
		if err != nil {
			return nil, fmt.Errorf("failed to retrieve changes for commit %s: %w", sha, err)
		}
		return detail, nil
	})
}
