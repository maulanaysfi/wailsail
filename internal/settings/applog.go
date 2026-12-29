package settings

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
)

const maxAppLogBytes = 5 << 20 // 5 MiB before rotating to .1

// multiLogWriter writes to the file unconditionally and best-effort mirrors to
// stderr. Standard io.MultiWriter stops on the first error, which leaves the
// log file blank on Windows GUI builds where os.Stderr has no valid handle.
type multiLogWriter struct {
	file   io.Writer
	stderr io.Writer
}

func (w multiLogWriter) Write(p []byte) (int, error) {
	if w.stderr != nil {
		_, _ = w.stderr.Write(p)
	}
	return w.file.Write(p)
}

// OpenAppLog opens wailsail.log in the same directory as settingsPath,
// rotates it to wailsail.log.1 when it exceeds 5 MiB, and directs the
// standard logger to both stderr and the log file.
func OpenAppLog(settingsPath string) (io.Closer, io.Writer, string, error) {
	dir := filepath.Dir(settingsPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, "", fmt.Errorf("create log dir: %w", err)
	}
	logPath := filepath.Join(dir, "wailsail.log")
	if fi, err := os.Stat(logPath); err == nil && fi.Size() >= maxAppLogBytes {
		_ = os.Rename(logPath, logPath+".1")
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, nil, "", fmt.Errorf("open app log: %w", err)
	}
	w := multiLogWriter{file: f, stderr: os.Stderr}
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.SetOutput(w)
	return f, w, logPath, nil
}

// Log writes a frontend message (typically warn/error toasts) into the app log.
func (s *Service) Log(level, message string) {
	if level == "" {
		level = "info"
	}
	log.Printf("[frontend/%s] %s", level, message)
}
