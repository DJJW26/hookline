// Command hookline runs the webhook inspector TUI: a local HTTP capture
// listener plus a terminal interface for inspecting, replaying and editing
// inbound deliveries. See docs/ARCHITECTURE.md for how the pieces fit.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime/debug"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/app"
	"github.com/DJJW26/hookline/internal/config"
	"github.com/DJJW26/hookline/internal/sign"
	"github.com/DJJW26/hookline/internal/style"
	"github.com/DJJW26/hookline/internal/ui"
)

// version is set at build time via -ldflags "-X main.version=…". When the
// binary was built by `go install module@version` (no ldflags), it falls
// back to the version Go recorded in the build info.
var version = "dev"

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
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "fixture":
			return runFixture(os.Args[2:], os.Stdout)
		case "inspect":
			return runInspect(os.Args[2:], os.Stdout)
		}
	}
	flag.Usage = func() {
		_, _ = fmt.Fprintln(flag.CommandLine.Output(), "Usage: hookline [flags] | hookline fixture replay --help | hookline inspect --help")
		flag.PrintDefaults()
	}
	defaults := config.Defaults()
	flag.Int("port", defaults.Port, "port to listen on")
	flag.String("bind", defaults.Bind, "address to bind")
	flag.Int("status", defaults.Status, "status code the listener replies with")
	flag.String("target", defaults.Target, "default replay target, e.g. http://localhost:3000")
	forward := flag.String("forward", "", "capture and forward to a loopback HTTP(S) base URL, returning its response")
	flag.String("theme", defaults.Theme, "theme: auto, "+strings.Join(style.IDs(), ", "))
	flag.String("sign", defaults.Sign, "re-sign replayed bodies for a provider: "+strings.Join(sign.Supported(), ", "))
	flag.Bool("reduce-motion", defaults.ReduceMotion, "use static activity indicators")
	flag.Bool("debug", defaults.Debug, "write diagnostic details to hookline.log")
	flag.Int("stored-body-bytes", defaults.Limits.StoredBodyBytes, "maximum bytes kept per saved request body")
	flag.Int64("history-bytes", defaults.Limits.HistoryBytes, "active history size in bytes before rotation")
	fresh := flag.Bool("fresh", false, "start with an empty history")
	showVer := flag.Bool("version", false, "print version and exit")
	if err := flag.CommandLine.Parse(os.Args[1:]); err != nil {
		return err
	}

	if *showVer {
		fmt.Println("hookline", version)
		return nil
	}
	// The webhook secret never rides on the command line (it would leak
	// into shell history); it comes from the environment instead.
	signSecret := os.Getenv("HOOKLINE_SIGN_SECRET")
	overrides := make(map[string]string)
	flag.Visit(func(f *flag.Flag) { overrides[f.Name] = f.Value.String() })
	session, err := app.Open(app.Options{
		Overrides: overrides, Fresh: *fresh, ForwardTarget: *forward, ValidateTheme: checkTheme,
	})
	if err != nil {
		return err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		runErr = errors.Join(runErr, session.Close(ctx))
	}()

	settings := session.Settings()
	theme, err := style.Detect(settings.Theme)
	if err != nil {
		return err
	}
	autoTheme, err := style.Detect("auto")
	if err != nil {
		return err
	}
	initial, warnings := session.InitialHistory()
	for _, warning := range warnings {
		fmt.Fprintln(os.Stderr, "hookline:", style.EscapeInline(warning))
	}
	counts := session.Counters()
	model := ui.New(ui.Config{
		Version: version, ListenURL: session.URL(), ListenerErrors: session.ServeErrors(),
		ListenerLogEntries: counts.ListenerLogEntries, Events: session.Events(),
		OnCaptureDequeued: session.Dequeued, Initial: initial.Deliveries, InitialReplayAttempts: initial.Attempts,
		OlderHistory:   olderHistory(session, initial.Next),
		StartupWarning: strings.Join(warnings, " · "), Diagnostic: session.Diagnostic,
		Target: session.Target(), Dropped: counts.Dropped, HistoryWriteFailures: counts.HistoryWriteFailures,
		OnClear: session.Clear, TargetSave: session.SetTarget, Replay: session.RunReplay,
		SaveSettings: session.SavePreferences,
		SignProvider: settings.Sign, SignSecret: signSecret, ReduceMotion: settings.ReduceMotion,
		Runtime: ui.RuntimeSettings{
			Theme: settings.Theme, AutoTheme: autoTheme, Bind: session.BindAddress(),
			Port: session.Port(), Status: settings.Status, Forwarding: *forward != "",
		},
	}, style.New(theme), theme)

	prog := tea.NewProgram(model, tea.WithAltScreen(), tea.WithMouseCellMotion())
	if _, err := prog.Run(); err != nil && !errors.Is(err, tea.ErrProgramKilled) {
		return fmt.Errorf("running interface: %w", err)
	}
	return nil
}

func checkTheme(id string) error {
	if _, err := style.Detect(id); err != nil {
		return fmt.Errorf("%w (available: %s)", err, strings.Join(style.IDs(), ", "))
	}
	return nil
}
