package github

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestSanitizeHeaders(t *testing.T) {
	headers := map[string]string{
		"Authorization":       "Bearer secret-gh-token-123",
		"Proxy-Authorization": "Basic dXNlcjpwYXNz",
		"X-Api-Key":           "super-secret-key",
		"Token":               "token-xyz",
		"Cookie":              "sessionid=abcd",
		"Content-Type":        "application/json",
		"Accept":              "application/vnd.github+json",
	}

	sanitized := SanitizeHeaders(headers)

	if sanitized["Authorization"] != "Bearer [REDACTED]" {
		t.Errorf("expected Bearer [REDACTED], got %q", sanitized["Authorization"])
	}
	if sanitized["Proxy-Authorization"] != "Basic [REDACTED]" {
		t.Errorf("expected Basic [REDACTED], got %q", sanitized["Proxy-Authorization"])
	}
	if sanitized["X-Api-Key"] != "[REDACTED]" {
		t.Errorf("expected [REDACTED], got %q", sanitized["X-Api-Key"])
	}
	if sanitized["Token"] != "[REDACTED]" {
		t.Errorf("expected [REDACTED], got %q", sanitized["Token"])
	}
	if sanitized["Cookie"] != "[REDACTED]" {
		t.Errorf("expected [REDACTED], got %q", sanitized["Cookie"])
	}
	if sanitized["Content-Type"] != "application/json" {
		t.Errorf("expected application/json preserved, got %q", sanitized["Content-Type"])
	}
	if sanitized["Accept"] != "application/vnd.github+json" {
		t.Errorf("expected accept preserved, got %q", sanitized["Accept"])
	}
}

func TestSanitizeHTTPHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("Authorization", "Bearer ghp_1234567890")
	h.Set("Accept", "application/json")

	sanitized := SanitizeHTTPHeaders(h)
	if sanitized["Authorization"] != "Bearer [REDACTED]" {
		t.Errorf("expected Bearer [REDACTED], got %q", sanitized["Authorization"])
	}
	if sanitized["Accept"] != "application/json" {
		t.Errorf("expected application/json, got %q", sanitized["Accept"])
	}
}

func TestSanitizeURL(t *testing.T) {
	raw := "https://api.github.com/repos/owner/repo/commits?access_token=secret123&page=1&per_page=100"
	sanitized := SanitizeURL(raw)

	if sanitized == raw {
		t.Errorf("expected URL to be sanitized, got %q", sanitized)
	}
	if !containsString(sanitized, "access_token=%5BREDACTED%5D") && !containsString(sanitized, "access_token=[REDACTED]") {
		t.Errorf("expected redacted access_token, got %q", sanitized)
	}
	if !containsString(sanitized, "page=1") {
		t.Errorf("expected page=1 preserved, got %q", sanitized)
	}
}

func containsString(s, substr string) bool {
	return filepath.Clean(s) != "" && len(s) >= len(substr) && (s == substr || len(substr) == 0 || (len(s) > 0 && stringContains(s, substr)))
}

func stringContains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestFileAuditStore_CommitCacheAndAudit(t *testing.T) {
	tmpDir := t.TempDir()
	store := NewFileAuditStore(tmpDir, false)

	repo := "srthk29/git-changelog"
	sha := "abcdef1234567890"

	// 1. Initial lookup -> Cache miss
	body, hit, err := store.GetCommitDetail(repo, sha)
	if err != nil {
		t.Fatalf("unexpected error on cache miss: %v", err)
	}
	if hit || body != nil {
		t.Fatalf("expected cache miss, got hit=%v body=%s", hit, string(body))
	}

	// 2. Save commit detail
	rawCommitJSON := []byte(`{"sha":"abcdef1234567890","commit":{"message":"Initial commit"}}`)
	reqHeaders := map[string]string{"Authorization": "Bearer secret-token"}
	respHeaders := map[string]string{"Content-Type": "application/json"}

	err = store.SaveCommitDetail(
		"http",
		repo,
		sha,
		"/repos/srthk29/git-changelog/commits/"+sha,
		"https://api.github.com/repos/srthk29/git-changelog/commits/"+sha,
		reqHeaders,
		http.StatusOK,
		respHeaders,
		rawCommitJSON,
		150*time.Millisecond,
	)
	if err != nil {
		t.Fatalf("failed to save commit detail: %v", err)
	}

	// Verify file was written on disk
	expectedFile := filepath.Join(tmpDir, "srthk29", "git-changelog", "commits", sha+".json")
	if _, err := os.Stat(expectedFile); err != nil {
		t.Fatalf("expected cache file at %s, got error: %v", expectedFile, err)
	}

	// Verify audit record contents and token redaction on disk
	content, err := os.ReadFile(expectedFile)
	if err != nil {
		t.Fatalf("failed to read written file: %v", err)
	}
	var record AuditRecord
	if err := json.Unmarshal(content, &record); err != nil {
		t.Fatalf("failed to unmarshal saved record: %v", err)
	}
	if record.Source != "http" {
		t.Errorf("expected source http, got %s", record.Source)
	}
	if record.DurationMs != 150 {
		t.Errorf("expected duration 150ms, got %d", record.DurationMs)
	}
	if record.Request.Headers["Authorization"] != "Bearer [REDACTED]" {
		t.Errorf("expected redacted Authorization in audit file, got %q", record.Request.Headers["Authorization"])
	}

	// 3. Second lookup -> Cache hit
	cachedBody, hit, err := store.GetCommitDetail(repo, sha)
	if err != nil {
		t.Fatalf("unexpected error on cache hit: %v", err)
	}
	if !hit {
		t.Fatalf("expected cache hit, got miss")
	}
	var origVal, cachedVal map[string]any
	if err := json.Unmarshal(rawCommitJSON, &origVal); err != nil {
		t.Fatalf("failed to unmarshal orig: %v", err)
	}
	if err := json.Unmarshal(cachedBody, &cachedVal); err != nil {
		t.Fatalf("failed to unmarshal cached: %v", err)
	}
	if origVal["sha"] != cachedVal["sha"] {
		t.Errorf("expected sha %v, got %v", origVal["sha"], cachedVal["sha"])
	}
}

func TestFileAuditStore_NoCacheOption(t *testing.T) {
	tmpDir := t.TempDir()
	store := NewFileAuditStore(tmpDir, true) // noCache = true

	repo := "srthk29/git-changelog"
	sha := "abcdef1234567890"

	// Save commit detail
	rawCommitJSON := []byte(`{"sha":"abcdef1234567890"}`)
	_ = store.SaveCommitDetail(
		"http", repo, sha, "/test", "https://api.github.com/test",
		nil, http.StatusOK, nil, rawCommitJSON, 50*time.Millisecond,
	)

	// Lookup should report miss because noCache is true
	body, hit, err := store.GetCommitDetail(repo, sha)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if hit || body != nil {
		t.Errorf("expected miss when noCache=true, got hit=%v", hit)
	}
}

func TestFileAuditStore_SaveQuery(t *testing.T) {
	tmpDir := t.TempDir()
	store := NewFileAuditStore(tmpDir, false)

	repo := "srthk29/git-changelog"
	endpoint := "repos/srthk29/git-changelog/commits?since=2026-10-18T00:00:00Z&until=2026-10-20T00:00:00Z"
	rawURL := "https://api.github.com/" + endpoint
	listJSON := []byte(`[{"sha":"111"},{"sha":"222"}]`)

	err := store.SaveQuery(
		"gh",
		repo,
		endpoint,
		rawURL,
		map[string]string{"Authorization": "Bearer secret"},
		200,
		map[string]string{"X-Ratelimit-Remaining": "4999"},
		listJSON,
		250*time.Millisecond,
	)
	if err != nil {
		t.Fatalf("failed to save query audit: %v", err)
	}

	queriesDir := filepath.Join(tmpDir, "srthk29", "git-changelog", "queries")
	entries, err := os.ReadDir(queriesDir)
	if err != nil {
		t.Fatalf("failed to read queries dir: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 query audit file, got %d", len(entries))
	}

	queryFilePath := filepath.Join(queriesDir, entries[0].Name())
	data, err := os.ReadFile(queryFilePath)
	if err != nil {
		t.Fatalf("failed to read query file: %v", err)
	}

	var record AuditRecord
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatalf("failed to unmarshal query record: %v", err)
	}
	if record.Source != "gh" {
		t.Errorf("expected source gh, got %s", record.Source)
	}
	if record.Request.Headers["Authorization"] != "Bearer [REDACTED]" {
		t.Errorf("expected redacted Authorization, got %s", record.Request.Headers["Authorization"])
	}
	var origList, savedList []map[string]any
	if err := json.Unmarshal(listJSON, &origList); err != nil {
		t.Fatalf("failed to unmarshal orig: %v", err)
	}
	if err := json.Unmarshal(record.Response.Body, &savedList); err != nil {
		t.Fatalf("failed to unmarshal saved: %v", err)
	}
	if len(savedList) != 2 || savedList[0]["sha"] != "111" {
		t.Errorf("saved list contents mismatch: %v", savedList)
	}
}

func TestFileAuditStore_CorruptedFileFallback(t *testing.T) {
	tmpDir := t.TempDir()
	store := NewFileAuditStore(tmpDir, false)

	repo := "srthk29/git-changelog"
	sha := "corruptsha123"

	commitDir := filepath.Join(tmpDir, "srthk29", "git-changelog", "commits")
	_ = os.MkdirAll(commitDir, 0755)
	_ = os.WriteFile(filepath.Join(commitDir, sha+".json"), []byte("invalid json content"), 0644)

	// Should return error so caller can log and fallback to live fetch
	_, hit, err := store.GetCommitDetail(repo, sha)
	if err == nil {
		t.Errorf("expected error for corrupted file, got nil")
	}
	if hit {
		t.Errorf("expected hit=false for corrupted file")
	}
}

func TestFileAuditStore_ConcurrentWrites(t *testing.T) {
	tmpDir := t.TempDir()
	store := NewFileAuditStore(tmpDir, false)

	repo := "srthk29/git-changelog"
	const n = 20

	var wg sync.WaitGroup
	wg.Add(n)

	for i := 0; i < n; i++ {
		go func(idx int) {
			defer wg.Done()
			sha := "sha-" + string(rune('a'+idx))
			body := []byte(`{"sha":"` + sha + `"}`)
			err := store.SaveCommitDetail("http", repo, sha, "/test", "http://test", nil, 200, nil, body, time.Duration(idx)*time.Millisecond)
			if err != nil {
				t.Errorf("concurrent save error for %s: %v", sha, err)
			}
		}(i)
	}

	wg.Wait()

	// Verify all commits were saved and can be read
	for i := 0; i < n; i++ {
		sha := "sha-" + string(rune('a'+i))
		body, hit, err := store.GetCommitDetail(repo, sha)
		if err != nil || !hit || body == nil {
			t.Errorf("failed to retrieve concurrent commit %s: hit=%v err=%v", sha, hit, err)
		}
	}
}
