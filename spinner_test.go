package main

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestTerminalSpinner_NonTTY(t *testing.T) {
	var buf bytes.Buffer
	spinner := NewSpinner(&buf)

	spinner.Start("Running step 1")
	spinner.Update("Still running step 1")
	spinner.Success("Step 1 done")

	out := buf.String()
	if !strings.Contains(out, "-> Running step 1") {
		t.Errorf("expected initial message in output, got: %q", out)
	}
	if !strings.Contains(out, "-> Still running step 1") {
		t.Errorf("expected updated message in output, got: %q", out)
	}
	if !strings.Contains(out, "✔ Step 1 done") {
		t.Errorf("expected success message in output, got: %q", out)
	}

	buf.Reset()
	spinner.Start("Running step 2")
	spinner.Fail("Step 2 failed")

	out = buf.String()
	if !strings.Contains(out, "✖ Step 2 failed") {
		t.Errorf("expected failure message in output, got: %q", out)
	}

	buf.Reset()
	spinner.Start("Running step 3")
	spinner.Stop()
	// Stop should cleanly stop without failure/success message
	if strings.Contains(buf.String(), "✔") || strings.Contains(buf.String(), "✖") {
		t.Errorf("unexpected success/failure markers in Stop() output: %q", buf.String())
	}
}

func TestTerminalSpinner_TTYMock(t *testing.T) {
	var buf bytes.Buffer
	spinner := NewSpinner(&buf)
	spinner.isTTY = true
	spinner.interval = 10 * time.Millisecond

	spinner.Start("Mock TTY task")
	time.Sleep(35 * time.Millisecond)
	spinner.Update("Updated TTY task")
	time.Sleep(20 * time.Millisecond)
	spinner.Success("Task finished")

	out := buf.String()
	if !strings.Contains(out, "✔ Task finished") {
		t.Errorf("expected TTY success output, got: %q", out)
	}
}

func TestNoopProgressReporter(t *testing.T) {
	noop := NoopProgressReporter{}
	noop.Start("msg")
	noop.Update("msg")
	noop.Success("msg")
	noop.Fail("msg")
	noop.Stop()
}
