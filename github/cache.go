package github

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// DefaultCacheDir is the default filesystem directory used for caching and auditing GitHub requests.
const DefaultCacheDir = ".cache/github"

// AuditRecord represents a full audited GitHub API exchange saved to the filesystem.
type AuditRecord struct {
	Timestamp  time.Time     `json:"timestamp"`
	DurationMs int64         `json:"duration_ms"`
	Source     string        `json:"source"` // "http" or "gh"
	Request    AuditRequest  `json:"request"`
	Response   AuditResponse `json:"response"`
}

// AuditRequest captures the outgoing request metadata with sensitive information sanitized.
type AuditRequest struct {
	Method   string            `json:"method"`
	Endpoint string            `json:"endpoint"`
	URL      string            `json:"url,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
}

// AuditResponse captures the incoming response metadata and payload.
type AuditResponse struct {
	StatusCode int               `json:"status_code"`
	Headers    map[string]string `json:"headers,omitempty"`
	Body       json.RawMessage   `json:"body"`
}

// FileAuditStore manages disk-based auditing and caching of GitHub API calls.
type FileAuditStore struct {
	cacheDir string
	noCache  bool
	mu       sync.RWMutex
}

// NewFileAuditStore initializes a FileAuditStore with the specified cache directory and noCache flag.
func NewFileAuditStore(cacheDir string, noCache bool) *FileAuditStore {
	dir := strings.TrimSpace(cacheDir)
	if dir == "" {
		dir = DefaultCacheDir
	}
	return &FileAuditStore{
		cacheDir: dir,
		noCache:  noCache,
	}
}

// CacheDir returns the configured cache directory.
func (s *FileAuditStore) CacheDir() string {
	if s == nil {
		return DefaultCacheDir
	}
	return s.cacheDir
}

// NoCache returns whether cache reading is disabled.
func (s *FileAuditStore) NoCache() bool {
	if s == nil {
		return false
	}
	return s.noCache
}

// GetCommitDetail retrieves a cached commit detail payload for the specified repository and SHA.
// Returns (body, true, nil) on a valid cache hit, or (nil, false, nil) on a cache miss.
// If the cached file is corrupted, it returns an error so caller can gracefully log and fallback to live fetch.
func (s *FileAuditStore) GetCommitDetail(repo, sha string) ([]byte, bool, error) {
	if s == nil || s.noCache {
		return nil, false, nil
	}
	cleanRepo := strings.Trim(strings.TrimSpace(repo), "/")
	cleanSHA := strings.TrimSpace(sha)
	if cleanRepo == "" || cleanSHA == "" {
		return nil, false, nil
	}

	commitPath := filepath.Join(s.cacheDir, filepath.FromSlash(cleanRepo), "commits", cleanSHA+".json")

	s.mu.RLock()
	data, err := os.ReadFile(commitPath)
	s.mu.RUnlock()
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("failed to read commit cache file %s: %w", commitPath, err)
	}

	var record AuditRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, false, fmt.Errorf("failed to parse commit audit record %s: %w", commitPath, err)
	}

	if record.Response.StatusCode != 0 && (record.Response.StatusCode < 200 || record.Response.StatusCode >= 300) {
		return nil, false, fmt.Errorf("cached record has non-success status code %d", record.Response.StatusCode)
	}

	if len(record.Response.Body) == 0 {
		return nil, false, fmt.Errorf("cached record has empty response body")
	}

	return record.Response.Body, true, nil
}

// SaveCommitDetail persists a commit detail response under .cache/github/<repo>/commits/<sha>.json.
func (s *FileAuditStore) SaveCommitDetail(
	source string,
	repo string,
	sha string,
	endpoint string,
	rawURL string,
	reqHeaders map[string]string,
	statusCode int,
	respHeaders map[string]string,
	body []byte,
	duration time.Duration,
) error {
	if s == nil {
		return nil
	}
	cleanRepo := strings.Trim(strings.TrimSpace(repo), "/")
	cleanSHA := strings.TrimSpace(sha)
	if cleanRepo == "" || cleanSHA == "" {
		return nil
	}

	record := AuditRecord{
		Timestamp:  time.Now().UTC(),
		DurationMs: duration.Milliseconds(),
		Source:     source,
		Request: AuditRequest{
			Method:   "GET",
			Endpoint: endpoint,
			URL:      SanitizeURL(rawURL),
			Headers:  SanitizeHeaders(reqHeaders),
		},
		Response: AuditResponse{
			StatusCode: statusCode,
			Headers:    SanitizeHeaders(respHeaders),
			Body:       json.RawMessage(body),
		},
	}

	targetPath := filepath.Join(s.cacheDir, filepath.FromSlash(cleanRepo), "commits", cleanSHA+".json")
	return s.atomicWriteJSON(targetPath, record)
}

// SaveQuery persists a general API query response (e.g. commit lists) under
// .cache/github/<repo>/queries/<timestamp>_<hash>.json for auditing.
func (s *FileAuditStore) SaveQuery(
	source string,
	repo string,
	endpoint string,
	rawURL string,
	reqHeaders map[string]string,
	statusCode int,
	respHeaders map[string]string,
	body []byte,
	duration time.Duration,
) error {
	if s == nil {
		return nil
	}
	cleanRepo := strings.Trim(strings.TrimSpace(repo), "/")
	if cleanRepo == "" {
		cleanRepo = "global"
	}

	record := AuditRecord{
		Timestamp:  time.Now().UTC(),
		DurationMs: duration.Milliseconds(),
		Source:     source,
		Request: AuditRequest{
			Method:   "GET",
			Endpoint: endpoint,
			URL:      SanitizeURL(rawURL),
			Headers:  SanitizeHeaders(reqHeaders),
		},
		Response: AuditResponse{
			StatusCode: statusCode,
			Headers:    SanitizeHeaders(respHeaders),
			Body:       json.RawMessage(body),
		},
	}

	queriesDir := filepath.Join(s.cacheDir, filepath.FromSlash(cleanRepo), "queries")
	timestamp := record.Timestamp.Format("20060102T150405.000000Z")
	h := sha256.Sum256([]byte(endpoint + "|" + rawURL))
	shortHash := hex.EncodeToString(h[:4])
	filename := fmt.Sprintf("%s_%s.json", timestamp, shortHash)
	targetPath := filepath.Join(queriesDir, filename)

	return s.atomicWriteJSON(targetPath, record)
}

func (s *FileAuditStore) atomicWriteJSON(targetPath string, record AuditRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create cache directory %s: %w", dir, err)
	}

	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal audit record: %w", err)
	}

	tmpFile := fmt.Sprintf("%s.tmp.%d", targetPath, time.Now().UnixNano())
	if err := os.WriteFile(tmpFile, data, 0644); err != nil {
		return fmt.Errorf("failed to write temporary audit file: %w", err)
	}

	if err := os.Rename(tmpFile, targetPath); err != nil {
		_ = os.Remove(tmpFile)
		return fmt.Errorf("failed to atomically commit audit file %s: %w", targetPath, err)
	}

	return nil
}

// SanitizeHeaders redacts sensitive tokens, API keys, and credentials from header maps.
func SanitizeHeaders(headers map[string]string) map[string]string {
	if headers == nil {
		return nil
	}
	clean := make(map[string]string, len(headers))
	for k, v := range headers {
		lower := strings.ToLower(k)
		switch {
		case lower == "authorization" || lower == "proxy-authorization":
			parts := strings.SplitN(v, " ", 2)
			if len(parts) == 2 {
				clean[k] = parts[0] + " [REDACTED]"
			} else {
				clean[k] = "[REDACTED]"
			}
		case lower == "token" || lower == "x-api-key" || lower == "api-key" || lower == "secret" || lower == "cookie" || lower == "set-cookie":
			clean[k] = "[REDACTED]"
		default:
			clean[k] = v
		}
	}
	return clean
}

// SanitizeHTTPHeaders converts and sanitizes an http.Header into a map[string]string.
func SanitizeHTTPHeaders(header http.Header) map[string]string {
	if header == nil {
		return nil
	}
	m := make(map[string]string, len(header))
	for k := range header {
		m[k] = header.Get(k)
	}
	return SanitizeHeaders(m)
}

// SanitizeURL strips sensitive parameters like tokens or API keys from query strings and URLs.
func SanitizeURL(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	modified := false
	for k := range q {
		lower := strings.ToLower(k)
		if strings.Contains(lower, "token") || strings.Contains(lower, "key") || strings.Contains(lower, "secret") {
			q.Set(k, "[REDACTED]")
			modified = true
		}
	}
	if modified {
		u.RawQuery = q.Encode()
	}
	if u.User != nil {
		u.User = url.UserPassword("[REDACTED]", "[REDACTED]")
	}
	return u.String()
}
