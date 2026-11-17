package github

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/srthk29/git-changelog/tracer"
)

// mockHTTPClient is an in-memory HTTPClient implementation that avoids opening network sockets.
type mockHTTPClient struct {
	handler func(req *http.Request) (*http.Response, error)
}

func (m *mockHTTPClient) Do(req *http.Request) (*http.Response, error) {
	return m.handler(req)
}

func TestTreeReader_ListFilesAndReadFile(t *testing.T) {
	goModContent := `module github.com/example/remoterepo

go 1.22
`
	handlerGoContent := `package main

import "github.com/example/remoterepo/service"

func Handle() {
	service.Execute()
}
`
	serviceGoContent := `package service

func Execute() {}
func Unused() {}
`

	serviceUnusedContent := `package service

func DeadCode() {}
`

	// Blob SHAs
	const (
		shaGoMod        = "sha_gomod"
		shaHandlerGo    = "sha_handler"
		shaServiceGo    = "sha_service"
		shaUnusedGo     = "sha_unused"
	)

	blobMap := map[string]string{
		shaGoMod:        goModContent,
		shaHandlerGo:    handlerGoContent,
		shaServiceGo:    serviceGoContent,
		shaUnusedGo:     serviceUnusedContent,
	}

	treeResp := GitTreeResponse{
		SHA: "root_tree_sha",
		Tree: []GitTreeItem{
			{Path: "go.mod", Mode: "100644", Type: "blob", SHA: shaGoMod, Size: int64(len(goModContent))},
			{Path: "cmd/api/handler.go", Mode: "100644", Type: "blob", SHA: shaHandlerGo, Size: int64(len(handlerGoContent))},
			{Path: "service/service.go", Mode: "100644", Type: "blob", SHA: shaServiceGo, Size: int64(len(serviceGoContent))},
			{Path: "service/unused.go", Mode: "100644", Type: "blob", SHA: shaUnusedGo, Size: int64(len(serviceUnusedContent))},
			{Path: "service", Mode: "040000", Type: "tree", SHA: "tree_service"},
		},
	}

	treeJSON, _ := json.Marshal(treeResp)

	apiCallCount := 0
	mockClient := &mockHTTPClient{
		handler: func(req *http.Request) (*http.Response, error) {
			apiCallCount++
			path := req.URL.Path

			// Tree endpoint
			if strings.Contains(path, "/git/trees/") {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(bytes.NewReader(treeJSON)),
					Header:     make(http.Header),
				}, nil
			}

			// Blob endpoint
			if strings.Contains(path, "/git/blobs/") {
				parts := strings.Split(path, "/")
				sha := parts[len(parts)-1]
				if content, ok := blobMap[sha]; ok {
					b64 := base64.StdEncoding.EncodeToString([]byte(content))
					blobJSON, _ := json.Marshal(GitBlobResponse{
						SHA:      sha,
						Size:     int64(len(content)),
						Content:  b64,
						Encoding: "base64",
					})
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(bytes.NewReader(blobJSON)),
						Header:     make(http.Header),
					}, nil
				}
			}

			return &http.Response{
				StatusCode: http.StatusNotFound,
				Body:       io.NopCloser(strings.NewReader(`{"message":"Not Found"}`)),
				Header:     make(http.Header),
			}, nil
		},
	}

	repo := NewHTTPRepository(
		WithHTTPClient(mockClient),
		WithBaseURL("https://api.github.com"),
	)

	treeReader := NewTreeReader(repo, "example/remoterepo", "main")
	ctx := context.Background()

	// 1. Test ListFiles
	files, err := treeReader.ListFiles(ctx, "service")
	if err != nil {
		t.Fatalf("ListFiles failed: %v", err)
	}

	expectedFiles := []string{"service/service.go", "service/unused.go"}
	if len(files) != len(expectedFiles) {
		t.Fatalf("ListFiles got %d files, want %d", len(files), len(expectedFiles))
	}
	for i, f := range expectedFiles {
		if files[i] != f {
			t.Errorf("ListFiles[%d] = %s, want %s", i, files[i], f)
		}
	}

	// 2. Test ReadFile
	content, err := treeReader.ReadFile(ctx, "cmd/api/handler.go")
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if content != handlerGoContent {
		t.Errorf("ReadFile content mismatch:\ngot: %s\nwant: %s", content, handlerGoContent)
	}

	// 3. Test caching: Reading again shouldn't fire another API call
	callsBefore := apiCallCount
	cachedContent, err := treeReader.ReadFile(ctx, "cmd/api/handler.go")
	if err != nil {
		t.Fatalf("ReadFile cached failed: %v", err)
	}
	if cachedContent != handlerGoContent {
		t.Errorf("Cached ReadFile content mismatch")
	}
	if apiCallCount != callsBefore {
		t.Errorf("Expected cached read to not increase API calls: before=%d, after=%d", callsBefore, apiCallCount)
	}

	// 4. Test Integration with tracer.Tracer
	// The tracer should trace handler.go -> service/service.go, and PRUNE service/unused.go!
	tracerInstance := tracer.NewTracer(treeReader, tracer.Config{})
	traceResult, err := tracerInstance.Trace(ctx, "cmd/api/handler.go")
	if err != nil {
		t.Fatalf("tracer.Trace failed: %v", err)
	}

	if traceResult.ModulePath != "github.com/example/remoterepo" {
		t.Errorf("ModulePath = %s, want github.com/example/remoterepo", traceResult.ModulePath)
	}

	included := make(map[string]bool)
	for _, f := range traceResult.Files {
		included[f.Path] = true
	}

	if !included["cmd/api/handler.go"] {
		t.Errorf("expected cmd/api/handler.go to be included")
	}
	if !included["service/service.go"] {
		t.Errorf("expected service/service.go to be included")
	}
	if included["service/unused.go"] {
		t.Errorf("expected service/unused.go to be pruned!")
	}

	t.Logf("Successfully traced remote GitHub repo via TreeReader! Total files: %d", len(traceResult.Files))
}

func TestTreeReader_TruncatedFallback(t *testing.T) {
	// Simulate truncated tree where an imported file is NOT present in the tree
	treeResp := GitTreeResponse{
		SHA:       "root_truncated",
		Truncated: true,
		Tree: []GitTreeItem{
			{Path: "go.mod", Mode: "100644", Type: "blob", SHA: "sha_mod", Size: 30},
		},
	}
	treeJSON, _ := json.Marshal(treeResp)

	mockClient := &mockHTTPClient{
		handler: func(req *http.Request) (*http.Response, error) {
			path := req.URL.Path

			if strings.Contains(path, "/git/trees/") {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(bytes.NewReader(treeJSON)),
					Header:     make(http.Header),
				}, nil
			}

			// Contents API fallback for missing file
			if strings.Contains(path, "/contents/missing/file.go") {
				contentPayload := "package missing\nfunc FoundViaFallback() {}"
				b64 := base64.StdEncoding.EncodeToString([]byte(contentPayload))
				item := ContentItem{
					Name:     "file.go",
					Path:     "missing/file.go",
					SHA:      "fallback_sha",
					Size:     int64(len(contentPayload)),
					Type:     "file",
					Content:  b64,
					Encoding: "base64",
				}
				itemJSON, _ := json.Marshal(item)
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(bytes.NewReader(itemJSON)),
					Header:     make(http.Header),
				}, nil
			}

			return &http.Response{
				StatusCode: http.StatusNotFound,
				Body:       io.NopCloser(strings.NewReader(`{"message":"Not Found"}`)),
				Header:     make(http.Header),
			}, nil
		},
	}

	repo := NewHTTPRepository(
		WithHTTPClient(mockClient),
		WithBaseURL("https://api.github.com"),
	)

	treeReader := NewTreeReader(repo, "example/truncated", "main")
	ctx := context.Background()

	// Should seamlessly fallback to Contents API when tree is truncated
	content, err := treeReader.ReadFile(ctx, "missing/file.go")
	if err != nil {
		t.Fatalf("ReadFile with fallback failed: %v", err)
	}

	if !strings.Contains(content, "FoundViaFallback") {
		t.Errorf("Unexpected content: %s", content)
	}
}
