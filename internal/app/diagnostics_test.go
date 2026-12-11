package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiagnosticLogIsBoundedAndNeverKeepsHTTPDiagnosticText(t *testing.T) {
	dir := t.TempDir()
	logger, f, err := openDiagnostics(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	logger.Debug("ignored debug data")
	diagnostic(logger, "settings_read_failed")
	counter := &listenerLogCounter{log: logger}
	_, _ = counter.Write([]byte("private capture payload and token"))
	for range 11000 {
		logger.Warn("synthetic_warning", "id", strings.Repeat("x", 100))
	}
	if err := f.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "hookline.log"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if len(raw) > diagnosticLimit || !strings.Contains(text, "settings_read_failed") ||
		!strings.Contains(text, "http_server_diagnostic") || !strings.HasSuffix(text, "\n") ||
		strings.Contains(text, "private capture") || strings.Contains(text, "ignored debug data") {
		t.Fatalf("diagnostic log violated its bounds or redaction policy (%d bytes)", len(raw))
	}
}
