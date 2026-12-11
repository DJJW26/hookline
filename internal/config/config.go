// Package config loads Hookline settings and saves individual preferences.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/DJJW26/hookline/internal/listener"
	"github.com/DJJW26/hookline/internal/replay"
	"github.com/DJJW26/hookline/internal/sign"
	"github.com/DJJW26/hookline/internal/store"
)

// Config contains the effective settings for a session. Credentials are read
// separately from the environment and cannot be represented in the saved file.
type Config struct {
	Bind, Target, Theme, Sign string
	Port, Status              int
	ReduceMotion, Debug       bool
	Limits                    store.Limits
}

func Defaults() Config {
	return Config{
		Bind: "127.0.0.1", Port: 4040, Status: 200, Theme: "auto",
		Limits: store.DefaultLimits(),
	}
}

// Preferences changes only the fields the operator explicitly saves.
// Pointers distinguish an omitted field from clearing or disabling a value.
type Preferences struct {
	Target       *string `json:"target,omitempty"`
	Theme        *string `json:"theme,omitempty"`
	Status       *int    `json:"status,omitempty"`
	Sign         *string `json:"sign,omitempty"`
	ReduceMotion *bool   `json:"reduce_motion,omitempty"`
}

type savedConfig struct {
	Preferences
	Bind   *string     `json:"bind,omitempty"`
	Port   *int        `json:"port,omitempty"`
	Limits savedLimits `json:"limits,omitzero"`
}

type savedLimits struct {
	StoredBodyBytes *int   `json:"stored_body_bytes,omitempty"`
	HistoryBytes    *int64 `json:"history_bytes,omitempty"`
}

// Load resolves defaults, saved values, environment, and explicitly visited
// flags in ascending order. Invalid saved values fall back with a warning.
func Load(dataDir string, lookupEnv func(string) (string, bool), flags map[string]string, validateTheme func(string) error) (Config, []string, error) {
	cfg := Defaults()
	saved, readErr := loadConfig(dataDir)
	r := resolver{lookupEnv: lookupEnv, flags: flags}
	if readErr != nil {
		r.warnings = append(r.warnings, readErr.Error())
	}
	resolve(&r, "bind", &cfg.Bind, saved.Bind, asString, nil)
	resolve(&r, "port", &cfg.Port, saved.Port, strconv.Atoi, validatePort)
	resolve(&r, "status", &cfg.Status, saved.Status, strconv.Atoi, listener.ValidateStatus)
	resolve(&r, "target", &cfg.Target, saved.Target, asString, replay.ValidateTarget)
	resolve(&r, "theme", &cfg.Theme, saved.Theme, asString, validateTheme)
	resolve(&r, "sign", &cfg.Sign, saved.Sign, asString, ValidateSignProvider)
	resolve(&r, "reduce-motion", &cfg.ReduceMotion, saved.ReduceMotion, strconv.ParseBool, nil)
	resolve(&r, "stored-body-bytes", &cfg.Limits.StoredBodyBytes, saved.Limits.StoredBodyBytes, strconv.Atoi, store.ValidateStoredBodyBytes)
	resolve(&r, "history-bytes", &cfg.Limits.HistoryBytes, saved.Limits.HistoryBytes, parseInt64, store.ValidateHistoryBytes)
	resolve(&r, "debug", &cfg.Debug, nil, strconv.ParseBool, nil)
	return cfg, r.warnings, r.err
}

type resolver struct {
	lookupEnv func(string) (string, bool)
	flags     map[string]string
	warnings  []string
	err       error
}

func resolve[T any](r *resolver, flag string, dst, saved *T, parse func(string) (T, error), validate func(T) error) {
	if r.err != nil {
		return
	}
	env := "HOOKLINE_" + strings.ToUpper(strings.ReplaceAll(flag, "-", "_"))
	source := "--" + flag
	raw, set := r.flags[flag]
	if !set {
		source = env
		raw, set = r.lookupEnv(env)
	}
	if set {
		value, err := parse(raw)
		if err != nil {
			r.err = fmt.Errorf("%s: invalid value", source)
			return
		}
		if validate != nil {
			if err := validate(value); err != nil {
				r.err = fmt.Errorf("%s: %w", source, err)
				return
			}
		}
		*dst = value
		return
	}
	if saved != nil {
		if validate != nil && validate(*saved) != nil {
			r.warnings = append(r.warnings, "ignoring invalid saved setting for --"+flag)
			return
		}
		*dst = *saved
	}
}

func asString(text string) (string, error)  { return text, nil }
func parseInt64(text string) (int64, error) { return strconv.ParseInt(text, 10, 64) }

func validatePort(port int) error {
	if port < 0 || port > 65535 {
		return errors.New("port must be between 0 and 65535")
	}
	return nil
}

func ValidateSignProvider(provider string) error {
	if provider == "" || slices.Contains(sign.Supported(), provider) {
		return nil
	}
	return fmt.Errorf("unknown provider %q (supported: %s)", provider, strings.Join(sign.Supported(), ", "))
}

func loadConfig(dataDir string) (savedConfig, error) {
	raw, err := os.ReadFile(filepath.Join(dataDir, "config.json")) // #nosec G304 -- The operator selects the data directory and the filename is fixed.
	if errors.Is(err, os.ErrNotExist) {
		return savedConfig{}, nil
	}
	if err != nil {
		return savedConfig{}, fmt.Errorf("could not read saved settings: %w", err)
	}
	var c *savedConfig
	if err := json.Unmarshal(raw, &c); err != nil || c == nil {
		return savedConfig{}, errors.New("saved settings must be a valid JSON object")
	}
	return *c, nil
}

// Save merges preferences into the latest saved config. The caller must hold
// the session's settings lock and exclusive lease on the data directory.
func Save(dataDir string, change Preferences, validateTheme func(string) error) error {
	if err := change.validate(validateTheme); err != nil {
		return err
	}
	current, err := loadConfig(dataDir)
	if err != nil {
		return err
	}
	merge(&current.Target, change.Target)
	merge(&current.Theme, change.Theme)
	merge(&current.Status, change.Status)
	merge(&current.Sign, change.Sign)
	merge(&current.ReduceMotion, change.ReduceMotion)
	return saveConfig(dataDir, current)
}

func merge[T any](current **T, change *T) {
	if change != nil {
		*current = change
	}
}

func (p Preferences) validate(validateTheme func(string) error) error {
	if p.Target != nil {
		if err := replay.ValidateTarget(*p.Target); err != nil {
			return err
		}
	}
	if p.Theme != nil && validateTheme != nil {
		if err := validateTheme(*p.Theme); err != nil {
			return err
		}
	}
	if p.Status != nil {
		if err := listener.ValidateStatus(*p.Status); err != nil {
			return err
		}
	}
	if p.Sign != nil {
		return ValidateSignProvider(*p.Sign)
	}
	return nil
}

func saveConfig(dataDir string, c savedConfig) error {
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dataDir, ".config-*.json")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }() // Best-effort cleanup after save or failure.
	_, writeErr := file.Write(raw)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dataDir, "config.json"))
}

// ResolveDataDir honours HOOKLINE_DATA_DIR, then falls back to the
// platform data location (LOCALAPPDATA on Windows, XDG_DATA_HOME elsewhere).
func ResolveDataDir() (string, error) {
	if dir := os.Getenv("HOOKLINE_DATA_DIR"); dir != "" {
		return dir, nil
	}
	if runtime.GOOS == "windows" {
		if base := os.Getenv("LOCALAPPDATA"); base != "" {
			return filepath.Join(base, "hookline"), nil
		}
	}
	if base := os.Getenv("XDG_DATA_HOME"); base != "" {
		return filepath.Join(base, "hookline"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolving data directory: %w", err)
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(home, "AppData", "Local", "hookline"), nil
	}
	return filepath.Join(home, ".local", "share", "hookline"), nil
}
