package tracer

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCallGraphTracer_ThisProject_FromScanner(t *testing.T) {
	ctx := context.Background()
	tr := NewCallGraphTracer("..", Config{})

	res, err := tr.Trace(ctx, "scanner/scanner.go")
	if err != nil {
		t.Fatalf("unexpected trace error: %v", err)
	}

	if res.RootFile != "scanner/scanner.go" {
		t.Errorf("expected RootFile scanner/scanner.go, got %s", res.RootFile)
	}

	matchedPaths := make(map[string]bool)
	for _, f := range res.Files {
		matchedPaths[f.Path] = true
	}

	if !matchedPaths["scanner/scanner.go"] {
		t.Errorf("expected scanner/scanner.go in matched files")
	}
	if !matchedPaths["github/models.go"] {
		t.Errorf("expected github/models.go in matched files (uses CommitDetail)")
	}

	// Verify that unrelated files are NOT included
	unrelated := []string{"github/tree_reader.go", "workflow.go", "cli.go", "prompt.go"}
	for _, u := range unrelated {
		if matchedPaths[u] {
			t.Errorf("unrelated file %s should NOT be in matched files", u)
		}
	}

	// Verify SkippedFiles contains the pruned files
	skipped := make(map[string]bool)
	for _, sf := range res.SkippedFiles {
		skipped[sf] = true
	}
	for _, u := range unrelated {
		if !skipped[u] {
			t.Errorf("unrelated file %s should be in SkippedFiles", u)
		}
	}
}

func TestCallGraphTracer_ThisProject_FromMain(t *testing.T) {
	ctx := context.Background()
	tr := NewCallGraphTracer("..", Config{})

	res, err := tr.Trace(ctx, "main.go")
	if err != nil {
		t.Fatalf("unexpected trace error: %v", err)
	}

	if res.RootFile != "main.go" {
		t.Errorf("expected RootFile main.go, got %s", res.RootFile)
	}

	matchedPaths := make(map[string]bool)
	for _, f := range res.Files {
		matchedPaths[f.Path] = true
	}

	expected := []string{"main.go", "cli.go", "workflow.go", "spinner.go"}
	for _, exp := range expected {
		if !matchedPaths[exp] {
			t.Errorf("expected %s in matched files from main.go", exp)
		}
	}
}

func TestCallGraphTracer_MethodsAndInterfaceDispatch(t *testing.T) {
	ctx := context.Background()

	// Create temporary Go module with struct methods, interfaces, and an unused file
	tmpDir, err := os.MkdirTemp("", "callgraph-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	files := map[string]string{
		"go.mod": `module example.com/testmod

go 1.22
`,
		"main.go": `package main

import "example.com/testmod/svc"

func main() {
	s := svc.NewService()
	s.Execute()
}
`,
		"svc/service.go": `package svc

import "example.com/testmod/worker"

type Service struct {
	w worker.Worker
}

func NewService() *Service {
	return &Service{w: &worker.ConcreteWorker{}}
}

func (s *Service) Execute() {
	s.w.DoWork()
}
`,
		"worker/worker.go": `package worker

type Worker interface {
	DoWork()
}

type ConcreteWorker struct{}

func (c *ConcreteWorker) DoWork() {}
`,
		"unrelated/unused.go": `package unrelated

func NeverCalled() {}
`,
	}

	for p, content := range files {
		fullPath := filepath.Join(tmpDir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
			t.Fatalf("failed to mkdir: %v", err)
		}
		if err := os.WriteFile(fullPath, []byte(content), 0644); err != nil {
			t.Fatalf("failed to write %s: %v", p, err)
		}
	}

	tr := NewCallGraphTracer(tmpDir, Config{})
	res, err := tr.Trace(ctx, "main.go")
	if err != nil {
		t.Fatalf("unexpected trace error: %v", err)
	}

	matchedPaths := make(map[string]bool)
	for _, f := range res.Files {
		matchedPaths[f.Path] = true
	}

	if !matchedPaths["main.go"] {
		t.Errorf("expected main.go to be matched")
	}
	if !matchedPaths["svc/service.go"] {
		t.Errorf("expected svc/service.go to be matched")
	}
	if !matchedPaths["worker/worker.go"] {
		t.Errorf("expected worker/worker.go to be matched via interface dispatch / struct method")
	}
	if matchedPaths["unrelated/unused.go"] {
		t.Errorf("unrelated/unused.go should NOT be matched")
	}

	// Verify SkippedFiles
	var foundSkippedUnused bool
	for _, sf := range res.SkippedFiles {
		if sf == "unrelated/unused.go" {
			foundSkippedUnused = true
			break
		}
	}
	if !foundSkippedUnused {
		t.Errorf("expected unrelated/unused.go to be in SkippedFiles")
	}
}

func TestCallGraphTracer_MaxDepthAndMaxBytes(t *testing.T) {
	ctx := context.Background()

	// MaxDepth = 1 should limit depth
	trDepth := NewCallGraphTracer("..", Config{MaxDepth: 1})
	resDepth, err := trDepth.Trace(ctx, "scanner/scanner.go")
	if err != nil {
		t.Fatalf("trace error: %v", err)
	}
	for _, f := range resDepth.Files {
		if f.Depth > 1 {
			t.Errorf("file %s has depth %d > MaxDepth 1", f.Path, f.Depth)
		}
	}

	// MaxBytes = 100 should stop after root file
	trBytes := NewCallGraphTracer("..", Config{MaxBytes: 100})
	resBytes, err := trBytes.Trace(ctx, "scanner/scanner.go")
	if err != nil {
		t.Fatalf("trace error: %v", err)
	}
	if len(resBytes.Files) == 0 {
		t.Fatalf("expected at least root file")
	}
}
