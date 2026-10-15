package github

import (
	"strings"
	"testing"
)

func TestEnsureCommitLinks(t *testing.T) {
	commits := []CommitDetail{
		{
			SHA:     "1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567",
			Author:  CommitAuthor{Name: "Alice"},
			Message: "Refactor Genkit prompts",
		},
		{
			SHA:     "79c3a9501234567890abcdef1234567890abcdef",
			Author:  CommitAuthor{Name: "Bob"},
			Message: "Introduce API struct",
		},
	}
	repo := "srthk29/RSSGenkitWorkflow"

	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "empty summary",
			input:    "",
			expected: "",
		},
		{
			name:     "backticked short SHA",
			input:    "Commit: `1d3ae6f` was merged.",
			expected: "Commit: [`1d3ae6f`](https://github.com/srthk29/RSSGenkitWorkflow/commit/1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567) was merged.",
		},
		{
			name:     "bare short SHA with word boundary",
			input:    "Commit 1d3ae6f was merged.",
			expected: "Commit [`1d3ae6f`](https://github.com/srthk29/RSSGenkitWorkflow/commit/1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567) was merged.",
		},
		{
			name:     "full SHA in text",
			input:    "Full hash 1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567 resolved the issue.",
			expected: "Full hash [`1d3ae6f`](https://github.com/srthk29/RSSGenkitWorkflow/commit/1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567) resolved the issue.",
		},
		{
			name:     "already linked in markdown text link",
			input:    "See [1d3ae6f](https://github.com/srthk29/RSSGenkitWorkflow/commit/1d3ae6f) for details.",
			expected: "See [1d3ae6f](https://github.com/srthk29/RSSGenkitWorkflow/commit/1d3ae6f) for details.",
		},
		{
			name:     "already linked in markdown code link",
			input:    "See [`1d3ae6f`](https://github.com/srthk29/RSSGenkitWorkflow/commit/1d3ae6f) for details.",
			expected: "See [`1d3ae6f`](https://github.com/srthk29/RSSGenkitWorkflow/commit/1d3ae6f) for details.",
		},
		{
			name:     "SHA inside raw URL",
			input:    "Browse https://github.com/srthk29/RSSGenkitWorkflow/commit/1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567 directly.",
			expected: "Browse https://github.com/srthk29/RSSGenkitWorkflow/commit/1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567 directly.",
		},
		{
			name: "inside fenced code block",
			input: "Check code:\n```go\n// Commit 1d3ae6f was implemented\nfunc foo() {}\n```\nDone.",
			expected: "Check code:\n```go\n// Commit 1d3ae6f was implemented\nfunc foo() {}\n```\nDone.",
		},
		{
			name: "multiple commits in list and table",
			input: "* Commits: `1d3ae6f`, `79c3a95`\n| Hash | Summary |\n| `1d3ae6f` | Test |",
			expected: "* Commits: [`1d3ae6f`](https://github.com/srthk29/RSSGenkitWorkflow/commit/1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567), [`79c3a95`](https://github.com/srthk29/RSSGenkitWorkflow/commit/79c3a9501234567890abcdef1234567890abcdef)\n| Hash | Summary |\n| [`1d3ae6f`](https://github.com/srthk29/RSSGenkitWorkflow/commit/1d3ae6f7a8b9c0d1e2f3a4b5c6d7e8f901234567) | Test |",
		},
		{
			name:     "non-commit hex words left untouched",
			input:    "Variable deadbeef was modified in flow.go.",
			expected: "Variable deadbeef was modified in flow.go.",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			actual := EnsureCommitLinks(tc.input, repo, commits)
			if actual != tc.expected {
				t.Errorf("\nExpected:\n%s\n\nGot:\n%s", tc.expected, actual)
			}
		})
	}
}

func TestEnsureCommitLinks_EdgeCases(t *testing.T) {
	commits := []CommitDetail{
		{
			SHA: "abcdef123456",
		},
	}

	if res := EnsureCommitLinks("test `abcdef1`", "", commits); res != "test `abcdef1`" {
		t.Errorf("expected unchanged text when repo is empty, got %q", res)
	}

	if res := EnsureCommitLinks("test `abcdef1`", "owner/repo", nil); res != "test `abcdef1`" {
		t.Errorf("expected unchanged text when commits is nil, got %q", res)
	}

	// Slashes in repo
	res := EnsureCommitLinks("test `abcdef1`", "/owner/repo/", commits)
	if !strings.Contains(res, "https://github.com/owner/repo/commit/abcdef123456") {
		t.Errorf("expected properly trimmed repo in URL, got %q", res)
	}
}

func TestCommitURL(t *testing.T) {
	detail := CommitDetail{SHA: "1d3ae6f7a8b9"}
	expectedURL := "https://github.com/srthk29/RSSGenkitWorkflow/commit/1d3ae6f7a8b9"
	if url := detail.CommitURL("srthk29/RSSGenkitWorkflow"); url != expectedURL {
		t.Errorf("expected %q, got %q", expectedURL, url)
	}

	item := CommitItem{SHA: "1d3ae6f7a8b9"}
	if url := item.CommitURL("/srthk29/RSSGenkitWorkflow/"); url != expectedURL {
		t.Errorf("expected %q, got %q", expectedURL, url)
	}
}
