package tool

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCancelledFileToolsDoNotModifyFiles(t *testing.T) {
	for _, name := range []string{"Write", "Edit"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "file.txt")
			if err := os.WriteFile(path, []byte("original"), 0o644); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			var err error
			if name == "Write" {
				_, err = NewWrite(dir).Run(ctx, mustJSON(t, WriteInput{Path: "file.txt", Content: "changed"}))
			} else {
				_, err = NewEdit(dir).Run(ctx, mustJSON(t, EditInput{Path: "file.txt", OldString: "original", NewString: "changed"}))
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected cancellation, got %v", err)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != "original" {
				t.Fatalf("cancelled file operation changed contents: %q, %v", got, err)
			}
		})
	}
}
