package github

import (
	"fmt"
	"strings"
	"time"
)

// CommitAuthor represents the author metadata for a git commit.
type CommitAuthor struct {
	Name string    `json:"name"`
	Date time.Time `json:"date"`
}

// FileChange represents the file-level changes within a commit.
type FileChange struct {
	Filename  string `json:"filename"`
	Status    string `json:"status"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Patch     string `json:"patch"`
}

// CommitItem represents summary commit information returned when listing commits.
type CommitItem struct {
	SHA     string       `json:"sha"`
	Author  CommitAuthor `json:"author"`
	Message string       `json:"message"`
}

// ShortSHA returns the first 7 characters of the commit SHA, or the full SHA if shorter.
func (c CommitItem) ShortSHA() string {
	if len(c.SHA) > 7 {
		return c.SHA[:7]
	}
	return c.SHA
}

// CommitURL returns the GitHub URL for this commit given a repository (owner/repo).
func (c CommitItem) CommitURL(repo string) string {
	cleanRepo := strings.Trim(strings.TrimSpace(repo), "/")
	return fmt.Sprintf("https://github.com/%s/commit/%s", cleanRepo, c.SHA)
}

// CommitDetail represents full commit information, including changed files and patches.
type CommitDetail struct {
	SHA     string       `json:"sha"`
	Author  CommitAuthor `json:"author"`
	Message string       `json:"message"`
	Files   []FileChange `json:"files"`
}

// ShortSHA returns the first 7 characters of the commit SHA, or the full SHA if shorter.
func (c CommitDetail) ShortSHA() string {
	if len(c.SHA) > 7 {
		return c.SHA[:7]
	}
	return c.SHA
}

// CommitURL returns the GitHub URL for this commit given a repository (owner/repo).
func (c CommitDetail) CommitURL(repo string) string {
	cleanRepo := strings.Trim(strings.TrimSpace(repo), "/")
	return fmt.Sprintf("https://github.com/%s/commit/%s", cleanRepo, c.SHA)
}

// rawCommitListItem represents the JSON structure returned by GET /repos/{owner}/{repo}/commits
type rawCommitListItem struct {
	SHA    string `json:"sha"`
	Commit struct {
		Author *struct {
			Name string    `json:"name"`
			Date time.Time `json:"date"`
		} `json:"author"`
		Message string `json:"message"`
	} `json:"commit"`
}

// rawCommitDetail represents the JSON structure returned by GET /repos/{owner}/{repo}/commits/{sha}
type rawCommitDetail struct {
	SHA    string `json:"sha"`
	Commit struct {
		Message string `json:"message"`
		Author  *struct {
			Name string    `json:"name"`
			Date time.Time `json:"date"`
		} `json:"author"`
	} `json:"commit"`
	Files []struct {
		Filename  string `json:"filename"`
		Status    string `json:"status"`
		Additions int    `json:"additions"`
		Deletions int    `json:"deletions"`
		Patch     string `json:"patch"`
	} `json:"files"`
}

// buildCommitDetail maps rawCommitDetail into a CommitDetail, collapsing lockfile diffs
// and truncating oversized patches.
func buildCommitDetail(raw rawCommitDetail) *CommitDetail {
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

	return detail
}

