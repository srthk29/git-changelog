package github

import (
	"net/http"
	"os"
	"time"
)

const (
	// DefaultBaseURL is the default GitHub REST API endpoint.
	DefaultBaseURL = "https://api.github.com"
	// DefaultAPIVersion is the default supported GitHub REST API calendar version.
	DefaultAPIVersion = "2026-03-10"
	// DefaultUserAgent is the default User-Agent sent with GitHub API requests.
	DefaultUserAgent = "GithubGenkitWorkflow/1.0"
)

// HTTPClient represents an interface for making HTTP requests.
// http.Client satisfies this interface.
type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

// Option configures an HTTPRepository.
type Option func(*HTTPRepository)

// WithBaseURL overrides the GitHub API base URL (useful for testing or GitHub Enterprise).
func WithBaseURL(baseURL string) Option {
	return func(r *HTTPRepository) {
		r.baseURL = baseURL
	}
}

// WithAPIVersion configures the GitHub REST API calendar version header (e.g. "2026-03-10").
func WithAPIVersion(version string) Option {
	return func(r *HTTPRepository) {
		r.apiVersion = version
	}
}

// WithUserAgent configures the User-Agent header.
func WithUserAgent(userAgent string) Option {
	return func(r *HTTPRepository) {
		r.userAgent = userAgent
	}
}

// WithToken configures the GitHub personal access token for authentication.
func WithToken(token string) Option {
	return func(r *HTTPRepository) {
		r.token = token
	}
}

// WithHTTPClient configures a custom HTTP client (e.g. for custom timeouts or mock transport).
func WithHTTPClient(client HTTPClient) Option {
	return func(r *HTTPRepository) {
		r.client = client
	}
}

// WithWorkerCount configures the concurrency limit for fetching commit details in parallel.
func WithWorkerCount(workers int) Option {
	return func(r *HTTPRepository) {
		if workers > 0 {
			r.workerCount = workers
		}
	}
}

// WithCacheStore configures a FileAuditStore for caching and auditing API calls.
func WithCacheStore(cache *FileAuditStore) Option {
	return func(r *HTTPRepository) {
		r.cache = cache
	}
}

// WithCacheDir configures a FileAuditStore with the specified cache directory.
func WithCacheDir(cacheDir string) Option {
	return func(r *HTTPRepository) {
		r.cache = NewFileAuditStore(cacheDir, false)
	}
}

// WithNoCache configures whether the repository bypasses cache reading.
func WithNoCache(noCache bool) Option {
	return func(r *HTTPRepository) {
		if r.cache != nil {
			r.cache.noCache = noCache
		} else {
			r.cache = NewFileAuditStore(DefaultCacheDir, noCache)
		}
	}
}

func defaultRepository() *HTTPRepository {
	ua := os.Getenv("GITHUB_USER_AGENT")
	if ua == "" {
		ua = DefaultUserAgent
	}

	return &HTTPRepository{
		client:      &http.Client{Timeout: 30 * time.Second},
		baseURL:     DefaultBaseURL,
		apiVersion:  DefaultAPIVersion,
		userAgent:   ua,
		token:       os.Getenv("GITHUB_TOKEN"),
		workerCount: defaultWorkerCount,
		cache:       NewFileAuditStore(DefaultCacheDir, false),
	}
}
