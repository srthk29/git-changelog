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
// It implements the Repository interface using authenticated 'gh api' calls.
type GHCLIRepository struct {
	runner      CommandRunner
	workerCount int
}

// Compile-time check to verify GHCLIRepository implements Repository.
var _ Repository = (*GHCLIRepository)(nil)

// NewGHCLIRepository initializes and returns a GHCLIRepository with DefaultCommandRunner.
func NewGHCLIRepository() *GHCLIRepository {
	return &GHCLIRepository{
		runner:      DefaultCommandRunner,
		workerCount: defaultWorkerCount,
	}
}

// NewGHCLIRepositoryWithRunner initializes a GHCLIRepository with a custom CommandRunner.
func NewGHCLIRepositoryWithRunner(runner CommandRunner) *GHCLIRepository {
	if runner == nil {
		runner = DefaultCommandRunner
	}
	return &GHCLIRepository{
		runner:      runner,
		workerCount: defaultWorkerCount,
	}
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

	out, err := r.runner(ctx, "", "gh", "api", "--paginate", endpoint)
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

	endpoint := fmt.Sprintf("repos/%s/commits/%s", cleanRepo, cleanSHA)

	out, err := r.runner(ctx, "", "gh", "api", endpoint)
	if err != nil {
		return nil, fmt.Errorf("gh api get commit %s failed: %w", cleanSHA, err)
	}

	var raw rawCommitDetail
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("failed to parse gh api commit detail for %s: %w", cleanSHA, err)
	}

	detail := &CommitDetail{
		SHA:     raw.SHA,
		Message: raw.Commit.Message,
	}
	if raw.Commit.Author != nil {
		detail.Author = CommitAuthor{
			Name: raw.Commit.Author.Name,
			Date: raw.Commit.Author.Date,
		}
	}

	for _, f := range raw.Files {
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

		detail.Files = append(detail.Files, FileChange{
			Filename:  f.Filename,
			Status:    f.Status,
			Additions: f.Additions,
			Deletions: f.Deletions,
			Patch:     patch,
		})
	}

	return detail, nil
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
