package github

import "time"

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
