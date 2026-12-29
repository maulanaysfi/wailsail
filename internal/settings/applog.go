package settings

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
)

const maxAppLogBytes = 5 << 20 // 5 MiB before rotating to .1

// OpenAppLog opens wailsail.log in the same directory as settingsPath,
// rotates it to wailsail.log.1 when it exceeds 5 MiB, and directs the
// standard logger to both stderr and the log file.
func OpenAppLog(settingsPath string) (io.Closer, string, error) {
	dir := filepath.Dir(settingsPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, "", fmt.Errorf("create log dir: %w", err)
	}
	logPath := filepath.Join(dir, "wailsail.log")
	if fi, err := os.Stat(logPath); err == nil && fi.Size() >= maxAppLogBytes {
		_ = os.Rename(logPath, logPath+".1")
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, "", fmt.Errorf("open app log: %w", err)
	}
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.SetOutput(io.MultiWriter(os.Stderr, f))
	return f, logPath, nil
}

// Log writes a frontend message (typically warn/error toasts) into the app log.
func (s *Service) Log(level, message string) {
	if level == "" {
		level = "info"
	}
	log.Printf("[frontend/%s] %s", level, message)
}
