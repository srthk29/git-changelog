package github

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// CommandRunner defines the function signature for executing external commands.
// It allows injecting custom runners for testing without running actual git processes.
type CommandRunner func(ctx context.Context, dir string, name string, args ...string) ([]byte, error)

// Equivalent bash command:
// (cd "$dir" && "$name" "$args...")
//
// DefaultCommandRunner executes commands via os/exec.
func DefaultCommandRunner(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, fmt.Errorf("%w: %s", err, string(exitErr.Stderr))
		}
		return nil, err
	}
	return out, nil
}

// ValidateGitDir verifies that dir exists, is a directory, and contains a .git entry.
// It expands '~' and resolves relative paths to a clean absolute path.
func ValidateGitDir(dir string) (string, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return "", errors.New("directory path cannot be empty")
	}

	if strings.HasPrefix(trimmed, "~") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("failed to resolve home directory: %w", err)
		}
		trimmed = filepath.Join(home, strings.TrimPrefix(trimmed, "~"))
	}

	absDir, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("failed to resolve absolute path for %s: %w", dir, err)
	}

	info, err := os.Stat(absDir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("directory does not exist: %s", absDir)
		}
		return "", fmt.Errorf("failed to access directory: %w", err)
	}

	if !info.IsDir() {
		return "", fmt.Errorf("path is not a directory: %s", absDir)
	}

	gitPath := filepath.Join(absDir, ".git")
	if _, err := os.Stat(gitPath); err != nil {
		return "", fmt.Errorf("not a git repository (missing .git directory): %s", absDir)
	}

	return absDir, nil
}

// LocalGitRepository interacts with a local git repository on disk using the git CLI.
// It implements the Repository interface.
type LocalGitRepository struct {
	runner CommandRunner
}

// Compile-time check to verify LocalGitRepository implements Repository.
var _ Repository = (*LocalGitRepository)(nil)

// NewLocalRepository initializes and returns a LocalGitRepository with DefaultCommandRunner.
func NewLocalRepository() *LocalGitRepository {
	return &LocalGitRepository{
		runner: DefaultCommandRunner,
	}
}

// NewLocalRepositoryWithRunner initializes a LocalGitRepository with a custom CommandRunner.
func NewLocalRepositoryWithRunner(runner CommandRunner) *LocalGitRepository {
	if runner == nil {
		runner = DefaultCommandRunner
	}
	return &LocalGitRepository{
		runner: runner,
	}
}

// Equivalent bash command:
// git log --since="$since" --until="$until" --date=iso-strict --format="%x1e%H%x1f%an%x1f%aI%x1f%B" [branch]
//
// ListCommits retrieves commit items for a local repository and branch within the specified time window.
func (r *LocalGitRepository) ListCommits(ctx context.Context, repo string, branch string, since, until time.Time) ([]CommitItem, error) {
	cleanDir, err := ValidateGitDir(repo)
	if err != nil {
		return nil, err
	}

	// Use ASCII record separator \x1e and unit separator \x1f for robust parsing
	format := "%x1e%H%x1f%an%x1f%aI%x1f%B"
	args := []string{
		"log",
		fmt.Sprintf("--since=%s", since.UTC().Format(time.RFC3339)),
		fmt.Sprintf("--until=%s", until.UTC().Format(time.RFC3339)),
		"--date=iso-strict",
		fmt.Sprintf("--format=%s", format),
	}
	if strings.TrimSpace(branch) != "" {
		args = append(args, strings.TrimSpace(branch))
	}

	out, err := r.runner(ctx, cleanDir, "git", args...)
	if err != nil {
		return nil, fmt.Errorf("git log failed in %s: %w", cleanDir, err)
	}

	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}

	records := strings.Split(string(out), "\x1e")
	var items []CommitItem

	for _, rec := range records {
		rec = strings.TrimSpace(rec)
		if rec == "" {
			continue
		}

		parts := strings.Split(rec, "\x1f")
		if len(parts) < 4 {
			continue
		}

		sha := strings.TrimSpace(parts[0])
		authorName := strings.TrimSpace(parts[1])
		dateStr := strings.TrimSpace(parts[2])
		message := strings.TrimSpace(parts[3])

		parsedDate, _ := time.Parse(time.RFC3339, dateStr)

		items = append(items, CommitItem{
			SHA: sha,
			Author: CommitAuthor{
				Name: authorName,
				Date: parsedDate,
			},
			Message: message,
		})
	}

	return items, nil
}

// Equivalent bash commands executed:
// 1. Metadata: git log -n 1 --format="%H%x1f%an%x1f%aI%x1f%B" <sha>
// 2. Status:   git diff-tree --root --no-commit-id --name-status -r <sha>
// 3. Numstat:  git diff-tree --root --no-commit-id --numstat -r <sha>
// 4. Patch:    git show --format= -p <sha> -- <filename>
//
// GetCommit retrieves detailed commit information, including changed files and diff patches from the local git repo.
func (r *LocalGitRepository) GetCommit(ctx context.Context, repo string, sha string) (*CommitDetail, error) {
	cleanDir, err := ValidateGitDir(repo)
	if err != nil {
		return nil, err
	}

	// 1. Fetch commit metadata (SHA, author, date, message)
	metaFormat := "%H%x1f%an%x1f%aI%x1f%B"
	metaOut, err := r.runner(ctx, cleanDir, "git", "log", "-n", "1", fmt.Sprintf("--format=%s", metaFormat), sha)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch commit metadata for %s: %w", sha, err)
	}

	parts := strings.Split(string(metaOut), "\x1f")
	if len(parts) < 4 {
		return nil, fmt.Errorf("malformed commit metadata output for %s", sha)
	}

	commitSHA := strings.TrimSpace(parts[0])
	authorName := strings.TrimSpace(parts[1])
	dateStr := strings.TrimSpace(parts[2])
	message := strings.TrimSpace(parts[3])
	parsedDate, _ := time.Parse(time.RFC3339, dateStr)

	detail := &CommitDetail{
		SHA: commitSHA,
		Author: CommitAuthor{
			Name: authorName,
			Date: parsedDate,
		},
		Message: message,
	}

	// 2. Fetch changed file statuses via git diff-tree
	statusMap := make(map[string]string)
	statusOut, err := r.runner(ctx, cleanDir, "git", "diff-tree", "--root", "--no-commit-id", "--name-status", "-r", sha)
	if err == nil {
		scanner := bufio.NewScanner(bytes.NewReader(statusOut))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			tokens := strings.Split(line, "\t")
			if len(tokens) >= 2 {
				statusCode := tokens[0]
				filename := tokens[len(tokens)-1] // In case of renames, use the target filename
				statusMap[filename] = mapGitStatus(statusCode)
			}
		}
	}

	// 3. Fetch changed file stats (additions / deletions) via git diff-tree --numstat
	numstatOut, err := r.runner(ctx, cleanDir, "git", "diff-tree", "--root", "--no-commit-id", "--numstat", "-r", sha)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch numstat for %s: %w", sha, err)
	}

	scanner := bufio.NewScanner(bytes.NewReader(numstatOut))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		fields := strings.Split(line, "\t")
		if len(fields) < 3 {
			continue
		}

		adds, _ := strconv.Atoi(fields[0])
		dels, _ := strconv.Atoi(fields[1])
		rawFilename := fields[2]
		newFile, oldFile := ParseNumstatPath(rawFilename)

		status, ok := statusMap[newFile]
		if !ok {
			status = "modified"
		}

		// 4. Fetch diff patch for this file
		patch := "[no patch available - binary or unmodified]"
		if IsLockfile(newFile) {
			patch = "[lockfile changes collapsed - dependency checksums updated]"
		} else {
			patchOut, pErr := r.runner(ctx, cleanDir, "git", "show", "--format=", "-p", sha, "--", newFile)
			if (pErr != nil || len(patchOut) == 0) && newFile != oldFile {
				patchOut, pErr = r.runner(ctx, cleanDir, "git", "show", "--format=", "-p", sha, "--", oldFile)
			}
			if pErr == nil && len(patchOut) > 0 {
				patchStr := strings.TrimSpace(string(patchOut))
				if patchStr != "" {
					if len(patchStr) > 2000 {
						patch = patchStr[:2000] + "\n... [patch truncated]"
					} else {
						patch = patchStr
					}
				}
			}
		}

		detail.Files = append(detail.Files, FileChange{
			Filename:  newFile,
			Status:    status,
			Additions: adds,
			Deletions: dels,
			Patch:     patch,
		})
	}

	return detail, nil
}

// ParseNumstatPath parses a filename entry from 'git diff-tree --numstat'.
// If the file was renamed, git formats it as 'old => new' or 'prefix/{old => new}/suffix'.
// It returns the destination (new) path and the source (old) path. For non-renamed files,
// both returned values equal the raw path.
func ParseNumstatPath(rawPath string) (newPath, oldPath string) {
	trimmed := strings.TrimSpace(rawPath)
	if strings.HasPrefix(trimmed, "\"") && strings.HasSuffix(trimmed, "\"") {
		if unquoted, err := strconv.Unquote(trimmed); err == nil {
			trimmed = unquoted
		}
	}

	if !strings.Contains(trimmed, " => ") {
		return trimmed, trimmed
	}

	// Case 1: contains '{' and '}' e.g., 'dir/{old => new}/file.go' or '{old => new}/file.go'
	openIdx := strings.Index(trimmed, "{")
	closeIdx := strings.Index(trimmed, "}")
	if openIdx != -1 && closeIdx != -1 && openIdx < closeIdx {
		prefix := trimmed[:openIdx]
		suffix := trimmed[closeIdx+1:]
		inner := trimmed[openIdx+1 : closeIdx]
		arrowParts := strings.Split(inner, " => ")
		if len(arrowParts) == 2 {
			oldPart := strings.TrimSpace(arrowParts[0])
			newPart := strings.TrimSpace(arrowParts[1])
			oldPath = path.Clean(prefix + oldPart + suffix)
			newPath = path.Clean(prefix + newPart + suffix)
			return newPath, oldPath
		}
	}

	// Case 2: standard rename without braces e.g., 'old.go => new.go'
	arrowParts := strings.Split(trimmed, " => ")
	if len(arrowParts) == 2 {
		return strings.TrimSpace(arrowParts[1]), strings.TrimSpace(arrowParts[0])
	}

	return trimmed, trimmed
}

// GetCommitsWithChanges queries all commits for a given date and branch from the local git repo.
func (r *LocalGitRepository) GetCommitsWithChanges(ctx context.Context, repo string, branch string, date time.Time) ([]CommitDetail, error) {
	since := date.UTC()
	until := date.UTC().Add(24*time.Hour - time.Second)
	return r.GetCommitsWithChangesInRange(ctx, repo, branch, since, until)
}

// GetCommitsWithChangesInRange queries all commits for a time window and branch from the local git repo.
func (r *LocalGitRepository) GetCommitsWithChangesInRange(ctx context.Context, repo string, branch string, since, until time.Time) ([]CommitDetail, error) {
	commits, err := r.ListCommits(ctx, repo, branch, since, until)
	if err != nil {
		return nil, err
	}

	if len(commits) == 0 {
		return nil, nil
	}

	details := make([]CommitDetail, 0, len(commits))
	for _, c := range commits {
		detail, err := r.GetCommit(ctx, repo, c.SHA)
		if err != nil {
			return nil, err
		}
		details = append(details, *detail)
	}

	return details, nil
}

// mapGitStatus translates git status codes (M, A, D, R, etc.) to standard human-readable descriptions.
func mapGitStatus(code string) string {
	if len(code) == 0 {
		return "modified"
	}
	switch code[0] {
	case 'A':
		return "added"
	case 'D':
		return "removed"
	case 'M':
		return "modified"
	case 'R':
		return "renamed"
	case 'C':
		return "copied"
	default:
		return "modified"
	}
}
