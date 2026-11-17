package tracer

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrNoModuleDecl is returned when go.mod exists but contains no valid module declaration.
var ErrNoModuleDecl = errors.New("no module declaration found in go.mod")

// ParseGoModModule extracts the module path declared in a go.mod file content.
// Handles inline comments, quotes, and standard whitespace.
func ParseGoModModule(content string) (string, error) {
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		// Strip inline and line comments
		if idx := strings.Index(line, "//"); idx != -1 {
			line = strings.TrimSpace(line[:idx])
		}

		if line == "" {
			continue
		}

		// Look for "module <path>"
		if strings.HasPrefix(line, "module") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && fields[0] == "module" {
				modPath := fields[1]
				// If quoted string (e.g. `module "github.com/foo/bar"`), unquote it
				if strings.HasPrefix(modPath, "\"") || strings.HasPrefix(modPath, "`") {
					unquoted, err := strconv.Unquote(modPath)
					if err == nil {
						return unquoted, nil
					}
				}
				return modPath, nil
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("error reading go.mod: %w", err)
	}

	return "", ErrNoModuleDecl
}

// FindModulePath searches for go.mod using the reader and returns the parsed module path.
func FindModulePath(ctx context.Context, reader FileReader) (string, error) {
	content, err := reader.ReadFile(ctx, "go.mod")
	if err != nil {
		return "", fmt.Errorf("failed to locate go.mod: %w", err)
	}

	modPath, err := ParseGoModModule(content)
	if err != nil {
		return "", fmt.Errorf("failed to parse go.mod: %w", err)
	}

	return modPath, nil
}
