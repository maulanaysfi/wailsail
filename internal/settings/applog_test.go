package settings

import (
	"bytes"
	"errors"
	"testing"
)

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("invalid stderr handle")
}

func TestMultiLogWriterWritesFileWhenStderrFails(t *testing.T) {
	var buf bytes.Buffer
	w := multiLogWriter{file: &buf, stderr: failingWriter{}}
	msg := "wailsail started\n"
	n, err := w.Write([]byte(msg))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n != len(msg) || buf.String() != msg {
		t.Fatalf("file buffer got %q (n=%d), want %q", buf.String(), n, msg)
	}
}
