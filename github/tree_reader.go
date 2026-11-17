package github

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/srthk29/git-changelog/tracer"
)

// GitTreeResponse models the response payload from GET /repos/{owner}/{repo}/git/trees/{ref}?recursive=1.
type GitTreeResponse struct {
	SHA       string        `json:"sha"`
	URL       string        `json:"url"`
	Truncated bool          `json:"truncated"`
	Tree      []GitTreeItem `json:"tree"`
}

// GitTreeItem represents an individual blob, tree, or submodule in a Git tree.
type GitTreeItem struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"` // "blob" or "tree"
	Size int64  `json:"size"`
	SHA  string `json:"sha"`
	URL  string `json:"url"`
}

// GitBlobResponse models the response payload from GET /repos/{owner}/{repo}/git/blobs/{sha}.
type GitBlobResponse struct {
	SHA      string `json:"sha"`
	Size     int64  `json:"size"`
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
}

// ContentItem represents a single entry returned by the GitHub Contents API.
type ContentItem struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	SHA      string `json:"sha"`
	Size     int64  `json:"size"`
	Type     string `json:"type"` // "file", "dir"
	Content  string `json:"content,omitempty"`
	Encoding string `json:"encoding,omitempty"`
}

// TreeReader implements tracer.FileReader against remote GitHub repositories
// using the GitHub Git Trees API for 1-call repository file manifest discovery,
// with automatic fallback to GitHub Contents API for truncated or missing items.
type TreeReader struct {
	repo         *HTTPRepository
	ownerRepo    string // "owner/repo"
	ref          string // branch, tag, or SHA (defaults to "HEAD")
	mu           sync.RWMutex
	initialized  bool
	truncated    bool
	blobs        map[string]GitTreeItem // normalized relPath -> GitTreeItem
	dirEntries   map[string][]string    // normalized relDir -> []relPath
	contentCache map[string]string      // normalized relPath -> file content
}

// Compile-time interface verification that TreeReader satisfies tracer.FileReader.
var _ tracer.FileReader = (*TreeReader)(nil)

// NewTreeReader creates a new TreeReader configured for the target repository and git ref.
func NewTreeReader(repo *HTTPRepository, ownerRepo string, ref string) *TreeReader {
	cleanRef := strings.TrimSpace(ref)
	if cleanRef == "" {
		cleanRef = "HEAD"
	}
	cleanRepo := strings.Trim(strings.TrimSpace(ownerRepo), "/")

	return &TreeReader{
		repo:         repo,
		ownerRepo:    cleanRepo,
		ref:          cleanRef,
		blobs:        make(map[string]GitTreeItem),
		dirEntries:   make(map[string][]string),
		contentCache: make(map[string]string),
	}
}

// ensureInitialized loads the repository tree manifest via Git Trees API if not already loaded.
func (t *TreeReader) ensureInitialized(ctx context.Context) error {
	t.mu.RLock()
	if t.initialized {
		t.mu.RUnlock()
		return nil
	}
	t.mu.RUnlock()

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.initialized {
		return nil
	}

	treeURL := fmt.Sprintf("%s/repos/%s/git/trees/%s?recursive=1",
		strings.TrimRight(t.repo.baseURL, "/"),
		t.ownerRepo,
		url.PathEscape(t.ref),
	)

	body, _, err := t.repo.get(ctx, treeURL)
	if err != nil {
		return fmt.Errorf("failed to fetch git tree for %s@%s: %w", t.ownerRepo, t.ref, err)
	}

	var resp GitTreeResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return fmt.Errorf("failed to parse git tree response: %w", err)
	}

	t.truncated = resp.Truncated

	for _, item := range resp.Tree {
		if item.Type != "blob" {
			continue
		}
		cleanPath := normalizePath(item.Path)
		t.blobs[cleanPath] = item

		cleanDir := path.Dir(cleanPath)
		if cleanDir == "." {
			cleanDir = ""
		}
		t.dirEntries[cleanDir] = append(t.dirEntries[cleanDir], cleanPath)
	}

	t.initialized = true
	return nil
}

// ListFiles lists all files located directly within relDir.
// Leverages the in-memory tree manifest (zero extra network calls).
func (t *TreeReader) ListFiles(ctx context.Context, relDir string) ([]string, error) {
	if err := t.ensureInitialized(ctx); err != nil {
		return nil, err
	}

	cleanDir := normalizePath(relDir)
	if cleanDir == "." {
		cleanDir = ""
	}

	t.mu.RLock()
	entries, ok := t.dirEntries[cleanDir]
	truncated := t.truncated
	t.mu.RUnlock()

	if ok && len(entries) > 0 {
		result := make([]string, len(entries))
		copy(result, entries)
		sort.Strings(result)
		return result, nil
	}

	// If tree was truncated or directory not found in tree, fallback to Contents API
	if truncated || !ok {
		fallbackFiles, err := t.listViaContentsAPI(ctx, cleanDir)
		if err == nil && len(fallbackFiles) > 0 {
			return fallbackFiles, nil
		}
	}

	return nil, nil
}

// ReadFile retrieves the file content at relPath, checking in-memory cache first,
// then fetching via GitHub Git Blobs API or Contents API fallback.
func (t *TreeReader) ReadFile(ctx context.Context, relPath string) (string, error) {
	if err := t.ensureInitialized(ctx); err != nil {
		return "", err
	}

	cleanPath := normalizePath(relPath)

	t.mu.RLock()
	if cached, ok := t.contentCache[cleanPath]; ok {
		t.mu.RUnlock()
		return cached, nil
	}
	item, hasBlob := t.blobs[cleanPath]
	truncated := t.truncated
	t.mu.RUnlock()

	var content string
	var err error

	if hasBlob {
		content, err = t.fetchBlobBySHA(ctx, item.SHA)
	} else if truncated {
		// Fallback for truncated large repositories
		content, err = t.fetchViaContentsAPI(ctx, cleanPath)
	} else {
		return "", fmt.Errorf("%w: %s in %s@%s", fs.ErrNotExist, relPath, t.ownerRepo, t.ref)
	}

	if err != nil {
		return "", err
	}

	t.mu.Lock()
	t.contentCache[cleanPath] = content
	t.mu.Unlock()

	return content, nil
}

// fetchBlobBySHA fetches and decodes a git blob by its object SHA.
func (t *TreeReader) fetchBlobBySHA(ctx context.Context, sha string) (string, error) {
	blobURL := fmt.Sprintf("%s/repos/%s/git/blobs/%s",
		strings.TrimRight(t.repo.baseURL, "/"),
		t.ownerRepo,
		sha,
	)

	body, _, err := t.repo.get(ctx, blobURL)
	if err != nil {
		return "", fmt.Errorf("failed to fetch git blob %s: %w", sha, err)
	}

	var blob GitBlobResponse
	if err := json.Unmarshal(body, &blob); err != nil {
		// If returned raw
		return string(body), nil
	}

	return decodeBlobContent(blob.Content, blob.Encoding)
}

// fetchViaContentsAPI fetches file content via GET /repos/{owner}/{repo}/contents/{path}?ref={ref}.
func (t *TreeReader) fetchViaContentsAPI(ctx context.Context, relPath string) (string, error) {
	contentsURL := fmt.Sprintf("%s/repos/%s/contents/%s?ref=%s",
		strings.TrimRight(t.repo.baseURL, "/"),
		t.ownerRepo,
		url.PathEscape(relPath),
		url.QueryEscape(t.ref),
	)

	body, _, err := t.repo.get(ctx, contentsURL)
	if err != nil {
		return "", fmt.Errorf("failed to fetch via contents API %s: %w", relPath, err)
	}

	var item ContentItem
	if err := json.Unmarshal(body, &item); err != nil {
		return string(body), nil
	}

	return decodeBlobContent(item.Content, item.Encoding)
}

// listViaContentsAPI lists files in a directory via GET /repos/{owner}/{repo}/contents/{dir}?ref={ref}.
func (t *TreeReader) listViaContentsAPI(ctx context.Context, relDir string) ([]string, error) {
	contentsURL := fmt.Sprintf("%s/repos/%s/contents/%s?ref=%s",
		strings.TrimRight(t.repo.baseURL, "/"),
		t.ownerRepo,
		url.PathEscape(relDir),
		url.QueryEscape(t.ref),
	)

	body, _, err := t.repo.get(ctx, contentsURL)
	if err != nil {
		return nil, err
	}

	var items []ContentItem
	if err := json.Unmarshal(body, &items); err != nil {
		return nil, err
	}

	var files []string
	t.mu.Lock()
	defer t.mu.Unlock()

	for _, item := range items {
		if item.Type == "file" {
			clean := normalizePath(item.Path)
			files = append(files, clean)
			t.blobs[clean] = GitTreeItem{
				Path: clean,
				Type: "blob",
				SHA:  item.SHA,
				Size: item.Size,
			}
		}
	}
	sort.Strings(files)
	return files, nil
}

// decodeBlobContent decodes base64 or raw git blob content payloads.
func decodeBlobContent(rawContent, encoding string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		clean := strings.ReplaceAll(rawContent, "\n", "")
		clean = strings.ReplaceAll(clean, "\r", "")
		decoded, err := base64.StdEncoding.DecodeString(clean)
		if err != nil {
			return "", fmt.Errorf("failed to base64 decode blob content: %w", err)
		}
		return string(decoded), nil
	case "", "utf-8", "utf8":
		return rawContent, nil
	default:
		return rawContent, nil
	}
}

// normalizePath standardizes relative file and directory paths.
func normalizePath(p string) string {
	clean := path.Clean(filepath.ToSlash(strings.TrimSpace(p)))
	clean = strings.TrimPrefix(clean, "./")
	clean = strings.TrimPrefix(clean, "/")
	if clean == "." {
		return ""
	}
	return clean
}
