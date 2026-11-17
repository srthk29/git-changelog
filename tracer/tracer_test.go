package tracer

import (
	"context"
	"testing"
)

func TestParseGoModModule(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
		wantErr bool
	}{
		{
			name: "standard module declaration",
			content: `module github.com/example/shop

go 1.22
`,
			want: "github.com/example/shop",
		},
		{
			name: "with comments and extra whitespace",
			content: `// Copyright notice
module   github.com/example/shop // inline comment

go 1.22
`,
			want: "github.com/example/shop",
		},
		{
			name: "quoted module path",
			content: `module "github.com/example/shop/v2"
go 1.22
`,
			want: "github.com/example/shop/v2",
		},
		{
			name: "missing module declaration",
			content: `// no module here
go 1.22
`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseGoModModule(tt.content)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParseGoModModule() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("ParseGoModModule() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseGoSource(t *testing.T) {
	src := `package service

import (
	"context"
	"fmt"
	"github.com/example/shop/repo"
	dto "github.com/example/shop/models"
)

const DefaultLimit = 50
var ErrNotFound = fmt.Errorf("not found")

type Service struct {
	db repo.Store
}

func NewService(store repo.Store) *Service {
	return &Service{db: store}
}

func (s *Service) Process(ctx context.Context, item dto.ItemRequest) error {
	localMsg := "processing"
	_ = localMsg
	formatLog(localMsg)
	return s.db.Save(item)
}
`

	symbols, err := ParseGoSource("service.go", src)
	if err != nil {
		t.Fatalf("ParseGoSource failed: %v", err)
	}

	if symbols.PackageName != "service" {
		t.Errorf("PackageName = %s, want service", symbols.PackageName)
	}

	// Verify declared top-level symbols
	expectedDeclared := []string{"DefaultLimit", "ErrNotFound", "Service", "NewService", "Process"}
	for _, expected := range expectedDeclared {
		if !symbols.DeclaredSymbols[expected] {
			t.Errorf("expected declared symbol %s not found", expected)
		}
	}

	// Verify external import symbols
	repoSymbols := symbols.UsedExternalSymbols["github.com/example/shop/repo"]
	if !repoSymbols["Store"] {
		t.Errorf("expected repo.Store to be recorded in UsedExternalSymbols")
	}

	dtoSymbols := symbols.UsedExternalSymbols["github.com/example/shop/models"]
	if !dtoSymbols["ItemRequest"] {
		t.Errorf("expected models.ItemRequest to be recorded in UsedExternalSymbols")
	}

	// Verify unresolved intra-package identifier
	if !symbols.UnresolvedIdents["formatLog"] {
		t.Errorf("expected formatLog to be identified as unresolved intra-package symbol")
	}
}

func TestTracer_TransitiveAndSymbolPruning(t *testing.T) {
	files := map[string]string{
		"go.mod": `module github.com/example/shop

go 1.22
`,
		"cmd/api/handler.go": `package main

import (
	"net/http"
	"github.com/example/shop/internal/orders"
)

func OrderHandler(w http.ResponseWriter, r *http.Request) {
	orders.ProcessOrder("order-123")
}
`,
		"internal/orders/service.go": `package orders

import (
	"github.com/example/shop/internal/models"
	"github.com/example/shop/internal/repo"
)

func ProcessOrder(id string) error {
	order := models.Order{ID: id}
	return repo.Save(order)
}
`,
		"internal/models/models.go": `package models

type Order struct {
	ID string
}
`,
		"internal/models/unused_dto.go": `package models

type UnusedStats struct {
	Count int
}
`,
		"internal/orders/admin.go": `package orders

func PurgeAllOrders() {
	// Should be pruned!
}
`,
		"internal/orders/service_test.go": `package orders

import "testing"

func TestProcessOrder(t *testing.T) {
}
`,
		"internal/repo/db.go": `package repo

func Save(val any) error {
	return nil
}
`,
		"internal/repo/unused.go": `package repo

func UnusedMigration() {
	// Should be pruned!
}
`,
	}

	reader := NewMemoryFileReader(files)
	tracer := NewTracer(reader, Config{})

	ctx := context.Background()
	result, err := tracer.Trace(ctx, "cmd/api/handler.go")
	if err != nil {
		t.Fatalf("Trace() error = %v", err)
	}

	if result.ModulePath != "github.com/example/shop" {
		t.Errorf("ModulePath = %s, want github.com/example/shop", result.ModulePath)
	}

	visitedMap := make(map[string]bool)
	for _, f := range result.Files {
		visitedMap[f.Path] = true
	}

	// Expected files that MUST be included:
	mustInclude := []string{
		"cmd/api/handler.go",
		"internal/orders/service.go", // matched orders.ProcessOrder
		"internal/models/models.go",  // matched models.Order
		"internal/repo/db.go",        // matched repo.Save
	}

	for _, path := range mustInclude {
		if !visitedMap[path] {
			t.Errorf("expected file %s to be included in trace, but it was missing", path)
		}
	}

	// Files that MUST be PRUNED:
	mustPrune := []string{
		"internal/orders/admin.go",       // unused sibling in orders package
		"internal/orders/service_test.go", // test file
		"internal/models/unused_dto.go",  // unused sibling in models package
		"internal/repo/unused.go",        // unused sibling in repo package
	}

	for _, path := range mustPrune {
		if visitedMap[path] {
			t.Errorf("file %s should have been pruned/skipped, but was included", path)
		}
	}

	// Check CallGraph
	if len(result.CallGraph["cmd/api/handler.go"]) == 0 {
		t.Errorf("expected handler.go to have edges in CallGraph")
	}

	t.Logf("Total traced files: %d, Total bytes: %d", len(result.Files), result.TotalBytes)
	for _, f := range result.Files {
		t.Logf("  Included: %s (depth: %d, usedSymbols: %v)", f.Path, f.Depth, f.UsedSymbols)
	}
	t.Logf("Skipped files: %v", result.SkippedFiles)
}

func TestTracer_MaxDepth(t *testing.T) {
	files := map[string]string{
		"go.mod": `module github.com/example/chain
go 1.22
`,
		"a.go": `package main
import "github.com/example/chain/b"
func Run() { b.StepB() }
`,
		"b/b.go": `package b
import "github.com/example/chain/c"
func StepB() { c.StepC() }
`,
		"c/c.go": `package c
func StepC() {}
`,
	}

	reader := NewMemoryFileReader(files)
	// Limit depth to 1 (only a.go and b/b.go, c/c.go should not be expanded)
	tracer := NewTracer(reader, Config{MaxDepth: 1})

	result, err := tracer.Trace(context.Background(), "a.go")
	if err != nil {
		t.Fatalf("Trace() error = %v", err)
	}

	visitedMap := make(map[string]bool)
	for _, f := range result.Files {
		visitedMap[f.Path] = true
	}

	if !visitedMap["a.go"] || !visitedMap["b/b.go"] {
		t.Errorf("expected a.go and b/b.go to be included")
	}
	if visitedMap["c/c.go"] {
		t.Errorf("c/c.go should not be included when MaxDepth=1")
	}
}

func TestTracer_MaxBytes(t *testing.T) {
	files := map[string]string{
		"go.mod": `module github.com/example/budget
go 1.22
`,
		"main.go": `package main
import "github.com/example/budget/pkg"
func Main() { pkg.Run() }
`,
		"pkg/run.go": `package pkg
// Large content here...
func Run() {}
`,
	}

	reader := NewMemoryFileReader(files)
	// Restrict budget strictly to size of main.go
	tracer := NewTracer(reader, Config{MaxBytes: int64(len(files["main.go"]))})

	result, err := tracer.Trace(context.Background(), "main.go")
	if err != nil {
		t.Fatalf("Trace() error = %v", err)
	}

	if len(result.Files) != 1 {
		t.Errorf("expected only 1 file due to byte budget, got %d", len(result.Files))
	}
}

func TestTracer_LocalFilesystem(t *testing.T) {
	// Test against the actual repository root
	localReader, err := NewLocalFileReader("..")
	if err != nil {
		// Try current directory if run from root
		localReader, err = NewLocalFileReader(".")
		if err != nil {
			t.Skipf("skipping local test: %v", err)
		}
	}

	// Verify go.mod can be read
	modPath, err := FindModulePath(context.Background(), localReader)
	if err != nil {
		t.Fatalf("FindModulePath on local repo failed: %v", err)
	}

	if modPath != "github.com/srthk29/git-changelog" {
		t.Errorf("unexpected module path: %s", modPath)
	}

	// Trace main.go
	tracer := NewTracer(localReader, Config{})
	result, err := tracer.Trace(context.Background(), "main.go")
	if err != nil {
		t.Fatalf("Trace(main.go) failed: %v", err)
	}

	if len(result.Files) == 0 {
		t.Fatalf("expected traced files from main.go, got 0")
	}

	t.Logf("Traced %d files starting from main.go:", len(result.Files))
	for _, f := range result.Files {
		t.Logf("  - %s (%d bytes)", f.Path, f.Size)
	}
}

func TestTracer_IncludeSiblings(t *testing.T) {
	files := map[string]string{
		"go.mod": `module github.com/example/siblings
go 1.22
`,
		"cmd/main.go": `package main
import "github.com/example/siblings/service"
func Run() { service.DoWork() }
`,
		"service/work.go": `package service
func DoWork() {
	item := SiblingItem{}
	_ = item
}
`,
		"service/sibling.go": `package service
type SiblingItem struct {}
`,
		"service/unrelated.go": `package service
func Unrelated() {}
`,
	}

	reader := NewMemoryFileReader(files)
	tracer := NewTracer(reader, Config{IncludeSiblings: true})

	result, err := tracer.Trace(context.Background(), "cmd/main.go")
	if err != nil {
		t.Fatalf("Trace() error = %v", err)
	}

	visitedMap := make(map[string]bool)
	for _, f := range result.Files {
		visitedMap[f.Path] = true
	}

	if !visitedMap["service/sibling.go"] {
		t.Errorf("expected service/sibling.go to be included with IncludeSiblings: true")
	}
	if visitedMap["service/unrelated.go"] {
		t.Errorf("service/unrelated.go should be pruned even with IncludeSiblings: true")
	}
}
