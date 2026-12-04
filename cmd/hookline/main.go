// Command hookline runs the webhook inspector TUI: a local HTTP capture
// listener plus a terminal interface for inspecting, replaying and editing
// inbound deliveries. See docs/ARCHITECTURE.md for how the pieces fit.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/listener"
	"github.com/DJJW26/hookline/internal/replay"
	"github.com/DJJW26/hookline/internal/sign"
	"github.com/DJJW26/hookline/internal/store"
	"github.com/DJJW26/hookline/internal/style"
	"github.com/DJJW26/hookline/internal/ui"
)

// version is set at build time via -ldflags "-X main.version=…". When the
// binary was built by `go install module@version` (no ldflags), it falls
// back to the version Go recorded in the build info.
var version = "dev"

const (
	captureQueueEntries   = 1024
	captureQueueBodyBytes = 64 << 20
)

func main() {
	if version == "dev" || version == "" {
		if info, ok := debug.ReadBuildInfo(); ok &&
			info.Main.Version != "" && info.Main.Version != "(devel)" {
			version = info.Main.Version
		}
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "hookline:", err)
		os.Exit(1)
	}
}

func run() (runErr error) {
	if len(os.Args) > 1 && os.Args[1] == "fixture" {
		return runFixture(os.Args[2:], os.Stdout)
	}
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: hookline [flags] | hookline fixture replay --help")
		flag.PrintDefaults()
	}
	var (
		port         = flag.Int("port", 4040, "port to listen on")
		bind         = flag.String("bind", "127.0.0.1", "address to bind")
		status       = flag.Int("status", 200, "status code the listener replies with")
		target       = flag.String("target", "", "default replay target, e.g. http://localhost:3000")
		themeID      = flag.String("theme", "auto", "theme: auto, "+strings.Join(style.IDs(), ", "))
		signP        = flag.String("sign", "", "re-sign replayed bodies for a provider: "+strings.Join(sign.Supported(), ", "))
		fresh        = flag.Bool("fresh", false, "start with an empty history")
		showVer      = flag.Bool("version", false, "print version and exit")
		reduceMotion = flag.Bool("reduce-motion", false, "use static activity indicators")
	)
	flag.Parse()

	if *showVer {
		fmt.Println("hookline", version)
		return nil
	}
	if err := checkSignProvider(*signP); err != nil {
		return err
	}
	if err := replay.ValidateTarget(*target); err != nil {
		return fmt.Errorf("--target: %w", err)
	}
	if err := listener.ValidateStatus(*status); err != nil {
		return fmt.Errorf("--status: %w", err)
	}
	// The webhook secret never rides on the command line (it would leak
	// into shell history); it comes from the environment instead.
	signSecret := os.Getenv("HOOKLINE_SIGN_SECRET")

	theme, err := style.Detect(*themeID)
	if err != nil {
		return fmt.Errorf("%w (available: %s)", err, strings.Join(style.IDs(), ", "))
	}
	autoTheme := theme
	if *themeID != "" && *themeID != "auto" {
		autoTheme, err = style.Detect("auto")
		if err != nil {
			return err
		}
	}

	dataDir, err := resolveDataDir()
	if err != nil {
		return err
	}
	captures := &captureHistory{
		events: make(chan ui.CaptureEvent, captureQueueEntries),
	}
	ln, err := listener.Bind(listener.Config{
		Host:       *bind,
		Port:       *port,
		Status:     *status,
		OnDelivery: captures.record,
	})
	if err != nil {
		return fmt.Errorf("listening on %s:%d: %w (is the port taken? try --port)", *bind, *port, err)
	}

	st, err := store.Open(dataDir)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := ln.Stop(ctx); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("stopping listener: %w", err))
		} else {
			close(captures.events)
		}
		if st != nil {
			_ = st.Close()
		}
	}()
	if err != nil {
		return fmt.Errorf("opening store in %s: %w", dataDir, err)
	}
	captures.store = st
	if *fresh {
		// Rotate, never destroy: the previous history is kept aside as
		// hookline-<timestamp>.jsonl (5 most recent backups retained).
		if _, err := st.Rotate(5); err != nil {
			return fmt.Errorf("rotating history: %w", err)
		}
	}
	history, err := st.LoadLast(200)
	if err != nil {
		// History is a convenience, never fatal: start empty instead.
		history = nil
	}

	// Replay target: --target wins, otherwise the last one used (persisted
	// in the data dir) so a new terminal never starts targetless.
	cfgFile := loadConfig(dataDir)
	targetURL := *target
	if targetURL == "" {
		if err := replay.ValidateTarget(cfgFile.Target); err != nil {
			fmt.Fprintf(os.Stderr, "hookline: ignoring invalid saved replay target: %v\n", err)
		} else {
			targetURL = cfgFile.Target
		}
	}
	if *target != "" && targetURL != cfgFile.Target {
		updated := cfgFile
		updated.Target = targetURL
		if err := saveConfig(dataDir, updated); err != nil {
			fmt.Fprintf(os.Stderr, "hookline: could not save --target (using it for this session): %v\n", err)
		} else {
			cfgFile = updated
		}
	}

	model := ui.New(ui.Config{
		Version:              version,
		ListenURL:            ln.URL(),
		Events:               captures.events,
		OnCaptureDequeued:    captures.dequeued,
		Initial:              history,
		Target:               targetURL,
		Dropped:              &captures.dropped,
		HistoryWriteFailures: &captures.writeFailures,
		OnClear:              captures.clear,
		TargetSave: func(t string) error {
			updated := cfgFile
			updated.Target = t
			if err := saveConfig(dataDir, updated); err != nil {
				return err
			}
			cfgFile = updated
			return nil
		},
		SignProvider: *signP,
		SignSecret:   signSecret,
		ReduceMotion: *reduceMotion,
		Runtime: ui.RuntimeSettings{
			Theme: *themeID, AutoTheme: autoTheme,
			Bind: ln.BindAddress(), Port: ln.Port(), Status: ln.Status(),
			SetStatus: ln.SetStatus,
		},
	}, style.New(theme), theme)

	// Bubble Tea installs its own SIGINT/SIGTERM handlers that restore the
	// terminal; nothing extra is needed here.
	prog := tea.NewProgram(model, tea.WithAltScreen(), tea.WithMouseCellMotion())
	ln.Serve()

	if _, err := prog.Run(); err != nil && !errors.Is(err, tea.ErrProgramKilled) {
		return fmt.Errorf("running interface: %w", err)
	}
	return nil
}

// captureHistory serializes append-and-enqueue with clear so a queued
// delivery always belongs to the same generation as its history write.
type captureHistory struct {
	mu            sync.Mutex
	store         *store.Store
	events        chan ui.CaptureEvent
	bodyBudget    int64
	queuedBytes   atomic.Int64
	generation    uint64
	dropped       atomic.Int64
	writeFailures atomic.Int64
}

func (h *captureHistory) record(d delivery.Delivery) {
	h.mu.Lock()
	defer h.mu.Unlock()
	err := h.store.Append(d)
	if err != nil {
		h.writeFailures.Add(1)
	}
	// Include the backing capacity because truncation can leave a small
	// slice sharing a larger allocation. This budget covers only the
	// channel, so it is released as the UI drains each event into a batch.
	if h.bodyBudget <= 0 {
		h.bodyBudget = captureQueueBodyBytes
	}
	bodyBytes := int64(cap(d.Body))
	if bodyBytes > h.bodyBudget-h.queuedBytes.Load() {
		h.dropped.Add(1)
		return
	}
	h.queuedBytes.Add(bodyBytes)
	select {
	case h.events <- ui.CaptureEvent{Delivery: d, HistoryError: err, HistoryGeneration: h.generation}:
	default:
		h.queuedBytes.Add(-bodyBytes)
		h.dropped.Add(1)
	}
}

func (h *captureHistory) dequeued(event ui.CaptureEvent) {
	h.queuedBytes.Add(-int64(cap(event.Delivery.Body)))
}

func (h *captureHistory) clear() (uint64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.store.Clear(); err != nil {
		return h.generation, err
	}
	h.generation++
	return h.generation, nil
}

// checkSignProvider validates the --sign flag value at startup: unknown
// providers are a flag error listing what is supported, so a typo never
// silently sends unsigned replays.
func checkSignProvider(p string) error {
	if p == "" {
		return nil
	}
	for _, known := range sign.Supported() {
		if p == known {
			return nil
		}
	}
	return fmt.Errorf("--sign %q: unknown provider (supported: %s)",
		p, strings.Join(sign.Supported(), ", "))
}

// appConfig is the small persisted settings file in the data dir. Fields
// are optional; a missing or corrupt file means defaults.
type appConfig struct {
	Target string `json:"target,omitempty"`
}

func loadConfig(dataDir string) appConfig {
	raw, err := os.ReadFile(filepath.Join(dataDir, "config.json"))
	if err != nil {
		return appConfig{}
	}
	var c appConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return appConfig{}
	}
	return c
}

func saveConfig(dataDir string, c appConfig) error {
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dataDir, ".config-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(raw)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dataDir, "config.json"))
}

// resolveDataDir honours HOOKLINE_DATA_DIR, then falls back to the
// platform data location (LOCALAPPDATA on Windows, XDG_DATA_HOME elsewhere).
func resolveDataDir() (string, error) {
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
