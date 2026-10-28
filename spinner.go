package main

import (
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

// ProgressReporter defines the contract for reporting progress of workflow steps.
type ProgressReporter interface {
	Start(msg string)
	Update(msg string)
	Success(msg string)
	Fail(msg string)
	Stop()
}

// NoopProgressReporter provides a silent progress reporter ideal for non-interactive pipelines and tests.
type NoopProgressReporter struct{}

func (n NoopProgressReporter) Start(msg string)   {}
func (n NoopProgressReporter) Update(msg string)  {}
func (n NoopProgressReporter) Success(msg string) {}
func (n NoopProgressReporter) Fail(msg string)    {}
func (n NoopProgressReporter) Stop()              {}

// TerminalSpinner is a lightweight, zero-dependency ANSI spinner for interactive CLI feedback.
type TerminalSpinner struct {
	mu       sync.Mutex
	message  string
	frames   []string
	interval time.Duration
	stopChan chan struct{}
	doneChan chan struct{}
	active   bool
	writer   io.Writer
	isTTY    bool
}

// NewSpinner initializes a TerminalSpinner writing to stderr (or a custom writer).
func NewSpinner(w ...io.Writer) *TerminalSpinner {
	out := io.Writer(os.Stderr)
	if len(w) > 0 && w[0] != nil {
		out = w[0]
	}

	isTTY := false
	if f, ok := out.(*os.File); ok {
		fi, err := f.Stat()
		if err == nil && (fi.Mode()&os.ModeCharDevice) != 0 {
			isTTY = true
		}
	}

	return &TerminalSpinner{
		frames:   []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"},
		interval: 80 * time.Millisecond,
		writer:   out,
		isTTY:    isTTY,
	}
}

// Start displays the initial message and starts the animated spinner loop.
func (s *TerminalSpinner) Start(msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.message = msg
	if s.active {
		return
	}

	if !s.isTTY {
		fmt.Fprintf(s.writer, "-> %s\n", msg)
		s.active = true
		return
	}

	s.active = true
	s.stopChan = make(chan struct{})
	s.doneChan = make(chan struct{})

	go func() {
		defer close(s.doneChan)
		idx := 0
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()

		for {
			select {
			case <-s.stopChan:
				return
			case <-ticker.C:
				s.mu.Lock()
				if !s.active {
					s.mu.Unlock()
					return
				}
				frame := s.frames[idx%len(s.frames)]
				idx++
				fmt.Fprintf(s.writer, "\r\033[K%s %s", frame, s.message)
				s.mu.Unlock()
			}
		}
	}()
}

// Update updates the currently displayed message while spinning.
func (s *TerminalSpinner) Update(msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.message = msg
	if !s.isTTY && s.active {
		fmt.Fprintf(s.writer, "-> %s\n", msg)
	}
}

// Success stops the spinner and prints a checkmark success message.
func (s *TerminalSpinner) Success(msg string) {
	s.stopAnimation()
	if s.isTTY {
		fmt.Fprintf(s.writer, "\r\033[K✔ %s\n", msg)
	} else {
		fmt.Fprintf(s.writer, "✔ %s\n", msg)
	}
}

// Fail stops the spinner and prints a failure indicator message.
func (s *TerminalSpinner) Fail(msg string) {
	s.stopAnimation()
	if s.isTTY {
		fmt.Fprintf(s.writer, "\r\033[K✖ %s\n", msg)
	} else {
		fmt.Fprintf(s.writer, "✖ %s\n", msg)
	}
}

// Stop cleanly stops the spinner animation without printing a concluding message.
func (s *TerminalSpinner) Stop() {
	s.stopAnimation()
	if s.isTTY {
		fmt.Fprintf(s.writer, "\r\033[K")
	}
}

func (s *TerminalSpinner) stopAnimation() {
	s.mu.Lock()
	if !s.active {
		s.mu.Unlock()
		return
	}
	s.active = false
	if s.stopChan != nil {
		close(s.stopChan)
		s.mu.Unlock()
		<-s.doneChan
		return
	}
	s.mu.Unlock()
}
