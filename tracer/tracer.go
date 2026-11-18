package tracer

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// DefaultMaxBytes defines the default byte budget (~500 KB, ~125k tokens).
const DefaultMaxBytes int64 = 500 * 1024

// FileInfo represents a source file resolved during the dependency trace.
type FileInfo struct {
	Path        string   `json:"path"`
	PackageName string   `json:"packageName"`
	PackageDir  string   `json:"packageDir"`
	Content     string   `json:"content"`
	Size        int64    `json:"size"`
	Depth       int      `json:"depth"`
	Imports     []string `json:"imports"`
	UsedSymbols []string `json:"usedSymbols,omitempty"`
}

// TraceResult encapsulates the holistic slice of files and their dependency relationship.
type TraceResult struct {
	RootFile     string              `json:"rootFile"`
	ModulePath   string              `json:"modulePath"`
	Files        []FileInfo          `json:"files"`
	TotalBytes   int64               `json:"totalBytes"`
	CallGraph    map[string][]string `json:"callGraph"`    // callerFilePath -> []calleeFilePaths
	SkippedFiles []string            `json:"skippedFiles"` // files evaluated but pruned
}

// Config configures the AST dependency tracer.
type Config struct {
	MaxDepth        int   // Maximum transitive depth (0 or negative = unlimited)
	MaxBytes        int64 // Maximum total byte budget (0 defaults to DefaultMaxBytes)
	IncludeTests    bool  // Whether to include *_test.go files (default false)
	IncludeSiblings bool  // Whether to include intra-package sibling files (default false: strictly match imported symbols)
}

// DependencyTracer defines the interface for tracing connected source dependencies from an entry file.
type DependencyTracer interface {
	Trace(ctx context.Context, entryFile string) (*TraceResult, error)
}

// Tracer orchestrates symbol-aware transitive dependency slicing.
type Tracer struct {
	reader FileReader
	config Config
}

var _ DependencyTracer = (*Tracer)(nil)

// NewTracer creates a new Tracer instance with the provided reader and configuration.
func NewTracer(reader FileReader, cfg Config) *Tracer {
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = DefaultMaxBytes
	}
	return &Tracer{
		reader: reader,
		config: cfg,
	}
}

// queueItem tracks a file waiting to be processed for its own dependencies.
type queueItem struct {
	filePath string
	depth    int
}

// Trace executes transitive symbol-aware dependency resolution starting from entryFile.
func (t *Tracer) Trace(ctx context.Context, entryFile string) (*TraceResult, error) {
	cleanEntry := path.Clean(filepath.ToSlash(entryFile))
	cleanEntry = strings.TrimPrefix(cleanEntry, "./")
	cleanEntry = strings.TrimPrefix(cleanEntry, "/")

	// 1. Detect module path from go.mod
	modPath, err := FindModulePath(ctx, t.reader)
	if err != nil {
		return nil, fmt.Errorf("tracer: %w", err)
	}

	// 2. Read and parse root entry file
	content, err := t.reader.ReadFile(ctx, cleanEntry)
	if err != nil {
		return nil, fmt.Errorf("tracer: failed to read entry file %s: %w", cleanEntry, err)
	}

	rootSymbols, err := ParseGoSource(cleanEntry, content)
	if err != nil {
		return nil, fmt.Errorf("tracer: failed to parse entry file %s: %w", cleanEntry, err)
	}

	result := &TraceResult{
		RootFile:   cleanEntry,
		ModulePath: modPath,
		CallGraph:  make(map[string][]string),
	}

	visitedFiles := make(map[string]bool)
	visitedFiles[cleanEntry] = true

	// Cache of parsed file symbols across the project to prevent re-reading/re-parsing
	parsedCache := make(map[string]*FileSymbols)
	fileContentCache := make(map[string]string)

	parsedCache[cleanEntry] = rootSymbols
	fileContentCache[cleanEntry] = content

	var files []FileInfo
	var totalBytes int64

	rootImports := make([]string, 0, len(rootSymbols.ImportedPackages))
	for _, imp := range rootSymbols.ImportedPackages {
		if t.isInternalImport(modPath, imp) {
			rootImports = append(rootImports, imp)
		}
	}
	sort.Strings(rootImports)

	files = append(files, FileInfo{
		Path:        cleanEntry,
		PackageName: rootSymbols.PackageName,
		PackageDir:  path.Dir(cleanEntry),
		Content:     content,
		Size:        int64(len(content)),
		Depth:       0,
		Imports:     rootImports,
	})
	totalBytes += int64(len(content))

	// Queue for BFS transitive traversal
	queue := []queueItem{{filePath: cleanEntry, depth: 0}}
	skippedSet := make(map[string]bool)

	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]

		if t.config.MaxDepth > 0 && curr.depth >= t.config.MaxDepth {
			continue
		}

		currSymbols := parsedCache[curr.filePath]
		currDir := path.Dir(curr.filePath)
		if currDir == "." {
			currDir = ""
		}

		// A. Check Intra-Package (Sibling) Dependencies (Opt-in only)
		// When IncludeSiblings is true, inspect sibling files in the same package directory for unresolved identifiers
		if t.config.IncludeSiblings && len(currSymbols.UnresolvedIdents) > 0 {
			siblingFiles, err := t.listGoFiles(ctx, currDir)
			if err == nil {
				for _, sib := range siblingFiles {
					if visitedFiles[sib] {
						continue
					}

					sibSymbols, sibContent, err := t.getOrParseFile(ctx, sib, parsedCache, fileContentCache)
					if err != nil {
						continue
					}

					// Verify same package clause
					if sibSymbols.PackageName != currSymbols.PackageName {
						continue
					}

					// Check if sibling declares any of the unresolved identifiers
					matchedSymbols := t.findMatchingSymbols(currSymbols.UnresolvedIdents, sibSymbols.DeclaredSymbols)
					if len(matchedSymbols) > 0 {
						if totalBytes+int64(len(sibContent)) > t.config.MaxBytes {
							break
						}

						visitedFiles[sib] = true
						totalBytes += int64(len(sibContent))

						sibImports := t.extractInternalImports(modPath, sibSymbols)
						files = append(files, FileInfo{
							Path:        sib,
							PackageName: sibSymbols.PackageName,
							PackageDir:  currDir,
							Content:     sibContent,
							Size:        int64(len(sibContent)),
							Depth:       curr.depth,
							Imports:     sibImports,
							UsedSymbols: matchedSymbols,
						})

						result.CallGraph[curr.filePath] = append(result.CallGraph[curr.filePath], sib)
						queue = append(queue, queueItem{filePath: sib, depth: curr.depth})
					} else {
						skippedSet[sib] = true
					}
				}
			}
		}

		// B. Check Inter-Package (External Internal) Dependencies
		for importPath, neededSymbols := range currSymbols.UsedExternalSymbols {
			if !t.isInternalImport(modPath, importPath) {
				continue
			}

			targetRelDir := t.importPathToRelDir(modPath, importPath)
			targetFiles, err := t.listGoFiles(ctx, targetRelDir)
			if err != nil {
				continue
			}

			for _, targetFile := range targetFiles {
				if visitedFiles[targetFile] {
					continue
				}

				targetSymbols, targetContent, err := t.getOrParseFile(ctx, targetFile, parsedCache, fileContentCache)
				if err != nil {
					continue
				}

				// Check if this file defines any of the needed symbols for this package import
				matchedSymbols := t.findMatchingSymbols(neededSymbols, targetSymbols.DeclaredSymbols)
				if len(matchedSymbols) > 0 {
					if totalBytes+int64(len(targetContent)) > t.config.MaxBytes {
						break
					}

					visitedFiles[targetFile] = true
					totalBytes += int64(len(targetContent))

					targetImports := t.extractInternalImports(modPath, targetSymbols)
					files = append(files, FileInfo{
						Path:        targetFile,
						PackageName: targetSymbols.PackageName,
						PackageDir:  targetRelDir,
						Content:     targetContent,
						Size:        int64(len(targetContent)),
						Depth:       curr.depth + 1,
						Imports:     targetImports,
						UsedSymbols: matchedSymbols,
					})

					result.CallGraph[curr.filePath] = append(result.CallGraph[curr.filePath], targetFile)
					queue = append(queue, queueItem{filePath: targetFile, depth: curr.depth + 1})
				} else {
					skippedSet[targetFile] = true
				}
			}
		}
	}

	result.Files = files
	result.TotalBytes = totalBytes

	// Record skipped files that were never visited
	for s := range skippedSet {
		if !visitedFiles[s] {
			result.SkippedFiles = append(result.SkippedFiles, s)
		}
	}
	sort.Strings(result.SkippedFiles)

	return result, nil
}

// isInternalImport returns true if importPath belongs to the current module.
func (t *Tracer) isInternalImport(modulePath, importPath string) bool {
	if importPath == modulePath {
		return true
	}
	return strings.HasPrefix(importPath, modulePath+"/")
}

// importPathToRelDir converts a module-relative import path to a directory path.
func (t *Tracer) importPathToRelDir(modulePath, importPath string) string {
	if importPath == modulePath {
		return ""
	}
	rel := strings.TrimPrefix(importPath, modulePath+"/")
	return path.Clean(filepath.ToSlash(rel))
}

// listGoFiles lists all candidate .go files in relDir, respecting test file filters.
func (t *Tracer) listGoFiles(ctx context.Context, relDir string) ([]string, error) {
	allFiles, err := t.reader.ListFiles(ctx, relDir)
	if err != nil {
		return nil, err
	}

	var goFiles []string
	for _, f := range allFiles {
		clean := path.Clean(filepath.ToSlash(f))
		if !strings.HasSuffix(clean, ".go") {
			continue
		}
		if !t.config.IncludeTests && strings.HasSuffix(clean, "_test.go") {
			continue
		}
		goFiles = append(goFiles, clean)
	}
	sort.Strings(goFiles)
	return goFiles, nil
}

// getOrParseFile retrieves file symbols and content from cache, or parses and caches them.
func (t *Tracer) getOrParseFile(
	ctx context.Context,
	filePath string,
	parsedCache map[string]*FileSymbols,
	contentCache map[string]string,
) (*FileSymbols, string, error) {
	if sym, ok := parsedCache[filePath]; ok {
		return sym, contentCache[filePath], nil
	}

	content, err := t.reader.ReadFile(ctx, filePath)
	if err != nil {
		return nil, "", err
	}

	sym, err := ParseGoSource(filePath, content)
	if err != nil {
		return nil, "", err
	}

	parsedCache[filePath] = sym
	contentCache[filePath] = content
	return sym, content, nil
}

// findMatchingSymbols checks which queried symbols are present in declared symbols.
func (t *Tracer) findMatchingSymbols(needed map[string]bool, declared map[string]bool) []string {
	var matches []string
	for sym := range needed {
		if declared[sym] {
			matches = append(matches, sym)
		}
	}
	sort.Strings(matches)
	return matches
}

// extractInternalImports returns sorted list of internal module import paths from file symbols.
func (t *Tracer) extractInternalImports(modulePath string, sym *FileSymbols) []string {
	var imps []string
	for _, imp := range sym.ImportedPackages {
		if t.isInternalImport(modulePath, imp) {
			imps = append(imps, imp)
		}
	}
	sort.Strings(imps)
	return imps
}
