package repl

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"
)

type observedReader struct {
	io.Reader
	ready chan struct{}
	once  sync.Once
}

func (r *observedReader) Read(p []byte) (int, error) {
	r.once.Do(func() { close(r.ready) })
	return r.Reader.Read(p)
}

func TestInput_CancelledReadDoesNotStealNextLine(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	source := &observedReader{Reader: reader, ready: make(chan struct{})}
	in := NewInput(source)
	defer in.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := in.ReadLine(ctx)
		done <- err
	}()
	select {
	case <-source.ready:
	case <-time.After(time.Second):
		t.Fatal("input reader did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancelled read, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("input cancellation blocked")
	}
	go func() { _, _ = io.WriteString(writer, "next command\n") }()
	nextCtx, nextCancel := context.WithTimeout(context.Background(), time.Second)
	defer nextCancel()
	line, err := in.ReadLine(nextCtx)
	if err != nil || line != "next command" {
		t.Fatalf("next line lost after cancellation: %q, %v", line, err)
	}
}
