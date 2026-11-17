package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/srthk29/git-changelog/github"
)

// DefaultTimezone specifies the default timezone for date calculations and day boundaries.
// Easily toggle between "Asia/Kolkata" (IST, UTC+05:30) and "UTC" (or any IANA timezone).
var DefaultTimezone = "Asia/Kolkata"

const (
	// DayWindowStandard defines a standard calendar day from 12:00:00 AM to 11:59:59 PM.
	DayWindowStandard = "standard"
	// DayWindow6AM defines a late-night shifted day from 6:00:00 AM to 5:59:59 AM the next day.
	DayWindow6AM = "6am"
)

// ExpandPath expands leading tildes (~, ~/, or ~\) to the current user's home directory.
func ExpandPath(p string) (string, error) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return "", nil
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("failed to resolve home directory: %w", err)
		}
		if trimmed == "~" {
			return home, nil
		}
		return filepath.Join(home, trimmed[2:]), nil
	}
	return trimmed, nil
}

// GetTimezoneLocation resolves a timezone string into a *time.Location.
// It gracefully falls back to a fixed offset (+05:30) for IST if system tzdata is unavailable.
func GetTimezoneLocation(tzName string) *time.Location {
	trimmed := strings.TrimSpace(tzName)
	if trimmed == "" {
		trimmed = DefaultTimezone
	}
	if strings.EqualFold(trimmed, "UTC") {
		return time.UTC
	}
	if strings.EqualFold(trimmed, "IST") || strings.EqualFold(trimmed, "Asia/Kolkata") || strings.EqualFold(trimmed, "Asia/Calcutta") {
		loc, err := time.LoadLocation("Asia/Kolkata")
		if err == nil {
			return loc
		}
		return time.FixedZone("IST", 5*3600+30*60)
	}
	loc, err := time.LoadLocation(trimmed)
	if err != nil {
		return time.UTC
	}
	return loc
}

// ValidateAndNormalizeInput trims inputs, validates repository and date formats,
// defaults missing EndDate to the current date, ensures StartDate <= EndDate,
// and computes the UTC since/until range for querying commits based on active timezone and day window.
func ValidateAndNormalizeInput(input *RepoCommitInput) (ValidatedDates, error) {
	input.Repo = strings.TrimSpace(input.Repo)
	input.SourceType = strings.TrimSpace(input.SourceType)
	input.Branch = strings.TrimSpace(input.Branch)
	input.StartDate = strings.TrimSpace(input.StartDate)
	input.EndDate = strings.TrimSpace(input.EndDate)
	input.SummaryMode = strings.TrimSpace(input.SummaryMode)
	input.Filename = strings.TrimSpace(input.Filename)
	input.OutputDir = strings.TrimSpace(input.OutputDir)
	input.CacheDir = strings.TrimSpace(input.CacheDir)
	input.DayWindow = strings.TrimSpace(input.DayWindow)
	input.Timezone = strings.TrimSpace(input.Timezone)

	if input.OutputDir != "" {
		expanded, err := ExpandPath(input.OutputDir)
		if err != nil {
			return ValidatedDates{}, fmt.Errorf("invalid output directory %q: %w", input.OutputDir, err)
		}
		input.OutputDir = expanded
	}
	if input.Filename != "" {
		expanded, err := ExpandPath(input.Filename)
		if err != nil {
			return ValidatedDates{}, fmt.Errorf("invalid filename %q: %w", input.Filename, err)
		}
		input.Filename = expanded
	}
	if input.CacheDir != "" {
		expanded, err := ExpandPath(input.CacheDir)
		if err != nil {
			return ValidatedDates{}, fmt.Errorf("invalid cache directory %q: %w", input.CacheDir, err)
		}
		input.CacheDir = expanded
	}

	loc := GetTimezoneLocation(input.Timezone)
	if input.Timezone == "" {
		input.Timezone = loc.String()
	}

	if input.IsFeatureTrace() {
		input.EntryFile = strings.TrimSpace(input.EntryFile)
		if input.EntryFile == "" {
			return ValidatedDates{}, errors.New("compulsory input 'entryFile' cannot be empty")
		}
		if input.IsLocal() {
			if input.Repo == "" {
				input.Repo = "."
			}
			cleanDir, err := github.ValidateGitDir(input.Repo)
			if err == nil {
				input.Repo = cleanDir
			}
		} else {
			if input.Repo != "" && !strings.Contains(input.Repo, "/") {
				if cleanDir, err := github.ValidateGitDir(input.Repo); err == nil {
					input.Repo = cleanDir
					input.SourceType = "local"
				} else {
					return ValidatedDates{}, errors.New("compulsory input 'repo' must be in 'owner/repo' format or a valid local git repository directory")
				}
			}
		}
		today := time.Now().In(loc).Format("2006-01-02")
		if input.StartDate == "" {
			input.StartDate = today
		}
		if input.EndDate == "" {
			input.EndDate = today
		}
		return ValidatedDates{}, nil
	}

	if input.IsPathAnalysis() {
		input.Path = strings.TrimSpace(input.Path)
		if input.Path == "" {
			return ValidatedDates{}, errors.New("compulsory input 'path' (file(s) or directory) cannot be empty")
		}
		if expanded, err := ExpandPath(input.Path); err == nil {
			input.Path = expanded
		}
		today := time.Now().In(loc).Format("2006-01-02")
		if input.StartDate == "" {
			input.StartDate = today
		}
		if input.EndDate == "" {
			input.EndDate = today
		}
		return ValidatedDates{}, nil
	}

	if input.DayWindow == "2" || strings.EqualFold(input.DayWindow, DayWindow6AM) {
		input.DayWindow = DayWindow6AM
	} else {
		input.DayWindow = DayWindowStandard
	}

	if input.IsLocal() {
		if input.Repo == "" {
			return ValidatedDates{}, errors.New("compulsory input 'repo' (directory path) cannot be empty")
		}
		cleanDir, err := github.ValidateGitDir(input.Repo)
		if err != nil {
			return ValidatedDates{}, err
		}
		input.Repo = cleanDir
	} else {
		if input.Repo == "" || !strings.Contains(input.Repo, "/") {
			return ValidatedDates{}, errors.New("compulsory input 'repo' must be in 'owner/repo' format")
		}
	}

	if input.StartDate == "" {
		return ValidatedDates{}, errors.New("compulsory input 'startDate' cannot be empty")
	}

	parsedStartDate, err := time.ParseInLocation("2006-01-02", input.StartDate, loc)
	if err != nil {
		return ValidatedDates{}, fmt.Errorf("compulsory input 'startDate' must be in YYYY-MM-DD format: %w", err)
	}

	if input.EndDate == "" {
		now := time.Now().In(loc)
		// For late-night 6 AM shift, if current time is before 6 AM, consider it the previous day's work
		if input.DayWindow == DayWindow6AM && now.Hour() < 6 {
			now = now.Add(-24 * time.Hour)
		}
		input.EndDate = now.Format("2006-01-02")
	}

	parsedEndDate, err := time.ParseInLocation("2006-01-02", input.EndDate, loc)
	if err != nil {
		return ValidatedDates{}, fmt.Errorf("input 'endDate' must be in YYYY-MM-DD format: %w", err)
	}

	if parsedStartDate.After(parsedEndDate) {
		return ValidatedDates{}, fmt.Errorf("startDate (%s) cannot be after endDate (%s)", input.StartDate, input.EndDate)
	}

	var since, until time.Time
	if input.DayWindow == DayWindow6AM {
		// 6:00:00 AM on StartDate to 5:59:59 AM on the day after EndDate
		since = parsedStartDate.Add(6 * time.Hour)
		until = parsedEndDate.Add(24*time.Hour + 6*time.Hour - time.Second)
	} else {
		// 12:00:00 AM on StartDate to 11:59:59 PM on EndDate
		since = parsedStartDate
		until = parsedEndDate.Add(24*time.Hour - time.Second)
	}

	return ValidatedDates{Since: since.UTC(), Until: until.UTC()}, nil
}
