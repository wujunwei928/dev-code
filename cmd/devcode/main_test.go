package main

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/wujunwei928/dev-code/internal/repl"
)

func TestTerminalApproval_CancelThenNewPrompt(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	in := repl.NewInput(reader)
	defer in.Close()
	askee := &terminalAskee{in: in, out: io.Discard}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan bool, 1)
	go func() { done <- askee.Confirm(ctx, "Write", nil) }()
	cancel()
	select {
	case approved := <-done:
		if approved {
			t.Fatal("cancelled prompt approved a tool")
		}
	case <-time.After(time.Second):
		t.Fatal("approval did not respond to cancellation")
	}
	// A late yes must still fail closed for the old cancelled prompt.
	go func() { _, _ = io.WriteString(writer, "yes\n") }()
	if askee.Confirm(ctx, "Write", nil) {
		t.Fatal("late input approved a cancelled prompt")
	}
	nextCtx, nextCancel := context.WithTimeout(context.Background(), time.Second)
	defer nextCancel()
	if line, err := in.ReadLine(nextCtx); err != nil || line != "yes" {
		t.Fatalf("late input was consumed by a cancelled prompt: %q, %v", line, err)
	}
	go func() { _, _ = io.WriteString(writer, "no\n") }()
	if askee.Confirm(nextCtx, "Write", nil) {
		t.Fatal("previous yes leaked into the new approval")
	}
}
