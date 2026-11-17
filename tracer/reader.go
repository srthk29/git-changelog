package tracer

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// FileReader defines an abstract interface for reading files and inspecting directory
// contents across local filesystems, memory buffers (for tests), and remote GitHub repos.
type FileReader interface {
	// ReadFile reads the full content of a file located at the given relative path.
	ReadFile(ctx context.Context, relPath string) (string, error)

	// ListFiles returns relative paths of all files directly located within the given directory.
	ListFiles(ctx context.Context, relDir string) ([]string, error)
}

// LocalFileReader implements FileReader backed by the local filesystem rooted at RootDir.
type LocalFileReader struct {
	RootDir string
}

// NewLocalFileReader creates a LocalFileReader targeting the specified root directory.
func NewLocalFileReader(rootDir string) (*LocalFileReader, error) {
	cleanRoot := filepath.Clean(rootDir)
	info, err := os.Stat(cleanRoot)
	if err != nil {
		return nil, fmt.Errorf("local reader root error: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("local reader root is not a directory: %s", cleanRoot)
	}
	return &LocalFileReader{RootDir: cleanRoot}, nil
}

// ReadFile reads a file from the local root directory.
func (l *LocalFileReader) ReadFile(ctx context.Context, relPath string) (string, error) {
	cleanRel := filepath.Clean(filepath.FromSlash(relPath))
	fullPath := filepath.Join(l.RootDir, cleanRel)

	data, err := os.ReadFile(fullPath)
	if err != nil {
		return "", fmt.Errorf("failed to read file %s: %w", relPath, err)
	}
	return string(data), nil
}

// ListFiles lists all files located directly inside relDir.
func (l *LocalFileReader) ListFiles(ctx context.Context, relDir string) ([]string, error) {
	cleanRel := filepath.Clean(filepath.FromSlash(relDir))
	if cleanRel == "." {
		cleanRel = ""
	}
	fullDir := filepath.Join(l.RootDir, cleanRel)

	entries, err := os.ReadDir(fullDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to list directory %s: %w", relDir, err)
	}

	var files []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		p := path.Join(filepath.ToSlash(cleanRel), entry.Name())
		files = append(files, p)
	}
	return files, nil
}

// MemoryFileReader is an in-memory implementation of FileReader primarily used for testing.
type MemoryFileReader struct {
	Files map[string]string
}

// NewMemoryFileReader creates a new MemoryFileReader with the provided file map.
func NewMemoryFileReader(files map[string]string) *MemoryFileReader {
	normalized := make(map[string]string, len(files))
	for k, v := range files {
		clean := path.Clean(filepath.ToSlash(k))
		clean = strings.TrimPrefix(clean, "./")
		clean = strings.TrimPrefix(clean, "/")
		normalized[clean] = v
	}
	return &MemoryFileReader{Files: normalized}
}

// ReadFile retrieves file content from the in-memory map.
func (m *MemoryFileReader) ReadFile(ctx context.Context, relPath string) (string, error) {
	clean := path.Clean(filepath.ToSlash(relPath))
	clean = strings.TrimPrefix(clean, "./")
	clean = strings.TrimPrefix(clean, "/")

	content, ok := m.Files[clean]
	if !ok {
		return "", fmt.Errorf("%w: %s", fs.ErrNotExist, relPath)
	}
	return content, nil
}

// ListFiles returns all files directly contained in relDir from the in-memory map.
func (m *MemoryFileReader) ListFiles(ctx context.Context, relDir string) ([]string, error) {
	cleanDir := path.Clean(filepath.ToSlash(relDir))
	cleanDir = strings.TrimPrefix(cleanDir, "./")
	cleanDir = strings.TrimPrefix(cleanDir, "/")
	if cleanDir == "." {
		cleanDir = ""
	}

	var results []string
	for filePath := range m.Files {
		fileDir := path.Dir(filePath)
		if fileDir == "." {
			fileDir = ""
		}

		if fileDir == cleanDir {
			results = append(results, filePath)
		}
	}
	return results, nil
}
