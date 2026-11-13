package repl

import (
	"bufio"
	"context"
	"io"
	"strings"
	"sync"
)

// Input lets the REPL and approval prompts share one reader. Cancellation releases
// the caller, while the same worker handles the next read instead of competing
// with a leftover goroutine. At most one worker can remain blocked on the source.
type Input struct {
	reader *bufio.Reader
	lines  chan inputLine
	done   chan struct{}
	start  sync.Once
	stop   sync.Once
}

type inputLine struct {
	text string
	err  error
}

func NewInput(source io.Reader) *Input {
	return &Input{reader: bufio.NewReader(source), lines: make(chan inputLine), done: make(chan struct{})}
}

// Close stops delivery without closing the caller-owned source (such as stdin).
func (in *Input) Close() { in.stop.Do(func() { close(in.done) }) }

func (in *Input) ReadLine(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	in.start.Do(func() { go in.read() })
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-in.done:
		return "", io.EOF
	case line, ok := <-in.lines:
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if !ok {
			return "", io.EOF
		}
		return strings.TrimRight(line.text, "\r\n"), line.err
	}
}

func (in *Input) read() {
	defer close(in.lines)
	for {
		select {
		case <-in.done:
			return
		default:
		}
		text, err := in.reader.ReadString('\n')
		line := inputLine{text: text, err: err}
		if err == io.EOF && len(text) > 0 {
			line.err = nil
		}
		select {
		case <-in.done:
			return
		case in.lines <- line:
		}
		if err != nil {
			return
		}
	}
}
