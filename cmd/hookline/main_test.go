package main

import (
	"flag"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestFreshWithOccupiedPortPreservesHistory(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	dir := t.TempDir()
	t.Setenv("HOOKLINE_DATA_DIR", dir)
	path := filepath.Join(dir, "hookline.jsonl")
	const original = "{\"id\":\"original\"}"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	oldArgs, oldFlags := os.Args, flag.CommandLine
	defer func() { os.Args, flag.CommandLine = oldArgs, oldFlags }()
	port := strconv.Itoa(occupied.Addr().(*net.TCPAddr).Port)
	os.Args = []string{"hookline", "--fresh", "--port", port, "--theme", "mono"}
	flag.CommandLine = flag.NewFlagSet("hookline", flag.ContinueOnError)
	if err := run(); err == nil || !strings.Contains(err.Error(), "listening on") {
		t.Fatalf("expected a bind error, got %v", err)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != original {
		t.Fatalf("history = %q, error = %v", content, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "hookline.jsonl" {
		t.Fatalf("unexpected data directory contents: %v, %v", entries, err)
	}
}

func TestSaveConfigReplacesAndClearsReplayTarget(t *testing.T) {
	dir := t.TempDir()
	for _, want := range []string{"http://localhost:3000", "http://localhost:3001", ""} {
		if err := saveConfig(dir, appConfig{Target: want}); err != nil {
			t.Fatal(err)
		}
		if got := loadConfig(dir).Target; got != want {
			t.Fatalf("saved target = %q, want %q", got, want)
		}
	}
}

func TestSaveConfigReportsFailedReplacementAndCleansTempFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "config.json")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(dir, appConfig{Target: "http://localhost:3000"}); err == nil {
		t.Fatal("expected replacement to fail when config.json is a directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "config.json" || !entries[0].IsDir() {
		t.Fatalf("failed write should preserve the destination and remove the temp file: %v, %v", entries, err)
	}
}

// --sign validation happens at startup so a typo never silently sends
// unsigned replays; the error must name the bad value and list what is
// supported (the same three providers the flag help advertises).
func TestCheckSignProvider(t *testing.T) {
	if err := checkSignProvider(""); err != nil {
		t.Errorf("empty --sign means no re-signing, got error: %v", err)
	}
	for _, p := range []string{"cashfree", "github", "razorpay", "shopify", "stripe"} {
		if err := checkSignProvider(p); err != nil {
			t.Errorf("--sign %s should be accepted, got: %v", p, err)
		}
	}
	tests := []struct {
		name string
		val  string
	}{
		{"unknown provider", "slack"},
		{"case-sensitive ids", "Stripe"},
		{"empty-ish value", " "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := checkSignProvider(tc.val)
			if err == nil {
				t.Fatalf("--sign %q accepted, want flag error", tc.val)
			}
			if !strings.Contains(err.Error(), tc.val) {
				t.Errorf("error %q does not name the rejected value %q", err, tc.val)
			}
			for _, p := range []string{"cashfree", "github", "razorpay", "shopify", "stripe"} {
				if !strings.Contains(err.Error(), p) {
					t.Errorf("error %q does not list supported provider %q", err, p)
				}
			}
		})
	}
}
