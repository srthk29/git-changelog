package main

import (
	"testing"
)

func TestRepoCommitInput_IsGH(t *testing.T) {
	tests := []struct {
		sourceType string
		expected   bool
	}{
		{"gh", true},
		{"GH", true},
		{"cli", true},
		{"CLI", true},
		{"github-cli", true},
		{"remote", false},
		{"local", false},
		{"", false},
	}
	for _, tc := range tests {
		input := RepoCommitInput{SourceType: tc.sourceType}
		if got := input.IsGH(); got != tc.expected {
			t.Errorf("IsGH() for %q = %v, expected %v", tc.sourceType, got, tc.expected)
		}
	}
}

func TestRepoCommitInput_IsLocal(t *testing.T) {
	tests := []struct {
		sourceType string
		expected   bool
	}{
		{"local", true},
		{"LOCAL", true},
		{" local ", true},
		{"remote", false},
		{"gh", false},
		{"", false},
	}
	for _, tc := range tests {
		input := RepoCommitInput{SourceType: tc.sourceType}
		if got := input.IsLocal(); got != tc.expected {
			t.Errorf("IsLocal() for %q = %v, expected %v", tc.sourceType, got, tc.expected)
		}
	}
}
