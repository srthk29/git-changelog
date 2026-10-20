package scanner

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/srthk29/git-changelog/github"
)

func TestMaskSecret(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"", "******"},
		{"short", "******"},
		{"12345678", "12...78"},
		{"ghp_1234567890abcdef1234567890abcdef1234", "ghp_...34"},
	}

	for _, tc := range tests {
		actual := MaskSecret(tc.input)
		if actual != tc.expected {
			t.Errorf("MaskSecret(%q) = %q, expected %q", tc.input, actual, tc.expected)
		}
	}
}

func TestRedactText(t *testing.T) {
	secrets := []DetectedSecret{
		{
			RuleID: "github-pat",
			Secret: "ghp_1234567890abcdef1234567890abcdef1234",
		},
		{
			RuleID: "google-api-key",
			Secret: "AIzaSyD-testKey12345678901234567890",
		},
	}

	text := "Set token to ghp_1234567890abcdef1234567890abcdef1234 and key AIzaSyD-testKey12345678901234567890 for API calls."
	sanitized := RedactText(text, secrets)

	if strings.Contains(sanitized, "ghp_1234567890abcdef1234567890abcdef1234") {
		t.Errorf("Sanitized text still contains raw GitHub token: %s", sanitized)
	}
	if strings.Contains(sanitized, "AIzaSyD-testKey12345678901234567890") {
		t.Errorf("Sanitized text still contains raw Google API key: %s", sanitized)
	}

	expectedSub1 := "[REDACTED_API_KEY: github-pat]"
	expectedSub2 := "[REDACTED_API_KEY: google-api-key]"

	if !strings.Contains(sanitized, expectedSub1) {
		t.Errorf("Expected sanitized text to contain %q, got: %s", expectedSub1, sanitized)
	}
	if !strings.Contains(sanitized, expectedSub2) {
		t.Errorf("Expected sanitized text to contain %q, got: %s", expectedSub2, sanitized)
	}
}

func TestBuiltinScanner_DetectCommonKeys(t *testing.T) {
	scanner := NewBuiltinScanner()

	testCases := []struct {
		name       string
		sampleText string
		ruleID     string
	}{
		{
			name:       "GitHub Classic PAT",
			sampleText: "token: ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456",
			ruleID:     "github-pat",
		},
		{
			name:       "Google Gemini API Key",
			sampleText: "apiKey = \"AIzaSyD12345678901234567890123456789012\"",
			ruleID:     "google-api-key",
		},
		{
			name:       "AWS Access Key ID",
			sampleText: "aws_access_key_id = AKIAIOSFODNN7EXAMPLE",
			ruleID:     "aws-access-token",
		},
		{
			name:       "Slack Token",
			sampleText: "Authorization: Bearer xoxb-123456789012-1234567890123-4567890abcdef123456",
			ruleID:     "slack-token",
		},
		{
			name:       "OpenAI API Key",
			sampleText: "OPENAI_API_KEY=sk-proj-abc123def456ghi789jkl012mno345pqr678stu901vwx234yz",
			ruleID:     "openai-api-key",
		},
		{
			name: "Private Key block",
			sampleText: `-----BEGIN RSA PRIVATE KEY-----
MIIEowIBAAKCAQEA0Y3w11111111111111111111111111111111111111111111
-----END RSA PRIVATE KEY-----`,
			ruleID: "private-key",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			found := scanner.ScanText(tc.sampleText)
			if len(found) == 0 {
				t.Fatalf("Expected leak to be detected in %q, got 0 leaks", tc.sampleText)
			}
			matched := false
			for _, leak := range found {
				if leak.RuleID == tc.ruleID {
					matched = true
					break
				}
			}
			if !matched {
				t.Errorf("Expected leak rule %q, got rules: %+v", tc.ruleID, found)
			}
		})
	}
}

func TestBuiltinScanner_ScanAndSanitizeCommits(t *testing.T) {
	scanner := NewBuiltinScanner()
	ctx := context.Background()

	rawCommits := []github.CommitDetail{
		{
			SHA:     "abcdef1234567890abcdef1234567890abcdef12",
			Author:  github.CommitAuthor{Name: "Dev", Date: time.Now()},
			Message: "Accidentally committed secret key: ghp_1234567890abcdef1234567890abcdef1234",
			Files: []github.FileChange{
				{
					Filename: "main.go",
					Status:   "modified",
					Patch:    "+const GoogleKey = \"AIzaSyD-abcdef1234567890abcdef12345678901\"\n-const OldKey = \"\"",
				},
				{
					Filename: "clean.go",
					Status:   "modified",
					Patch:    "+func Clean() {}",
				},
			},
		},
	}

	sanitized, result, err := scanner.ScanAndSanitize(ctx, rawCommits)
	if err != nil {
		t.Fatalf("ScanAndSanitize failed: %v", err)
	}

	if result.TotalLeaks < 2 {
		t.Errorf("Expected at least 2 leaks, got %d", result.TotalLeaks)
	}

	// Verify commit message was sanitized
	if strings.Contains(sanitized[0].Message, "ghp_1234567890abcdef1234567890abcdef1234") {
		t.Errorf("Commit message was not sanitized: %s", sanitized[0].Message)
	}
	if !strings.Contains(sanitized[0].Message, "[REDACTED_API_KEY: github-pat]") {
		t.Errorf("Commit message missing redaction marker: %s", sanitized[0].Message)
	}

	// Verify patch was sanitized
	if strings.Contains(sanitized[0].Files[0].Patch, "AIzaSyD-abcdef1234567890abcdef12345678901") {
		t.Errorf("File patch was not sanitized: %s", sanitized[0].Files[0].Patch)
	}
	if !strings.Contains(sanitized[0].Files[0].Patch, "[REDACTED_API_KEY: google-api-key]") {
		t.Errorf("File patch missing redaction marker: %s", sanitized[0].Files[0].Patch)
	}

	// Verify original slice was not mutated
	if !strings.Contains(rawCommits[0].Message, "ghp_1234567890abcdef1234567890abcdef1234") {
		t.Errorf("Original commit slice was unexpectedly mutated!")
	}
}

func TestGitleaksScanner_ScanPipe(t *testing.T) {
	scanner, err := NewGitleaksScanner()
	if err != nil {
		t.Skipf("Gitleaks not installed on host, skipping CLI pipe test: %v", err)
	}

	ctx := context.Background()
	sampleDiff := `diff --git a/config.go b/config.go
--- a/config.go
+++ b/config.go
@@ -1,2 +1,3 @@
+const GithubKey = "ghp_1234567890abcdef1234567890abcdef1234"
`
	leaks, err := scanner.ScanPipe(ctx, []byte(sampleDiff))
	if err != nil {
		t.Fatalf("ScanPipe error: %v", err)
	}

	if len(leaks) == 0 {
		t.Fatalf("Expected at least 1 leak detected by Gitleaks, got 0")
	}

	foundGithub := false
	for _, l := range leaks {
		if strings.Contains(l.RuleID, "github") {
			foundGithub = true
			break
		}
	}
	if !foundGithub {
		t.Errorf("Expected rule related to github, got leaks: %+v", leaks)
	}
}

func TestDefaultScanner_SanitizeCommits(t *testing.T) {
	scanner := NewDefaultScanner()
	ctx := context.Background()

	commits := []github.CommitDetail{
		{
			SHA:     "1234567890abcdef1234567890abcdef12345678",
			Author:  github.CommitAuthor{Name: "Tester", Date: time.Now()},
			Message: "Add token ghp_1234567890abcdef1234567890abcdef1234",
			Files: []github.FileChange{
				{
					Filename: "token.txt",
					Status:   "added",
					Patch:    "+AIzaSyD-1234567890abcdef1234567890abcde",
				},
			},
		},
	}

	sanitized, res, err := scanner.ScanAndSanitize(ctx, commits)
	if err != nil {
		t.Fatalf("DefaultScanner ScanAndSanitize failed: %v", err)
	}

	if res.TotalLeaks == 0 {
		t.Errorf("Expected DefaultScanner to find leaks, found 0")
	}

	if strings.Contains(sanitized[0].Message, "ghp_1234567890abcdef1234567890abcdef1234") {
		t.Errorf("DefaultScanner did not sanitize commit message: %s", sanitized[0].Message)
	}
	if strings.Contains(sanitized[0].Files[0].Patch, "AIzaSyD-1234567890abcdef1234567890abcde") {
		t.Errorf("DefaultScanner did not sanitize file patch: %s", sanitized[0].Files[0].Patch)
	}
}
