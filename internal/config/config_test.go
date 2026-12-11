package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadConfigurationPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		env, flags map[string]string
		want       int
	}{
		{name: "default", want: 200},
		{name: "file", file: `{"status": 201}`, want: 201},
		{name: "environment", file: `{"status": 201}`, env: map[string]string{"HOOKLINE_STATUS": "202"}, want: 202},
		{name: "flag", file: `{"status": 201}`, env: map[string]string{"HOOKLINE_STATUS": "invalid"}, flags: map[string]string{"status": "204"}, want: 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.file != "" {
				if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(tc.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			lookup := func(key string) (string, bool) { value, ok := tc.env[key]; return value, ok }
			cfg, warnings, err := Load(dir, lookup, tc.flags, nil)
			if err != nil || len(warnings) != 0 || cfg.Status != tc.want {
				t.Fatalf("got status %d, warnings %v, error %v; want %d", cfg.Status, warnings, err, tc.want)
			}
		})
	}
}

func TestSaveConfigReplacesAndClearsReplayTarget(t *testing.T) {
	dir := t.TempDir()
	for _, want := range []string{"http://localhost:3000", "http://localhost:3001", ""} {
		if err := Save(dir, Preferences{Target: &want}, nil); err != nil {
			t.Fatal(err)
		}
		if got, err := loadConfig(dir); err != nil || got.Target == nil || *got.Target != want {
			t.Fatalf("saved config = %#v, want target %q (error %v)", got, want, err)
		}
	}
}

func TestLoadConfigDistinguishesMissingUnreadableAndInvalidSettings(t *testing.T) {
	dir := t.TempDir()
	cfg, err := loadConfig(dir)
	if err != nil || cfg != (savedConfig{}) {
		t.Fatalf("missing config = %#v, %v", cfg, err)
	}
	path := filepath.Join(dir, "config.json")
	for _, raw := range []string{`{"target": "sensitive-value",`, "null", "[]"} {
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadConfig(dir); err == nil || !strings.Contains(err.Error(), "valid JSON object") || strings.Contains(err.Error(), "sensitive-value") {
			t.Fatalf("invalid file returned %v", err)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfig(dir); err == nil || !strings.Contains(err.Error(), "could not read saved settings") {
		t.Fatalf("unreadable file returned %v", err)
	}
}

func TestSaveConfigReportsFailedReplacementAndCleansTempFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "config.json")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(dir, savedConfig{}); err == nil {
		t.Fatal("expected replacement to fail when config.json is a directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "config.json" || !entries[0].IsDir() {
		t.Fatalf("failed write should preserve the destination and remove the temp file: %v, %v", entries, err)
	}
}
