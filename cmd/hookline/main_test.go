package main

import (
	"flag"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/DJJW26/hookline/internal/config"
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

// --sign validation happens at startup so a typo never silently sends
// unsigned replays; the error must name the bad value and list what is
// supported (the same three providers the flag help advertises).
func TestCheckSignProvider(t *testing.T) {
	if err := config.ValidateSignProvider(""); err != nil {
		t.Errorf("empty --sign means no re-signing, got error: %v", err)
	}
	for _, p := range []string{"cashfree", "github", "razorpay", "shopify", "stripe"} {
		if err := config.ValidateSignProvider(p); err != nil {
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
			err := config.ValidateSignProvider(tc.val)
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
