package tracer

import (
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/tools/go/callgraph"
	"golang.org/x/tools/go/callgraph/cha"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

// CallGraphTracer performs compiler-grade static analysis using Go's SSA and CHA
// (Class Hierarchy Analysis) call-graph construction to trace reachability of
// functions, methods, types, constants, and variables from an entry file.
type CallGraphTracer struct {
	rootDir string
	config  Config
}

var _ DependencyTracer = (*CallGraphTracer)(nil)

// NewCallGraphTracer creates a new CallGraphTracer for a local repository directory.
func NewCallGraphTracer(rootDir string, cfg Config) *CallGraphTracer {
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = DefaultMaxBytes
	}
	cleanDir := filepath.Clean(rootDir)
	if cleanDir == "" {
		cleanDir = "."
	}
	return &CallGraphTracer{
		rootDir: cleanDir,
		config:  cfg,
	}
}

// cgQueueItem tracks a call graph node during BFS traversal.
type cgQueueItem struct {
	node  *callgraph.Node
	depth int
	file  string
}

// Trace executes whole-program SSA and CHA static call graph reachability starting from entryFile.
func (t *CallGraphTracer) Trace(ctx context.Context, entryFile string) (*TraceResult, error) {
	absRootDir, err := filepath.Abs(t.rootDir)
	if err != nil {
		return nil, fmt.Errorf("callgraph_tracer: failed to resolve root dir %s: %w", t.rootDir, err)
	}

	cleanEntry := path.Clean(filepath.ToSlash(entryFile))
	cleanEntry = strings.TrimPrefix(cleanEntry, "./")
	cleanEntry = strings.TrimPrefix(cleanEntry, "/")

	absEntry := filepath.Join(absRootDir, filepath.FromSlash(cleanEntry))
	if filepath.IsAbs(entryFile) {
		absEntry = filepath.Clean(entryFile)
		rel, relErr := filepath.Rel(absRootDir, absEntry)
		if relErr == nil && !strings.HasPrefix(rel, "..") {
			cleanEntry = filepath.ToSlash(rel)
		}
	}

	if _, statErr := os.Stat(absEntry); statErr != nil {
		return nil, fmt.Errorf("callgraph_tracer: entry file not found: %s: %w", absEntry, statErr)
	}

	// 1. Load whole program packages
	loadCfg := &packages.Config{
		Mode: packages.NeedName |
			packages.NeedFiles |
			packages.NeedCompiledGoFiles |
			packages.NeedImports |
			packages.NeedDeps |
			packages.NeedTypes |
			packages.NeedSyntax |
			packages.NeedTypesInfo |
			packages.NeedModule,
		Dir:     absRootDir,
		Context: ctx,
		Tests:   t.config.IncludeTests,
	}

	pkgs, err := packages.Load(loadCfg, "./...")
	if err != nil {
		return nil, fmt.Errorf("callgraph_tracer: packages.Load failed: %w", err)
	}
	if len(pkgs) == 0 {
		return nil, fmt.Errorf("callgraph_tracer: no Go packages found in %s", absRootDir)
	}

	// Determine module path
	var modPath string
	for _, p := range pkgs {
		if p.Module != nil && p.Module.Path != "" {
			modPath = p.Module.Path
			break
		}
	}
	if modPath == "" {
		// Fallback to go.mod reading
		lr, rErr := NewLocalFileReader(absRootDir)
		if rErr == nil {
			modPath, _ = FindModulePath(ctx, lr)
		}
	}

	// Map packages for rapid lookup by PkgPath
	pkgByPath := make(map[string]*packages.Package, len(pkgs))
	allProjectFiles := make(map[string]bool)
	for _, p := range pkgs {
		pkgByPath[p.PkgPath] = p
		for _, f := range p.GoFiles {
			if strings.HasPrefix(f, absRootDir) {
				rel := t.toRelPath(absRootDir, f)
				if t.shouldIncludeFile(rel) {
					allProjectFiles[rel] = true
				}
			}
		}
	}

	// 2. Build SSA Program and CHA Call Graph
	prog, _ := ssautil.AllPackages(pkgs, ssa.SanityCheckFunctions)
	prog.Build()

	cg := cha.CallGraph(prog)
	cg.DeleteSyntheticNodes()

	result := &TraceResult{
		RootFile:   cleanEntry,
		ModulePath: modPath,
		CallGraph:  make(map[string][]string),
	}

	// 3. Find Entry Functions and Declarations in cleanEntry
	var entryNodes []*callgraph.Node
	visitedFuncs := make(map[*ssa.Function]bool)
	visitedFiles := make(map[string]bool)
	fileDepth := make(map[string]int)
	fileSymbols := make(map[string]map[string]bool)
	callEdges := make(map[string]map[string]bool)

	recordFile := func(relPath string, depth int) {
		if relPath == "" || !t.shouldIncludeFile(relPath) {
			return
		}
		visitedFiles[relPath] = true
		if d, exists := fileDepth[relPath]; !exists || depth < d {
			fileDepth[relPath] = depth
		}
		if fileSymbols[relPath] == nil {
			fileSymbols[relPath] = make(map[string]bool)
		}
	}

	recordSymbol := func(relPath, symbol string) {
		if relPath == "" || symbol == "" || !t.shouldIncludeFile(relPath) {
			return
		}
		if fileSymbols[relPath] == nil {
			fileSymbols[relPath] = make(map[string]bool)
		}
		fileSymbols[relPath][symbol] = true
	}

	recordEdge := func(caller, callee string) {
		if caller == "" || callee == "" || caller == callee {
			return
		}
		if !t.shouldIncludeFile(caller) || !t.shouldIncludeFile(callee) {
			return
		}
		if callEdges[caller] == nil {
			callEdges[caller] = make(map[string]bool)
		}
		callEdges[caller][callee] = true
	}

	recordFile(cleanEntry, 0)

	// Collect entry nodes from SSA functions declared in absEntry
	for fn, node := range cg.Nodes {
		if fn == nil || fn.Pos() == token.NoPos {
			continue
		}
		pos := prog.Fset.Position(fn.Pos())
		if pos.IsValid() && (pos.Filename == absEntry || filepath.Clean(pos.Filename) == absEntry) {
			entryNodes = append(entryNodes, node)
			visitedFuncs[fn] = true
			recordSymbol(cleanEntry, fn.Name())
		}
	}

	// 4. AST Type and Identifier Inspector for non-call dependencies
	inspectASTForReferences := func(callerFile string, currDepth int, syn ast.Node, pkgPath string) {
		if syn == nil {
			return
		}
		pPkg := pkgByPath[pkgPath]
		if pPkg == nil || pPkg.TypesInfo == nil {
			return
		}

		ast.Inspect(syn, func(n ast.Node) bool {
			ident, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			obj := pPkg.TypesInfo.Uses[ident]
			if obj != nil && obj.Pos().IsValid() {
				pos := prog.Fset.Position(obj.Pos())
				if pos.IsValid() && strings.HasPrefix(pos.Filename, absRootDir) {
					targetRel := t.toRelPath(absRootDir, pos.Filename)
					if targetRel != "" && t.shouldIncludeFile(targetRel) {
						// Found referenced type, const, var, or func
						targetDepth := currDepth + 1
						if path.Dir(targetRel) == path.Dir(callerFile) {
							targetDepth = currDepth
						}
						recordFile(targetRel, targetDepth)
						recordSymbol(targetRel, obj.Name())
						recordEdge(callerFile, targetRel)
					}
				}
			}
			return true
		})
	}

	// Also inspect entry file's AST directly to catch top-level vars, types, and consts
	for _, p := range pkgs {
		for _, f := range p.Syntax {
			pos := prog.Fset.Position(f.Pos())
			if pos.IsValid() && (pos.Filename == absEntry || filepath.Clean(pos.Filename) == absEntry) {
				inspectASTForReferences(cleanEntry, 0, f, p.PkgPath)
			}
		}
	}

	// 5. BFS Traversal of Call Graph and Referenced Types
	queue := make([]cgQueueItem, 0, len(entryNodes))
	for _, n := range entryNodes {
		queue = append(queue, cgQueueItem{node: n, depth: 0, file: cleanEntry})
		if n.Func != nil && n.Func.Pkg != nil && n.Func.Pkg.Pkg != nil {
			inspectASTForReferences(cleanEntry, 0, n.Func.Syntax(), n.Func.Pkg.Pkg.Path())
		}
	}

	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]

		if t.config.MaxDepth > 0 && curr.depth >= t.config.MaxDepth {
			continue
		}

		for _, edge := range curr.node.Out {
			callee := edge.Callee
			if callee == nil || callee.Func == nil || callee.Func.Pkg == nil || callee.Func.Pkg.Pkg == nil {
				continue
			}

			// Filter to internal module functions only
			calleePkgPath := callee.Func.Pkg.Pkg.Path()
			if !t.isInternalImport(modPath, calleePkgPath) {
				continue
			}

			calleePos := prog.Fset.Position(callee.Func.Pos())
			if !calleePos.IsValid() || !strings.HasPrefix(calleePos.Filename, absRootDir) {
				continue
			}

			calleeFile := t.toRelPath(absRootDir, calleePos.Filename)
			if calleeFile == "" || !t.shouldIncludeFile(calleeFile) {
				continue
			}

			nextDepth := curr.depth + 1
			recordFile(calleeFile, nextDepth)
			recordSymbol(calleeFile, callee.Func.Name())
			recordEdge(curr.file, calleeFile)

			if !visitedFuncs[callee.Func] {
				visitedFuncs[callee.Func] = true
				// Inspect callee function's AST for referenced types, consts, vars
				inspectASTForReferences(calleeFile, nextDepth, callee.Func.Syntax(), calleePkgPath)
				queue = append(queue, cgQueueItem{
					node:  callee,
					depth: nextDepth,
					file:  calleeFile,
				})
			}
		}
	}

	// 6. Build Sorted FileInfo Slice and Respect MaxBytes
	var sortedRelFiles []string
	for rf := range visitedFiles {
		if rf != cleanEntry {
			sortedRelFiles = append(sortedRelFiles, rf)
		}
	}
	sort.Slice(sortedRelFiles, func(i, j int) bool {
		di, dj := fileDepth[sortedRelFiles[i]], fileDepth[sortedRelFiles[j]]
		if di != dj {
			return di < dj
		}
		return sortedRelFiles[i] < sortedRelFiles[j]
	})

	orderedFiles := append([]string{cleanEntry}, sortedRelFiles...)

	var files []FileInfo
	var totalBytes int64

	for _, rf := range orderedFiles {
		fullPath := filepath.Join(absRootDir, filepath.FromSlash(rf))
		contentBytes, readErr := os.ReadFile(fullPath)
		if readErr != nil {
			continue
		}

		fileSize := int64(len(contentBytes))
		if len(files) > 0 && totalBytes+fileSize > t.config.MaxBytes {
			// Budget exceeded for downstream files
			break
		}

		totalBytes += fileSize

		var syms []string
		for s := range fileSymbols[rf] {
			syms = append(syms, s)
		}
		sort.Strings(syms)

		pkgName := t.detectPackageName(pkgs, rf, absRootDir)
		internalImps := t.detectInternalImports(pkgs, rf, absRootDir, modPath)

		files = append(files, FileInfo{
			Path:        rf,
			PackageName: pkgName,
			PackageDir:  path.Dir(rf),
			Content:     string(contentBytes),
			Size:        fileSize,
			Depth:       fileDepth[rf],
			Imports:     internalImps,
			UsedSymbols: syms,
		})
	}

	result.Files = files
	result.TotalBytes = totalBytes

	// Build final call graph
	for caller, callees := range callEdges {
		var list []string
		for c := range callees {
			list = append(list, c)
		}
		sort.Strings(list)
		result.CallGraph[caller] = list
	}

	// 7. Calculate Skipped/Pruned Files
	for pf := range allProjectFiles {
		if !visitedFiles[pf] {
			result.SkippedFiles = append(result.SkippedFiles, pf)
		}
	}
	sort.Strings(result.SkippedFiles)

	return result, nil
}

// toRelPath converts an absolute OS path to a slash-separated relative path from absRootDir.
func (t *CallGraphTracer) toRelPath(absRootDir, absPath string) string {
	rel, err := filepath.Rel(absRootDir, absPath)
	if err != nil {
		return ""
	}
	return path.Clean(filepath.ToSlash(rel))
}

// shouldIncludeFile filters out test files if IncludeTests is false.
func (t *CallGraphTracer) shouldIncludeFile(relFile string) bool {
	if !strings.HasSuffix(relFile, ".go") {
		return false
	}
	if !t.config.IncludeTests && strings.HasSuffix(relFile, "_test.go") {
		return false
	}
	return true
}

// isInternalImport returns true if importPath belongs to the current module.
func (t *CallGraphTracer) isInternalImport(modulePath, importPath string) bool {
	if modulePath == "" {
		return true
	}
	if importPath == modulePath {
		return true
	}
	return strings.HasPrefix(importPath, modulePath+"/")
}

// detectPackageName finds the package name for relFile from loaded packages.
func (t *CallGraphTracer) detectPackageName(pkgs []*packages.Package, relFile, absRootDir string) string {
	absTarget := filepath.Join(absRootDir, filepath.FromSlash(relFile))
	for _, p := range pkgs {
		for _, f := range p.GoFiles {
			if f == absTarget || filepath.Clean(f) == absTarget {
				return p.Name
			}
		}
	}
	return ""
}

// detectInternalImports extracts sorted internal module imports for relFile.
func (t *CallGraphTracer) detectInternalImports(pkgs []*packages.Package, relFile, absRootDir, modPath string) []string {
	absTarget := filepath.Join(absRootDir, filepath.FromSlash(relFile))
	var imports []string
	seen := make(map[string]bool)

	for _, p := range pkgs {
		for i, f := range p.GoFiles {
			if f == absTarget || filepath.Clean(f) == absTarget {
				if i < len(p.Syntax) {
					astFile := p.Syntax[i]
					for _, imp := range astFile.Imports {
						val := strings.Trim(imp.Path.Value, `"`)
						if t.isInternalImport(modPath, val) && !seen[val] {
							seen[val] = true
							imports = append(imports, val)
						}
					}
				}
			}
		}
	}
	sort.Strings(imports)
	return imports
}
