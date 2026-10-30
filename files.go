package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ResolveUniqueFilePath checks if a file already exists at targetPath.
// If it does, it appends an incrementing counter (_1, _2, etc.) before the extension
// to prevent overwriting existing reports.
func ResolveUniqueFilePath(targetPath string) string {
	cleanPath := filepath.Clean(targetPath)
	if _, err := os.Stat(cleanPath); errors.Is(err, os.ErrNotExist) {
		return cleanPath
	}

	dir := filepath.Dir(cleanPath)
	ext := filepath.Ext(cleanPath)
	name := strings.TrimSuffix(filepath.Base(cleanPath), ext)

	for i := 1; ; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s_%d%s", name, i, ext))
		if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate
		}
	}
}

// DefaultMaxTextBytes defines the maximum total text size in bytes (~500 KB, ~125k tokens)
// ingested for direct file/directory analysis to prevent context window bloat and latency spikes.
const DefaultMaxTextBytes int64 = 500 * 1024

// FormatBytes formats byte counts into human-readable strings (e.g. 512 B, 28.4 KB, 1.2 MB).
func FormatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

// SourceFile represents a single text/code file ingested for LLM analysis.
type SourceFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Size    int64  `json:"size"`
}

// ignoredDirs contains folder names skipped during directory tree walks.
var ignoredDirs = map[string]bool{
	".git":         true,
	".github":      false, // allow inspecting github workflows if needed
	"node_modules": true,
	"vendor":       true,
	".cache":       true,
	".genkit":      true,
	"dist":         true,
	"build":        true,
	"bin":          true,
	".idea":        true,
	".vscode":      true,
	"report":       true,
	"reports":      true,
	"__pycache__":  true,
	".next":        true,
	".turbo":       true,
	".gradle":      true,
}

// ignoredExtensions contains file extensions for binary, media, or archive files.
var ignoredExtensions = map[string]bool{
	".exe":   true,
	".bin":   true,
	".dll":   true,
	".so":    true,
	".dylib": true,
	".png":   true,
	".jpg":   true,
	".jpeg":  true,
	".gif":   true,
	".ico":   true,
	".svg":   true,
	".webp":  true,
	".pdf":   true,
	".zip":   true,
	".tar":   true,
	".gz":    true,
	".7z":    true,
	".mp4":   true,
	".mp3":   true,
	".wav":   true,
	".wasm":  true,
	".pyc":   true,
	".o":     true,
	".a":     true,
}

// ignoredFileNames contains lockfiles or generated files skipped to avoid prompt clutter.
var ignoredFileNames = map[string]bool{
	"go.sum":             true,
	"package-lock.json":  true,
	"yarn.lock":          true,
	"pnpm-lock.yaml":     true,
	"cargo.lock":         true,
	"gemfile.lock":       true,
	"poetry.lock":        true,
	"composer.lock":      true,
	".ds_store":          true,
}

// isBinary inspects the first 1024 bytes for a null byte (0x00) to identify binary files.
func isBinary(data []byte) bool {
	sample := data
	if len(sample) > 1024 {
		sample = sample[:1024]
	}
	return bytes.IndexByte(sample, 0) != -1
}

// isIgnoredFile returns true if the file is a known lockfile or binary extension.
func isIgnoredFile(name string) bool {
	lowerName := strings.ToLower(name)
	if ignoredFileNames[lowerName] {
		return true
	}
	ext := strings.ToLower(filepath.Ext(lowerName))
	return ignoredExtensions[ext]
}

// CollectSourceFiles reads one or more files or directory paths up to maxBytes.
// It returns the collected files, a representative target name (e.g. folder or file basename), and any error.
func CollectSourceFiles(pathInput string, maxBytes ...int64) ([]SourceFile, string, error) {
	budget := DefaultMaxTextBytes
	if len(maxBytes) > 0 && maxBytes[0] > 0 {
		budget = maxBytes[0]
	}

	trimmed := strings.TrimSpace(pathInput)
	if trimmed == "" {
		return nil, "", fmt.Errorf("path input cannot be empty")
	}

	// Split comma-separated paths if present
	var rawPaths []string
	if strings.Contains(trimmed, ",") {
		parts := strings.Split(trimmed, ",")
		for _, p := range parts {
			if s := strings.TrimSpace(p); s != "" {
				rawPaths = append(rawPaths, s)
			}
		}
	} else {
		rawPaths = []string{trimmed}
	}

	// Expand paths and resolve globs
	var resolvedPaths []string
	for _, p := range rawPaths {
		expanded, err := ExpandPath(p)
		if err != nil {
			return nil, "", fmt.Errorf("invalid path %q: %w", p, err)
		}

		if strings.ContainsAny(expanded, "*?[") {
			matches, err := filepath.Glob(expanded)
			if err != nil {
				return nil, "", fmt.Errorf("invalid glob pattern %q: %w", expanded, err)
			}
			resolvedPaths = append(resolvedPaths, matches...)
		} else {
			resolvedPaths = append(resolvedPaths, expanded)
		}
	}

	if len(resolvedPaths) == 0 {
		return nil, "", fmt.Errorf("no files found matching path %q", pathInput)
	}

	var totalBytes int64
	var collected []SourceFile
	seenPaths := make(map[string]bool)

	for _, itemPath := range resolvedPaths {
		info, err := os.Stat(itemPath)
		if err != nil {
			return nil, "", fmt.Errorf("cannot access path %q: %w", itemPath, err)
		}

		if info.IsDir() {
			walkErr := filepath.WalkDir(itemPath, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() {
					dirName := strings.ToLower(d.Name())
					if ignoredDirs[dirName] {
						return filepath.SkipDir
					}
					return nil
				}

				if isIgnoredFile(d.Name()) {
					return nil
				}

				cleanPath := filepath.Clean(path)
				if seenPaths[cleanPath] {
					return nil
				}

				fileInfo, err := d.Info()
				if err != nil {
					return nil
				}
				// Skip files larger than total remaining budget immediately
				if fileInfo.Size() > budget && len(collected) > 0 {
					return nil
				}

				data, err := os.ReadFile(cleanPath)
				if err != nil {
					return nil
				}

				if isBinary(data) {
					return nil
				}

				// Check budget
				if totalBytes+int64(len(data)) > budget && len(collected) > 0 {
					// Stop adding more files once budget is reached
					return filepath.SkipAll
				}

				seenPaths[cleanPath] = true
				relPath := cleanPath
				if rel, relErr := filepath.Rel(itemPath, cleanPath); relErr == nil && !strings.HasPrefix(rel, "..") {
					relPath = filepath.Join(filepath.Base(itemPath), rel)
				}

				collected = append(collected, SourceFile{
					Path:    relPath,
					Content: string(data),
					Size:    int64(len(data)),
				})
				totalBytes += int64(len(data))

				if totalBytes >= budget {
					return filepath.SkipAll
				}
				return nil
			})
			if walkErr != nil && walkErr != filepath.SkipAll {
				return nil, "", fmt.Errorf("error reading directory %q: %w", itemPath, walkErr)
			}
		} else {
			// Single file
			cleanPath := filepath.Clean(itemPath)
			if seenPaths[cleanPath] {
				continue
			}

			if isIgnoredFile(info.Name()) {
				continue
			}

			data, err := os.ReadFile(cleanPath)
			if err != nil {
				return nil, "", fmt.Errorf("failed to read file %q: %w", cleanPath, err)
			}

			if isBinary(data) {
				return nil, "", fmt.Errorf("file %q appears to be a binary file, skipping", cleanPath)
			}

			if totalBytes+int64(len(data)) > budget && len(collected) > 0 {
				break
			}

			seenPaths[cleanPath] = true
			collected = append(collected, SourceFile{
				Path:    cleanPath,
				Content: string(data),
				Size:    int64(len(data)),
			})
			totalBytes += int64(len(data))
		}

		if totalBytes >= budget {
			break
		}
	}

	if len(collected) == 0 {
		return nil, "", fmt.Errorf("no supported text or source files found in %q", pathInput)
	}

	targetName := determineTargetName(resolvedPaths, collected)
	return collected, targetName, nil
}

// determineTargetName extracts a clean slug representing the analyzed target.
func determineTargetName(resolvedPaths []string, collected []SourceFile) string {
	if len(resolvedPaths) == 1 {
		base := filepath.Base(resolvedPaths[0])
		if base == "." || base == "/" || base == "" {
			if cwd, err := os.Getwd(); err == nil {
				return filepath.Base(cwd)
			}
			return "project"
		}
		// Strip extension if it's a single file
		ext := filepath.Ext(base)
		if ext != "" {
			return strings.TrimSuffix(base, ext)
		}
		return base
	}

	// Multiple files: check if they share a common directory
	if len(collected) > 0 {
		dir := filepath.Dir(collected[0].Path)
		if dir != "" && dir != "." && dir != "/" {
			return filepath.Base(dir)
		}
	}
	return "components"
}
