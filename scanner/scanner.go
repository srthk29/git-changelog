package scanner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strings"

	"github.com/srthk29/git-changelog/github"
)

// DetectedSecret represents a single sensitive credential or API key found during scanning.
type DetectedSecret struct {
	RuleID      string  `json:"RuleID"`
	Description string  `json:"Description"`
	Secret      string  `json:"Secret"`
	Match       string  `json:"Match"`
	File        string  `json:"File"`
	CommitSHA   string  `json:"Commit"`
	StartLine   int     `json:"StartLine"`
	EndLine     int     `json:"EndLine"`
	Entropy     float64 `json:"Entropy"`
}

// LeakAudit provides safe, masked metadata about a detected secret for logging and audit logs.
type LeakAudit struct {
	RuleID       string `json:"ruleId"`
	Description  string `json:"description"`
	CommitSHA    string `json:"commitSha,omitempty"`
	Filename     string `json:"filename,omitempty"`
	Line         int    `json:"line,omitempty"`
	MaskedSecret string `json:"maskedSecret"`
}

// ScanResult aggregates the findings of a secret scanning pass across all commits.
type ScanResult struct {
	TotalLeaks int          `json:"totalLeaks"`
	Leaks      []DetectedSecret `json:"leaks"`
	Audits     []LeakAudit  `json:"audits"`
}

// SecretScanner defines the contract for scanning and sanitizing git change logs before LLM processing.
type SecretScanner interface {
	// ScanAndSanitize scans commit messages and diffs for secrets, redacts any detected secrets,
	// and returns sanitized commits along with detailed audit metadata.
	ScanAndSanitize(ctx context.Context, commits []github.CommitDetail) ([]github.CommitDetail, ScanResult, error)
}

// MaskSecret returns a safe, redacted representation of a secret showing only minimal prefix/suffix.
func MaskSecret(secret string) string {
	trimmed := strings.TrimSpace(secret)
	if len(trimmed) <= 6 {
		return "******"
	}
	prefixLen := 4
	if len(trimmed) < 10 {
		prefixLen = 2
	}
	return trimmed[:prefixLen] + "..." + trimmed[len(trimmed)-2:]
}

// RedactSecretToken formats the replacement token used to redact a secret.
func RedactSecretToken(ruleID string) string {
	rule := strings.TrimSpace(ruleID)
	if rule == "" {
		rule = "detected-secret"
	}
	return fmt.Sprintf("[REDACTED_API_KEY: %s]", rule)
}

// RedactText replaces all occurrences of identified secrets in text, prioritizing longer secrets first.
func RedactText(text string, secrets []DetectedSecret) string {
	if text == "" || len(secrets) == 0 {
		return text
	}

	// Deduplicate secrets by secret text and associate with rule ID
	secretRuleMap := make(map[string]string)
	for _, s := range secrets {
		val := strings.TrimSpace(s.Secret)
		if val != "" {
			if _, exists := secretRuleMap[val]; !exists {
				secretRuleMap[val] = s.RuleID
			}
		}
	}

	if len(secretRuleMap) == 0 {
		return text
	}

	// Sort unique secrets by length descending to prevent substring collision
	uniqueSecrets := make([]string, 0, len(secretRuleMap))
	for sec := range secretRuleMap {
		uniqueSecrets = append(uniqueSecrets, sec)
	}
	sort.Slice(uniqueSecrets, func(i, j int) bool {
		return len(uniqueSecrets[i]) > len(uniqueSecrets[j])
	})

	sanitized := text
	for _, sec := range uniqueSecrets {
		replacement := RedactSecretToken(secretRuleMap[sec])
		sanitized = strings.ReplaceAll(sanitized, sec, replacement)
	}

	return sanitized
}

// -------------------------------------------------------------------------
// 1. Gitleaks Scanner (Industry Standard CLI)
// -------------------------------------------------------------------------

// GitleaksScanner uses the installed 'gitleaks' binary via stdin piping.
type GitleaksScanner struct {
	binaryPath string
}

// NewGitleaksScanner creates a new GitleaksScanner. If path is empty, it resolves 'gitleaks' from PATH.
func NewGitleaksScanner(path ...string) (*GitleaksScanner, error) {
	bin := "gitleaks"
	if len(path) > 0 && path[0] != "" {
		bin = path[0]
	}
	resolved, err := exec.LookPath(bin)
	if err != nil {
		return nil, fmt.Errorf("gitleaks binary not found: %w", err)
	}
	return &GitleaksScanner{binaryPath: resolved}, nil
}

// Equivalent bash command:
// echo "$DIFF_OR_MESSAGE" | gitleaks detect --pipe --report-format json --report-path - --no-banner --exit-code 0
//
// ScanPipe executes gitleaks detect --pipe against the provided raw text and returns detected secrets.
func (g *GitleaksScanner) ScanPipe(ctx context.Context, input []byte) ([]DetectedSecret, error) {
	if len(input) == 0 {
		return nil, nil
	}

	cmd := exec.CommandContext(ctx, g.binaryPath,
		"detect",
		"--pipe",
		"--report-format", "json",
		"--report-path", "-",
		"--no-banner",
		"--exit-code", "0",
	)
	cmd.Stdin = bytes.NewReader(input)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("gitleaks execution failed (%w): %s", err, stderr.String())
	}

	output := stdout.Bytes()
	if len(bytes.TrimSpace(output)) == 0 {
		return nil, nil
	}

	var leaks []DetectedSecret
	if err := json.Unmarshal(output, &leaks); err != nil {
		return nil, fmt.Errorf("failed to parse gitleaks output: %w", err)
	}

	return leaks, nil
}

// ScanAndSanitize implements SecretScanner using Gitleaks.
func (g *GitleaksScanner) ScanAndSanitize(ctx context.Context, commits []github.CommitDetail) ([]github.CommitDetail, ScanResult, error) {
	if len(commits) == 0 {
		return nil, ScanResult{}, nil
	}

	var allLeaks []DetectedSecret
	var audits []LeakAudit

	// Deep copy commits so original input slice is not mutated
	sanitizedCommits := make([]github.CommitDetail, len(commits))

	for i, c := range commits {
		sanitizedCommits[i] = github.CommitDetail{
			SHA:     c.SHA,
			Author:  c.Author,
			Message: c.Message,
			Files:   make([]github.FileChange, len(c.Files)),
		}

		// 1. Scan commit message
		if strings.TrimSpace(c.Message) != "" {
			msgLeaks, err := g.ScanPipe(ctx, []byte(c.Message))
			if err != nil {
				return nil, ScanResult{}, err
			}
			for idx := range msgLeaks {
				msgLeaks[idx].CommitSHA = c.SHA
				allLeaks = append(allLeaks, msgLeaks[idx])
				audits = append(audits, LeakAudit{
					RuleID:       msgLeaks[idx].RuleID,
					Description:  msgLeaks[idx].Description,
					CommitSHA:    c.ShortSHA(),
					Filename:     "(commit message)",
					Line:         msgLeaks[idx].StartLine,
					MaskedSecret: MaskSecret(msgLeaks[idx].Secret),
				})
			}
			sanitizedCommits[i].Message = RedactText(c.Message, msgLeaks)
		}

		// 2. Scan file patches
		for j, f := range c.Files {
			sanitizedCommits[i].Files[j] = github.FileChange{
				Filename:  f.Filename,
				Status:    f.Status,
				Additions: f.Additions,
				Deletions: f.Deletions,
				Patch:     f.Patch,
			}

			if strings.TrimSpace(f.Patch) != "" {
				patchHeader := fmt.Sprintf("diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n", f.Filename, f.Filename, f.Filename, f.Filename)
				patchPayload := []byte(patchHeader + f.Patch)

				fileLeaks, err := g.ScanPipe(ctx, patchPayload)
				if err != nil {
					return nil, ScanResult{}, err
				}

				for idx := range fileLeaks {
					fileLeaks[idx].CommitSHA = c.SHA
					fileLeaks[idx].File = f.Filename
					allLeaks = append(allLeaks, fileLeaks[idx])
					audits = append(audits, LeakAudit{
						RuleID:       fileLeaks[idx].RuleID,
						Description:  fileLeaks[idx].Description,
						CommitSHA:    c.ShortSHA(),
						Filename:     f.Filename,
						Line:         fileLeaks[idx].StartLine,
						MaskedSecret: MaskSecret(fileLeaks[idx].Secret),
					})
				}
				sanitizedCommits[i].Files[j].Patch = RedactText(f.Patch, fileLeaks)
			}
		}
	}

	return sanitizedCommits, ScanResult{
		TotalLeaks: len(allLeaks),
		Leaks:      allLeaks,
		Audits:     audits,
	}, nil
}

// -------------------------------------------------------------------------
// 2. Builtin Go Secret Scanner (Portable Zero-Dependency Fallback)
// -------------------------------------------------------------------------

type builtinRule struct {
	ruleID      string
	description string
	regex       *regexp.Regexp
	secretIndex int
}

// BuiltinScanner provides regex and pattern-based secret detection without external binaries.
type BuiltinScanner struct {
	rules []builtinRule
}

// NewBuiltinScanner initializes the pure-Go fallback secret scanner with comprehensive rules.
func NewBuiltinScanner() *BuiltinScanner {
	rules := []builtinRule{
		{
			ruleID:      "github-pat",
			description: "GitHub Personal Access Token (classic or fine-grained)",
			regex:       regexp.MustCompile(`\b(ghp_[a-zA-Z0-9]{30,40}|github_pat_[a-zA-Z0-9_]{60,90}|gho_[a-zA-Z0-9]{30,40}|ghs_[a-zA-Z0-9]{30,40})\b`),
			secretIndex: 1,
		},
		{
			ruleID:      "google-api-key",
			description: "Google Cloud / Gemini / Firebase API Key",
			regex:       regexp.MustCompile(`\b(AIza[0-9A-Za-z\-_]{30,45})\b`),
			secretIndex: 1,
		},
		{
			ruleID:      "aws-access-token",
			description: "AWS Access Key ID",
			regex:       regexp.MustCompile(`\b((?:AKIA|ABIA|ACCA|ASIA)[0-9A-Z]{16})\b`),
			secretIndex: 1,
		},
		{
			ruleID:      "openai-api-key",
			description: "OpenAI API Key",
			regex:       regexp.MustCompile(`\b(sk-[a-zA-Z0-9]{20,T3BlbkFJ[a-zA-Z0-9_-]{20,}|sk-[a-zA-Z0-9]{32,64}|sk-proj-[a-zA-Z0-9_\-]{40,})\b`),
			secretIndex: 1,
		},
		{
			ruleID:      "anthropic-api-key",
			description: "Anthropic Claude API Key",
			regex:       regexp.MustCompile(`\b(sk-ant-[a-zA-Z0-9_\-]{30,})\b`),
			secretIndex: 1,
		},
		{
			ruleID:      "slack-token",
			description: "Slack API Token",
			regex:       regexp.MustCompile(`\b(xox[baprs]-[0-9a-zA-Z\-]{10,72})\b`),
			secretIndex: 1,
		},
		{
			ruleID:      "private-key",
			description: "Asymmetric Private Key block",
			regex:       regexp.MustCompile(`(?s)(-----BEGIN (?:[A-Z0-9_-]+ )?PRIVATE KEY-----[\s\S]*?-----END (?:[A-Z0-9_-]+ )?PRIVATE KEY-----)`),
			secretIndex: 1,
		},
		{
			ruleID:      "generic-api-key",
			description: "Generic High-Confidence API Key or Secret Assignment",
			regex:       regexp.MustCompile(`(?i)(?:api[_-]?key|secret[_-]?key|auth[_-]?token|access[_-]?token)\s*[:=]\s*["']?([a-zA-Z0-9_\-\.]{20,})["']?`),
			secretIndex: 1,
		},
	}

	return &BuiltinScanner{rules: rules}
}

// ScanText scans arbitrary text against builtin rules.
func (b *BuiltinScanner) ScanText(text string) []DetectedSecret {
	if text == "" {
		return nil
	}

	var detected []DetectedSecret
	for _, rule := range b.rules {
		matches := rule.regex.FindAllStringSubmatchIndex(text, -1)
		for _, loc := range matches {
			if len(loc) >= 2*rule.secretIndex+2 {
				start := loc[2*rule.secretIndex]
				end := loc[2*rule.secretIndex+1]
				if start >= 0 && end >= 0 && end <= len(text) {
					secret := text[start:end]
					match := text[loc[0]:loc[1]]
					detected = append(detected, DetectedSecret{
						RuleID:      rule.ruleID,
						Description: rule.description,
						Secret:      secret,
						Match:       match,
					})
				}
			}
		}
	}
	return detected
}

// ScanAndSanitize implements SecretScanner using pure-Go rules.
func (b *BuiltinScanner) ScanAndSanitize(ctx context.Context, commits []github.CommitDetail) ([]github.CommitDetail, ScanResult, error) {
	if len(commits) == 0 {
		return nil, ScanResult{}, nil
	}

	var allLeaks []DetectedSecret
	var audits []LeakAudit

	sanitizedCommits := make([]github.CommitDetail, len(commits))

	for i, c := range commits {
		sanitizedCommits[i] = github.CommitDetail{
			SHA:     c.SHA,
			Author:  c.Author,
			Message: c.Message,
			Files:   make([]github.FileChange, len(c.Files)),
		}

		// 1. Scan commit message
		if strings.TrimSpace(c.Message) != "" {
			msgLeaks := b.ScanText(c.Message)
			for idx := range msgLeaks {
				msgLeaks[idx].CommitSHA = c.SHA
				allLeaks = append(allLeaks, msgLeaks[idx])
				audits = append(audits, LeakAudit{
					RuleID:       msgLeaks[idx].RuleID,
					Description:  msgLeaks[idx].Description,
					CommitSHA:    c.ShortSHA(),
					Filename:     "(commit message)",
					MaskedSecret: MaskSecret(msgLeaks[idx].Secret),
				})
			}
			sanitizedCommits[i].Message = RedactText(c.Message, msgLeaks)
		}

		// 2. Scan file patches
		for j, f := range c.Files {
			sanitizedCommits[i].Files[j] = github.FileChange{
				Filename:  f.Filename,
				Status:    f.Status,
				Additions: f.Additions,
				Deletions: f.Deletions,
				Patch:     f.Patch,
			}

			if strings.TrimSpace(f.Patch) != "" {
				fileLeaks := b.ScanText(f.Patch)
				for idx := range fileLeaks {
					fileLeaks[idx].CommitSHA = c.SHA
					fileLeaks[idx].File = f.Filename
					allLeaks = append(allLeaks, fileLeaks[idx])
					audits = append(audits, LeakAudit{
						RuleID:       fileLeaks[idx].RuleID,
						Description:  fileLeaks[idx].Description,
						CommitSHA:    c.ShortSHA(),
						Filename:     f.Filename,
						MaskedSecret: MaskSecret(fileLeaks[idx].Secret),
					})
				}
				sanitizedCommits[i].Files[j].Patch = RedactText(f.Patch, fileLeaks)
			}
		}
	}

	return sanitizedCommits, ScanResult{
		TotalLeaks: len(allLeaks),
		Leaks:      allLeaks,
		Audits:     audits,
	}, nil
}

// -------------------------------------------------------------------------
// 3. Composite / Default Scanner
// -------------------------------------------------------------------------

// CompositeScanner detects secrets using Gitleaks when available, falling back to BuiltinScanner.
type CompositeScanner struct {
	primary  SecretScanner
	fallback SecretScanner
}

// NewDefaultScanner returns a CompositeScanner preferring Gitleaks with BuiltinScanner fallback.
func NewDefaultScanner() SecretScanner {
	builtin := NewBuiltinScanner()
	gitleaks, err := NewGitleaksScanner()
	if err != nil {
		return builtin
	}
	return &CompositeScanner{
		primary:  gitleaks,
		fallback: builtin,
	}
}

// ScanAndSanitize runs primary scanner, and falls back to builtin if primary errors.
func (c *CompositeScanner) ScanAndSanitize(ctx context.Context, commits []github.CommitDetail) ([]github.CommitDetail, ScanResult, error) {
	if c.primary != nil {
		sanitized, res, err := c.primary.ScanAndSanitize(ctx, commits)
		if err == nil {
			return sanitized, res, nil
		}
		// If primary fails with an execution error, fall back gracefully
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, ScanResult{}, ctx.Err()
		}
	}

	if c.fallback != nil {
		return c.fallback.ScanAndSanitize(ctx, commits)
	}

	return commits, ScanResult{}, nil
}
