package github

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseNextPageURL(t *testing.T) {
	tests := []struct {
		name       string
		linkHeader string
		expected   string
	}{
		{
			name:       "empty link header",
			linkHeader: "",
			expected:   "",
		},
		{
			name:       "single next link",
			linkHeader: `<https://api.github.com/repositories/123/commits?page=2>; rel="next"`,
			expected:   "https://api.github.com/repositories/123/commits?page=2",
		},
		{
			name: "multiple links including next",
			linkHeader: `<https://api.github.com/repositories/123/commits?page=1>; rel="prev", ` +
				`<https://api.github.com/repositories/123/commits?page=3>; rel="next", ` +
				`<https://api.github.com/repositories/123/commits?page=10>; rel="last"`,
			expected: "https://api.github.com/repositories/123/commits?page=3",
		},
		{
			name: "last page with no next link",
			linkHeader: `<https://api.github.com/repositories/123/commits?page=9>; rel="prev", ` +
				`<https://api.github.com/repositories/123/commits?page=10>; rel="last"`,
			expected: "",
		},
		{
			name:       "malformed link part",
			linkHeader: `broken link without semicolons`,
			expected:   "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			actual := ParseNextPageURL(tc.linkHeader)
			if actual != tc.expected {
				t.Errorf("expected %q, got %q", tc.expected, actual)
			}
		})
	}
}

func TestHTTPRepository_Headers(t *testing.T) {
	var receivedAccept, receivedVersion, receivedUA, receivedAuth string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAccept = r.Header.Get("Accept")
		receivedVersion = r.Header.Get("X-GitHub-Api-Version")
		receivedUA = r.Header.Get("User-Agent")
		receivedAuth = r.Header.Get("Authorization")

		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ok"}`))
	}))
	defer ts.Close()

	repo := NewHTTPRepository(
		WithBaseURL(ts.URL),
		WithToken("ghp_testtoken123"),
		WithUserAgent("TestUserAgent/1.0"),
		WithAPIVersion("2026-03-10"),
		WithHTTPClient(ts.Client()),
	)

	ctx := context.Background()
	body, headers, err := repo.Get(ctx, ts.URL+"/test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if headers == nil {
		t.Fatalf("expected non-nil headers")
	}
	if string(body) != `{"status":"ok"}` {
		t.Errorf("unexpected body: %s", string(body))
	}

	if receivedAccept != "application/vnd.github+json" {
		t.Errorf("expected Accept application/vnd.github+json, got %q", receivedAccept)
	}
	if receivedVersion != "2026-03-10" {
		t.Errorf("expected X-GitHub-Api-Version 2026-03-10, got %q", receivedVersion)
	}
	if receivedUA != "TestUserAgent/1.0" {
		t.Errorf("expected User-Agent TestUserAgent/1.0, got %q", receivedUA)
	}
	if receivedAuth != "Bearer ghp_testtoken123" {
		t.Errorf("expected Authorization Bearer ghp_testtoken123, got %q", receivedAuth)
	}
}

func TestHTTPRepository_RateLimitError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Ratelimit-Remaining", "0")
		w.Header().Set("X-Ratelimit-Reset", fmt.Sprintf("%d", time.Now().Add(10*time.Minute).Unix()))
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"message":"API rate limit exceeded"}`))
	}))
	defer ts.Close()

	repo := NewHTTPRepository(
		WithBaseURL(ts.URL),
		WithHTTPClient(ts.Client()),
	)

	ctx := context.Background()
	_, _, err := repo.Get(ctx, ts.URL+"/rate-limit-test")
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	errMsg := err.Error()
	if !strings.Contains(errMsg, "GitHub API rate limit exceeded (429)") {
		t.Errorf("expected rate limit error message, got: %s", errMsg)
	}
	if !strings.Contains(errMsg, "retry after 60 seconds") {
		t.Errorf("expected retry-after in error message, got: %s", errMsg)
	}
}

func TestHTTPRepository_ListCommits_Pagination(t *testing.T) {
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.RawQuery, "page=2") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`[
				{
					"sha": "sha-page2",
					"commit": {
						"author": null,
						"message": "Commit on page 2"
					}
				}
			]`))
			return
		}

		// Page 1
		w.Header().Set("Link", fmt.Sprintf(`<%s/repos/test/repo/commits?page=2>; rel="next"`, ts.URL))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`[
			{
				"sha": "sha-page1",
				"commit": {
					"author": {
						"name": "Alice",
						"date": "2026-03-10T12:00:00Z"
					},
					"message": "Commit on page 1"
				}
			}
		]`))
	}))
	defer ts.Close()

	repo := NewHTTPRepository(
		WithBaseURL(ts.URL),
		WithHTTPClient(ts.Client()),
	)

	commits, err := repo.ListCommits(context.Background(), "test/repo", "", time.Now().Add(-24*time.Hour), time.Now())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(commits) != 2 {
		t.Fatalf("expected 2 commits across pages, got %d", len(commits))
	}
	if commits[0].SHA != "sha-page1" || commits[0].Author.Name != "Alice" {
		t.Errorf("unexpected first commit: %+v", commits[0])
	}
	if commits[1].SHA != "sha-page2" || commits[1].Author.Name != "" {
		t.Errorf("unexpected second commit (expected null author handling): %+v", commits[1])
	}
}

func TestHTTPRepository_GetCommit(t *testing.T) {
	largePatch := strings.Repeat("A", 2500)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(fmt.Sprintf(`{
			"sha": "1234567890abcdef",
			"commit": {
				"author": { "name": "Bob", "date": "2026-03-10T10:00:00Z" },
				"message": "Add feature"
			},
			"files": [
				{
					"filename": "bigfile.go",
					"status": "modified",
					"additions": 100,
					"deletions": 5,
					"patch": "%s"
				},
				{
					"filename": "binary.png",
					"status": "added",
					"additions": 0,
					"deletions": 0,
					"patch": ""
				}
			]
		}`, largePatch)))
	}))
	defer ts.Close()

	repo := NewHTTPRepository(
		WithBaseURL(ts.URL),
		WithHTTPClient(ts.Client()),
	)

	detail, err := repo.GetCommit(context.Background(), "owner/repo", "1234567890abcdef")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if detail.SHA != "1234567890abcdef" {
		t.Errorf("expected SHA 1234567890abcdef, got %s", detail.SHA)
	}
	if detail.ShortSHA() != "1234567" {
		t.Errorf("expected ShortSHA 1234567, got %s", detail.ShortSHA())
	}
	if detail.Author.Name != "Bob" {
		t.Errorf("expected author Bob, got %s", detail.Author.Name)
	}
	if len(detail.Files) != 2 {
		t.Fatalf("expected 2 files, got %d", len(detail.Files))
	}
	if !strings.HasSuffix(detail.Files[0].Patch, "... [patch truncated]") {
		t.Errorf("expected large patch to be truncated, got length: %d", len(detail.Files[0].Patch))
	}
	if detail.Files[1].Patch != "[no patch available - binary or unmodified]" {
		t.Errorf("expected empty patch fallback, got: %s", detail.Files[1].Patch)
	}
}

func TestHTTPRepository_GetCommitsWithChanges(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)

		if strings.Contains(r.URL.Path, "/commits/c1") {
			w.Write([]byte(`{
				"sha": "c1",
				"commit": { "author": { "name": "Dev 1" }, "message": "feat: init" },
				"files": [ { "filename": "main.go", "status": "added", "additions": 10, "deletions": 0, "patch": "+package main" } ]
			}`))
			return
		}

		// List commits endpoint
		w.Write([]byte(`[
			{
				"sha": "c1",
				"commit": { "author": { "name": "Dev 1" }, "message": "feat: init" }
			}
		]`))
	}))
	defer ts.Close()

	repo := NewHTTPRepository(
		WithBaseURL(ts.URL),
		WithHTTPClient(ts.Client()),
	)

	targetDate, _ := time.Parse("2006-01-02", "2026-03-10")
	details, err := repo.GetCommitsWithChanges(context.Background(), "owner/repo", "", targetDate)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(details) != 1 {
		t.Fatalf("expected 1 commit detail, got %d", len(details))
	}
	if details[0].SHA != "c1" {
		t.Errorf("expected SHA c1, got %s", details[0].SHA)
	}
	if len(details[0].Files) != 1 || details[0].Files[0].Filename != "main.go" {
		t.Errorf("expected 1 file (main.go), got %+v", details[0].Files)
	}
}

func TestHTTPRepository_ListCommits_Branch(t *testing.T) {
	var capturedSHA string
	var hasSHA bool

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hasSHA = r.URL.Query().Has("sha")
		capturedSHA = r.URL.Query().Get("sha")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`[]`))
	}))
	defer ts.Close()

	repo := NewHTTPRepository(
		WithBaseURL(ts.URL),
		WithHTTPClient(ts.Client()),
	)

	ctx := context.Background()
	since := time.Now().Add(-24 * time.Hour)
	until := time.Now()

	// Case 1: Branch is specified
	_, err := repo.ListCommits(ctx, "owner/repo", "feature-branch", since, until)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !hasSHA {
		t.Errorf("expected 'sha' query parameter to be present")
	}
	if capturedSHA != "feature-branch" {
		t.Errorf("expected sha 'feature-branch', got %q", capturedSHA)
	}

	// Case 2: Branch is empty (default branch)
	_, err = repo.ListCommits(ctx, "owner/repo", "", since, until)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if hasSHA {
		t.Errorf("expected 'sha' query parameter to be absent when branch is empty, got %q", capturedSHA)
	}
}

func TestHTTPRepository_GetCommitsWithChanges_Branch(t *testing.T) {
	var capturedBranchQuery string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)

		if strings.Contains(r.URL.Path, "/commits/branch-sha-1") {
			w.Write([]byte(`{
				"sha": "branch-sha-1",
				"commit": { "author": { "name": "Dev Branch" }, "message": "feat: branch commit" },
				"files": [ { "filename": "feature.go", "status": "added", "additions": 5, "deletions": 0, "patch": "+package feature" } ]
			}`))
			return
		}

		capturedBranchQuery = r.URL.Query().Get("sha")
		w.Write([]byte(`[
			{
				"sha": "branch-sha-1",
				"commit": { "author": { "name": "Dev Branch" }, "message": "feat: branch commit" }
			}
		]`))
	}))
	defer ts.Close()

	repo := NewHTTPRepository(
		WithBaseURL(ts.URL),
		WithHTTPClient(ts.Client()),
	)

	targetDate, _ := time.Parse("2006-01-02", "2026-03-10")
	details, err := repo.GetCommitsWithChanges(context.Background(), "owner/repo", "v1.0-release", targetDate)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if capturedBranchQuery != "v1.0-release" {
		t.Errorf("expected sha query param to be 'v1.0-release', got %q", capturedBranchQuery)
	}
	if len(details) != 1 {
		t.Fatalf("expected 1 commit detail, got %d", len(details))
	}
	if details[0].SHA != "branch-sha-1" {
		t.Errorf("expected SHA 'branch-sha-1', got %s", details[0].SHA)
	}
}

func TestHTTPRepository_GetCommitsWithChangesInRange(t *testing.T) {
	var capturedSince, capturedUntil string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)

		if strings.Contains(r.URL.Path, "/commits/sha-range-1") {
			w.Write([]byte(`{
				"sha": "sha-range-1",
				"commit": { "author": { "name": "Dev 1" }, "message": "feat: first" },
				"files": [ { "filename": "file1.go", "status": "added", "additions": 5, "deletions": 0, "patch": "+package f1" } ]
			}`))
			return
		}
		if strings.Contains(r.URL.Path, "/commits/sha-range-2") {
			w.Write([]byte(`{
				"sha": "sha-range-2",
				"commit": { "author": { "name": "Dev 2" }, "message": "feat: second" },
				"files": [ { "filename": "file2.go", "status": "modified", "additions": 2, "deletions": 1, "patch": "@@ -1 +1 @@" } ]
			}`))
			return
		}

		capturedSince = r.URL.Query().Get("since")
		capturedUntil = r.URL.Query().Get("until")
		w.Write([]byte(`[
			{ "sha": "sha-range-1", "commit": { "author": { "name": "Dev 1" }, "message": "feat: first" } },
			{ "sha": "sha-range-2", "commit": { "author": { "name": "Dev 2" }, "message": "feat: second" } }
		]`))
	}))
	defer ts.Close()

	repo := NewHTTPRepository(
		WithBaseURL(ts.URL),
		WithHTTPClient(ts.Client()),
	)

	startDate, _ := time.Parse("2006-01-02", "2026-03-01")
	endDate, _ := time.Parse("2006-01-02", "2026-03-05")
	since := startDate.UTC()
	until := endDate.UTC().Add(24*time.Hour - time.Second)

	details, err := repo.GetCommitsWithChangesInRange(context.Background(), "owner/repo", "", since, until)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if capturedSince != "2026-03-01T00:00:00Z" {
		t.Errorf("expected since to be 2026-03-01T00:00:00Z, got %q", capturedSince)
	}
	if capturedUntil != "2026-03-05T23:59:59Z" {
		t.Errorf("expected until to be 2026-03-05T23:59:59Z, got %q", capturedUntil)
	}
	if len(details) != 2 {
		t.Fatalf("expected 2 commit details, got %d", len(details))
	}
	if details[0].SHA != "sha-range-1" || details[1].SHA != "sha-range-2" {
		t.Errorf("unexpected commits: %+v", details)
	}
}

func TestHTTPRepository_GetCommitsWithChangesInRange_Branch(t *testing.T) {
	var capturedBranch, capturedSince, capturedUntil string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)

		if strings.Contains(r.URL.Path, "/commits/branch-sha-range") {
			w.Write([]byte(`{
				"sha": "branch-sha-range",
				"commit": { "author": { "name": "Dev Branch" }, "message": "feat: branch range" },
				"files": [ { "filename": "range.go", "status": "added", "additions": 10, "deletions": 0, "patch": "+package r" } ]
			}`))
			return
		}

		capturedBranch = r.URL.Query().Get("sha")
		capturedSince = r.URL.Query().Get("since")
		capturedUntil = r.URL.Query().Get("until")
		w.Write([]byte(`[
			{ "sha": "branch-sha-range", "commit": { "author": { "name": "Dev Branch" }, "message": "feat: branch range" } }
		]`))
	}))
	defer ts.Close()

	repo := NewHTTPRepository(
		WithBaseURL(ts.URL),
		WithHTTPClient(ts.Client()),
	)

	startDate, _ := time.Parse("2006-01-02", "2026-03-10")
	endDate, _ := time.Parse("2006-01-02", "2026-03-12")
	since := startDate.UTC()
	until := endDate.UTC().Add(24*time.Hour - time.Second)

	details, err := repo.GetCommitsWithChangesInRange(context.Background(), "owner/repo", "release-v2", since, until)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if capturedBranch != "release-v2" {
		t.Errorf("expected sha to be release-v2, got %q", capturedBranch)
	}
	if capturedSince != "2026-03-10T00:00:00Z" {
		t.Errorf("expected since to be 2026-03-10T00:00:00Z, got %q", capturedSince)
	}
	if capturedUntil != "2026-03-12T23:59:59Z" {
		t.Errorf("expected until to be 2026-03-12T23:59:59Z, got %q", capturedUntil)
	}
	if len(details) != 1 || details[0].SHA != "branch-sha-range" {
		t.Fatalf("expected commit branch-sha-range, got %+v", details)
	}
}

func TestFormatCommitsDigest(t *testing.T) {
	t.Run("empty list", func(t *testing.T) {
		digest := FormatCommitsDigest(nil)
		if digest != "" {
			t.Errorf("expected empty string for nil commits, got %q", digest)
		}
	})

	t.Run("formatted output with commits", func(t *testing.T) {
		commits := []CommitDetail{
			{
				SHA:     "abcdef123456",
				Author:  CommitAuthor{Name: "Alice"},
				Message: "First commit",
				Files: []FileChange{
					{
						Filename:  "pkg/app.go",
						Status:    "modified",
						Additions: 5,
						Deletions: 2,
						Patch:     "@@ -1,2 +1,5 @@",
					},
				},
			},
			{
				SHA:     "1234",
				Author:  CommitAuthor{Name: ""}, // Unknown Author fallback
				Message: "Short SHA commit",
				Files: []FileChange{
					{
						Filename:  "doc.md",
						Status:    "added",
						Additions: 10,
						Deletions: 0,
						Patch:     "",
					},
				},
			},
		}

		digest := FormatCommitsDigest(commits)
		if !strings.Contains(digest, "Total Commits Found: 2") {
			t.Errorf("expected total commits count in digest, got:\n%s", digest)
		}
		if !strings.Contains(digest, "--- Commit #1 (abcdef1) by Alice ---") {
			t.Errorf("expected short SHA and author in commit 1, got:\n%s", digest)
		}
		if !strings.Contains(digest, "--- Commit #2 (1234) by Unknown Author ---") {
			t.Errorf("expected fallback author in commit 2, got:\n%s", digest)
		}
		if !strings.Contains(digest, "[no patch available - binary or unmodified]") {
			t.Errorf("expected no patch available fallback, got:\n%s", digest)
		}
	})

	t.Run("formatted output with repo provided", func(t *testing.T) {
		commits := []CommitDetail{
			{
				SHA:     "1d3ae6f7a8b9",
				Author:  CommitAuthor{Name: "Alice"},
				Message: "Feature commit",
			},
		}

		digest := FormatCommitsDigest(commits, "srthk29/RSSGenkitWorkflow")
		expectedURL := "Commit URL: https://github.com/srthk29/RSSGenkitWorkflow/commit/1d3ae6f7a8b9"
		if !strings.Contains(digest, expectedURL) {
			t.Errorf("expected digest to contain %q, got:\n%s", expectedURL, digest)
		}
	})

	t.Run("collapses lockfile diffs in digest", func(t *testing.T) {
		commits := []CommitDetail{
			{
				SHA:     "lockfile123",
				Author:  CommitAuthor{Name: "Alice"},
				Message: "Update dependencies",
				Files: []FileChange{
					{
						Filename:  "go.sum",
						Status:    "modified",
						Additions: 120,
						Deletions: 45,
						Patch:     "github.com/foo/bar v1.0.0 h1:abc... long checksum\n",
					},
					{
						Filename:  "frontend/package-lock.json",
						Status:    "modified",
						Additions: 300,
						Deletions: 150,
						Patch:     "\"integrity\": \"sha512-longhash\"\n",
					},
					{
						Filename:  "main.go",
						Status:    "modified",
						Additions: 2,
						Deletions: 1,
						Patch:     "+import \"github.com/foo/bar\"\n",
					},
				},
			},
		}

		digest := FormatCommitsDigest(commits)
		collapsedNotice := "[lockfile changes collapsed - dependency checksums updated]"
		if !strings.Contains(digest, "go.sum (modified: +120 / -45)") {
			t.Errorf("expected go.sum header in digest, got:\n%s", digest)
		}
		if !strings.Contains(digest, "frontend/package-lock.json (modified: +300 / -150)") {
			t.Errorf("expected package-lock.json header in digest, got:\n%s", digest)
		}
		if strings.Count(digest, collapsedNotice) != 2 {
			t.Errorf("expected 2 collapsed lockfile notices, got:\n%s", digest)
		}
		if !strings.Contains(digest, "+import \"github.com/foo/bar\"") {
			t.Errorf("expected non-lockfile patch to remain intact, got:\n%s", digest)
		}
	})
}

func TestHTTPRepository_CacheAndAudit(t *testing.T) {
	var commitCallCount int
	var listCallCount int

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/commits/sha123") {
			commitCallCount++
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"sha":"sha123","commit":{"message":"cached commit test","author":{"name":"Tester","date":"2026-10-20T12:00:00Z"}},"files":[{"filename":"main.go","status":"modified","additions":1,"deletions":0,"patch":"+hello"}]}`))
			return
		}
		if strings.Contains(r.URL.Path, "/commits") {
			listCallCount++
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`[{"sha":"sha123","commit":{"message":"cached commit test"}}]`))
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()

	cacheDir := t.TempDir()
	store := NewFileAuditStore(cacheDir, false)
	repo := NewHTTPRepository(
		WithBaseURL(ts.URL),
		WithHTTPClient(ts.Client()),
		WithCacheStore(store),
	)

	ctx := context.Background()

	// 1. First GetCommit -> HTTP miss, persists to cache
	detail1, err := repo.GetCommit(ctx, "testowner/testrepo", "sha123")
	if err != nil {
		t.Fatalf("first GetCommit error: %v", err)
	}
	if detail1.SHA != "sha123" {
		t.Errorf("expected sha123, got %s", detail1.SHA)
	}
	if commitCallCount != 1 {
		t.Fatalf("expected 1 HTTP call, got %d", commitCallCount)
	}

	// 2. Second GetCommit -> Cache hit, HTTP NOT called
	detail2, err := repo.GetCommit(ctx, "testowner/testrepo", "sha123")
	if err != nil {
		t.Fatalf("second GetCommit error: %v", err)
	}
	if detail2.SHA != "sha123" {
		t.Errorf("expected sha123, got %s", detail2.SHA)
	}
	if commitCallCount != 1 {
		t.Fatalf("expected commitCallCount to remain 1 on cache hit, got %d", commitCallCount)
	}

	// 3. ListCommits calls should always query live (selective caching requirement)
	since := time.Now().Add(-24 * time.Hour)
	until := time.Now()
	_, err = repo.ListCommits(ctx, "testowner/testrepo", "", since, until)
	if err != nil {
		t.Fatalf("first ListCommits error: %v", err)
	}
	if listCallCount != 1 {
		t.Errorf("expected listCallCount=1, got %d", listCallCount)
	}

	_, err = repo.ListCommits(ctx, "testowner/testrepo", "", since, until)
	if err != nil {
		t.Fatalf("second ListCommits error: %v", err)
	}
	if listCallCount != 2 {
		t.Errorf("expected listCallCount=2 (live query without cache check), got %d", listCallCount)
	}

	// 4. Verify query audit files were saved on disk
	queriesDir := filepath.Join(cacheDir, "testowner", "testrepo", "queries")
	entries, err := os.ReadDir(queriesDir)
	if err != nil || len(entries) != 2 {
		t.Errorf("expected 2 query audit files, got %d (err: %v)", len(entries), err)
	}
}

