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

func TestNormalizeModelName(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"", ""},
		{"   ", ""},
		{"gemini-flash-latest", "googleai/gemini-flash-latest"},
		{"googleai/gemini-flash-latest", "googleai/gemini-flash-latest"},
		{"gemini-2.5-pro", "googleai/gemini-2.5-pro"},
		{"vertexai/gemini-1.5-pro", "vertexai/gemini-1.5-pro"},
	}
	for _, tc := range tests {
		if got := NormalizeModelName(tc.input); got != tc.expected {
			t.Errorf("NormalizeModelName(%q) = %q, expected %q", tc.input, got, tc.expected)
		}
	}
}

func TestResolveGenkitModel(t *testing.T) {
	t.Setenv("GENKIT_MODEL", "")
	t.Setenv("GEMINI_MODEL", "")

	// 1. Default constant
	if got := ResolveGenkitModel(""); got != DefaultGenkitModel {
		t.Errorf("expected %q, got %q", DefaultGenkitModel, got)
	}

	// 2. GEMINI_MODEL env
	t.Setenv("GEMINI_MODEL", "gemini-1.5-pro")
	if got := ResolveGenkitModel(""); got != "googleai/gemini-1.5-pro" {
		t.Errorf("expected %q, got %q", "googleai/gemini-1.5-pro", got)
	}

	// 3. GENKIT_MODEL env overrides GEMINI_MODEL
	t.Setenv("GENKIT_MODEL", "gemini-2.5-flash")
	if got := ResolveGenkitModel(""); got != "googleai/gemini-2.5-flash" {
		t.Errorf("expected %q, got %q", "googleai/gemini-2.5-flash", got)
	}

	// 4. Override parameter overrides env
	if got := ResolveGenkitModel("gemini-custom"); got != "googleai/gemini-custom" {
		t.Errorf("expected %q, got %q", "googleai/gemini-custom", got)
	}
}

func TestResolveGenkitFallbackModel(t *testing.T) {
	t.Setenv("GENKIT_FALLBACK_MODEL", "")
	t.Setenv("GEMINI_FALLBACK_MODEL", "")

	// 1. Default fallback constant
	if got := ResolveGenkitFallbackModel(""); got != DefaultGenkitFallbackModel {
		t.Errorf("expected %q, got %q", DefaultGenkitFallbackModel, got)
	}

	// 2. GEMINI_FALLBACK_MODEL env
	t.Setenv("GEMINI_FALLBACK_MODEL", "gemini-1.5-flash-8b")
	if got := ResolveGenkitFallbackModel(""); got != "googleai/gemini-1.5-flash-8b" {
		t.Errorf("expected %q, got %q", "googleai/gemini-1.5-flash-8b", got)
	}

	// 3. GENKIT_FALLBACK_MODEL env overrides GEMINI_FALLBACK_MODEL
	t.Setenv("GENKIT_FALLBACK_MODEL", "gemini-2.5-flash-lite")
	if got := ResolveGenkitFallbackModel(""); got != "googleai/gemini-2.5-flash-lite" {
		t.Errorf("expected %q, got %q", "googleai/gemini-2.5-flash-lite", got)
	}

	// 4. Override parameter overrides env
	if got := ResolveGenkitFallbackModel("fallback-custom"); got != "googleai/fallback-custom" {
		t.Errorf("expected %q, got %q", "googleai/fallback-custom", got)
	}
}
