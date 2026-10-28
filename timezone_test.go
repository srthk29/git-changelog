package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidateAndNormalizeInput(t *testing.T) {
	t.Run("valid input with dates and whitespace", func(t *testing.T) {
		input := RepoCommitInput{
			Repo:        "  golang/go  ",
			Branch:      "  dev.boringcrypto  ",
			StartDate:   " 2026-03-10 ",
			EndDate:     " 2026-03-15 ",
			SummaryMode: " detailed ",
		}
		dates, err := ValidateAndNormalizeInput(&input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if input.Repo != "golang/go" {
			t.Errorf("expected repo trimmed, got %q", input.Repo)
		}
		if input.Branch != "dev.boringcrypto" {
			t.Errorf("expected branch trimmed, got %q", input.Branch)
		}
		if input.StartDate != "2026-03-10" {
			t.Errorf("expected startDate trimmed, got %q", input.StartDate)
		}
		if input.EndDate != "2026-03-15" {
			t.Errorf("expected endDate trimmed, got %q", input.EndDate)
		}
		if input.SummaryMode != "detailed" {
			t.Errorf("expected summaryMode trimmed, got %q", input.SummaryMode)
		}
		loc := GetTimezoneLocation("")
		parsedStart, _ := time.ParseInLocation("2006-01-02", "2026-03-10", loc)
		parsedEnd, _ := time.ParseInLocation("2006-01-02", "2026-03-15", loc)
		expectedSince := parsedStart.UTC()
		expectedUntil := parsedEnd.Add(24*time.Hour - time.Second).UTC()
		if !dates.Since.Equal(expectedSince) {
			t.Errorf("expected since %v, got %v", expectedSince, dates.Since)
		}
		if !dates.Until.Equal(expectedUntil) {
			t.Errorf("expected until %v, got %v", expectedUntil, dates.Until)
		}
		if input.DayWindow != DayWindowStandard {
			t.Errorf("expected dayWindow %q, got %q", DayWindowStandard, input.DayWindow)
		}
	})

	t.Run("default end date to today", func(t *testing.T) {
		input := RepoCommitInput{
			Repo:      "golang/go",
			StartDate: "2026-03-10",
		}
		dates, err := ValidateAndNormalizeInput(&input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		loc := GetTimezoneLocation("")
		expectedEndDate := time.Now().In(loc).Format("2006-01-02")
		if input.EndDate != expectedEndDate {
			t.Errorf("expected endDate to default to %q, got %q", expectedEndDate, input.EndDate)
		}
		if dates.Since.IsZero() || dates.Until.IsZero() {
			t.Errorf("expected non-zero since/until dates")
		}
	})

	t.Run("late night 6am day window", func(t *testing.T) {
		input := RepoCommitInput{
			Repo:      "golang/go",
			StartDate: "2026-10-20",
			EndDate:   "2026-10-20",
			DayWindow: "6am",
		}
		dates, err := ValidateAndNormalizeInput(&input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if input.DayWindow != DayWindow6AM {
			t.Errorf("expected dayWindow %q, got %q", DayWindow6AM, input.DayWindow)
		}
		loc := GetTimezoneLocation("")
		parsedStart, _ := time.ParseInLocation("2006-01-02", "2026-10-20", loc)
		expectedSince := parsedStart.Add(6 * time.Hour).UTC()
		expectedUntil := parsedStart.Add(24*time.Hour + 6*time.Hour - time.Second).UTC()
		if !dates.Since.Equal(expectedSince) {
			t.Errorf("expected since %v, got %v", expectedSince, dates.Since)
		}
		if !dates.Until.Equal(expectedUntil) {
			t.Errorf("expected until %v, got %v", expectedUntil, dates.Until)
		}
	})

	t.Run("explicit UTC timezone toggle", func(t *testing.T) {
		input := RepoCommitInput{
			Repo:      "golang/go",
			StartDate: "2026-03-10",
			EndDate:   "2026-03-15",
			Timezone:  "UTC",
		}
		dates, err := ValidateAndNormalizeInput(&input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		expectedSince, _ := time.Parse(time.RFC3339, "2026-03-10T00:00:00Z")
		expectedUntil, _ := time.Parse(time.RFC3339, "2026-03-15T23:59:59Z")
		if !dates.Since.Equal(expectedSince) {
			t.Errorf("expected since %v, got %v", expectedSince, dates.Since)
		}
		if !dates.Until.Equal(expectedUntil) {
			t.Errorf("expected until %v, got %v", expectedUntil, dates.Until)
		}
	})

	t.Run("GetTimezoneLocation resolver", func(t *testing.T) {
		if loc := GetTimezoneLocation("UTC"); loc != time.UTC {
			t.Errorf("expected UTC location, got %v", loc)
		}
		istLoc := GetTimezoneLocation("IST")
		_, offset := time.Now().In(istLoc).Zone()
		if offset != 5*3600+30*60 {
			t.Errorf("expected IST offset 19800, got %d", offset)
		}
		kolkataLoc := GetTimezoneLocation("Asia/Kolkata")
		_, kOffset := time.Now().In(kolkataLoc).Zone()
		if kOffset != 5*3600+30*60 {
			t.Errorf("expected Asia/Kolkata offset 19800, got %d", kOffset)
		}
		defaultLoc := GetTimezoneLocation("")
		_, dOffset := time.Now().In(defaultLoc).Zone()
		if dOffset != 5*3600+30*60 {
			t.Errorf("expected default offset 19800, got %d", dOffset)
		}
	})
}

func TestValidateAndNormalizeInput_LocalRepo(t *testing.T) {
	tempDir := t.TempDir()

	t.Run("empty directory input", func(t *testing.T) {
		input := RepoCommitInput{
			Repo:       "",
			SourceType: "local",
			StartDate:  "2026-10-15",
		}
		_, err := ValidateAndNormalizeInput(&input)
		if err == nil || !strings.Contains(err.Error(), "compulsory input 'repo' (directory path) cannot be empty") {
			t.Errorf("expected empty dir error, got %v", err)
		}
	})

	t.Run("non-existent directory", func(t *testing.T) {
		input := RepoCommitInput{
			Repo:       tempDir + "/does-not-exist",
			SourceType: "local",
			StartDate:  "2026-10-15",
		}
		_, err := ValidateAndNormalizeInput(&input)
		if err == nil || !strings.Contains(err.Error(), "directory does not exist") {
			t.Errorf("expected directory does not exist error, got %v", err)
		}
	})

	t.Run("directory missing .git", func(t *testing.T) {
		noGitDir := tempDir + "/no_git"
		_ = os.Mkdir(noGitDir, 0755)
		input := RepoCommitInput{
			Repo:       noGitDir,
			SourceType: "local",
			StartDate:  "2026-10-15",
		}
		_, err := ValidateAndNormalizeInput(&input)
		if err == nil || !strings.Contains(err.Error(), "not a git repository (missing .git directory)") {
			t.Errorf("expected missing .git error, got %v", err)
		}
	})

	t.Run("valid git directory", func(t *testing.T) {
		validGitDir := tempDir + "/valid_git"
		_ = os.MkdirAll(validGitDir+"/.git", 0755)
		input := RepoCommitInput{
			Repo:       validGitDir,
			SourceType: "local",
			StartDate:  "2026-10-15",
		}
		dates, err := ValidateAndNormalizeInput(&input)
		if err != nil {
			t.Fatalf("unexpected validation error: %v", err)
		}
		if dates.Since.IsZero() || dates.Until.IsZero() {
			t.Errorf("expected non-zero dates")
		}
		if input.Repo != validGitDir {
			t.Errorf("expected repo normalized to %s, got %s", validGitDir, input.Repo)
		}
	})

	t.Run("ExpandPath and tilde normalization", func(t *testing.T) {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatalf("could not get home dir: %v", err)
		}

		res, err := ExpandPath("~/reports")
		if err != nil {
			t.Fatalf("unexpected ExpandPath error: %v", err)
		}
		expected := filepath.Join(home, "reports")
		if res != expected {
			t.Errorf("expected %q, got %q", expected, res)
		}

		empty, err := ExpandPath("")
		if err != nil || empty != "" {
			t.Errorf("expected empty string without error, got %q, %v", empty, err)
		}

		input := RepoCommitInput{
			Repo:      "owner/repo",
			StartDate: "2026-10-15",
			OutputDir: "~/custom_reports",
			Filename:  "~/summary.md",
			CacheDir:  "~/.cache/test",
		}
		_, err = ValidateAndNormalizeInput(&input)
		if err != nil {
			t.Fatalf("unexpected validation error: %v", err)
		}
		if input.OutputDir != filepath.Join(home, "custom_reports") {
			t.Errorf("expected OutputDir expanded to %s, got %s", filepath.Join(home, "custom_reports"), input.OutputDir)
		}
		if input.Filename != filepath.Join(home, "summary.md") {
			t.Errorf("expected Filename expanded to %s, got %s", filepath.Join(home, "summary.md"), input.Filename)
		}
		if input.CacheDir != filepath.Join(home, ".cache/test") {
			t.Errorf("expected CacheDir expanded to %s, got %s", filepath.Join(home, ".cache/test"), input.CacheDir)
		}
	})
}
