package github

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// commitTarget holds parsed metadata for linking a commit.
type commitTarget struct {
	fullSHA  string
	shortSHA string
	url      string
}

var (
	// protectedPattern matches fenced code blocks, existing markdown links, and raw URLs.
	// We preserve these segments as-is so commit SHAs inside URLs or code blocks aren't corrupted.
	protectedPattern = regexp.MustCompile("(?s)(```[\\s\\S]*?```|\\[[^\\]\\n]*\\]\\([^)\\n]*\\)|https?://[^\\s)\\]]+)")

	// candidateSHAPattern matches potential commit hashes: either inline backticked `[0-9a-fA-F]{7,40}` or bare word boundary \b[0-9a-fA-F]{7,40}\b.
	candidateSHAPattern = regexp.MustCompile("(`[0-9a-fA-F]{7,40}`|\\b[0-9a-fA-F]{7,40}\\b)")
)

// EnsureCommitLinks ensures that any commit hash (short or full) mentioned in the summary
// is formatted as a markdown link pointing directly to the commit page on GitHub:
// [`<short-sha>`](https://github.com/<owner>/<repo>/commit/<sha>)
//
// It safely avoids modifying existing markdown links, URLs, and fenced code blocks.
func EnsureCommitLinks(summary string, repo string, commits []CommitDetail) string {
	cleanRepo := strings.Trim(strings.TrimSpace(repo), "/")
	if summary == "" || cleanRepo == "" || len(commits) == 0 {
		return summary
	}

	// Build target lookup
	targets := make([]commitTarget, 0, len(commits))
	targetMap := make(map[string]commitTarget, len(commits)*2)

	for _, c := range commits {
		sha := strings.TrimSpace(c.SHA)
		if sha == "" {
			continue
		}
		lowerSHA := strings.ToLower(sha)
		lowerShort := strings.ToLower(c.ShortSHA())
		url := fmt.Sprintf("https://github.com/%s/commit/%s", cleanRepo, sha)

		ct := commitTarget{
			fullSHA:  lowerSHA,
			shortSHA: lowerShort,
			url:      url,
		}
		targets = append(targets, ct)
		targetMap[lowerSHA] = ct
		targetMap[lowerShort] = ct
	}

	if len(targets) == 0 {
		return summary
	}

	// Sort targets by SHA length descending so longer SHAs match first
	sort.Slice(targets, func(i, j int) bool {
		return len(targets[i].fullSHA) > len(targets[j].fullSHA)
	})

	// Find protected ranges (fenced code blocks, existing markdown links, raw URLs)
	matches := protectedPattern.FindAllStringIndex(summary, -1)
	if len(matches) == 0 {
		return replaceSHAsInText(summary, targetMap, targets)
	}

	var builder strings.Builder
	lastIdx := 0
	for _, m := range matches {
		start, end := m[0], m[1]
		if start > lastIdx {
			builder.WriteString(replaceSHAsInText(summary[lastIdx:start], targetMap, targets))
		}
		builder.WriteString(summary[start:end])
		lastIdx = end
	}
	if lastIdx < len(summary) {
		builder.WriteString(replaceSHAsInText(summary[lastIdx:], targetMap, targets))
	}

	return builder.String()
}

func replaceSHAsInText(text string, targetMap map[string]commitTarget, targets []commitTarget) string {
	return candidateSHAPattern.ReplaceAllStringFunc(text, func(match string) string {
		rawHex := strings.ToLower(strings.Trim(match, "`"))

		// 1. Direct map lookup
		if target, ok := targetMap[rawHex]; ok {
			return fmt.Sprintf("[`%s`](%s)", target.shortSHA, target.url)
		}

		// 2. Prefix match for SHAs longer than 7 characters
		if len(rawHex) >= 7 {
			for _, target := range targets {
				if strings.HasPrefix(target.fullSHA, rawHex) {
					return fmt.Sprintf("[`%s`](%s)", target.shortSHA, target.url)
				}
			}
		}

		return match
	})
}
