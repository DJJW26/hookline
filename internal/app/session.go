// Package app composes a Hookline capture session independently of its UI.
package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DJJW26/hookline/internal/capture"
	"github.com/DJJW26/hookline/internal/config"
	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/listener"
	"github.com/DJJW26/hookline/internal/replay"
	"github.com/DJJW26/hookline/internal/store"
)

type Options struct {
	DataDir       string
	Overrides     map[string]string
	Fresh         bool
	ForwardTarget string
	ValidateTheme func(string) error
}

type Session struct {
	listener *listener.Listener
	history  *captureHistory
	pipeline *capture.Hub
	replays  *replay.Engine
	logs     listenerLogCounter
	logger   *slog.Logger
	logFile  *diagnosticFile

	dataDir  string
	initial  store.Page
	warnings []string

	settingsMu     sync.Mutex
	settings       config.Config
	settingsClosed atomic.Bool
	validateTheme  func(string) error
	replayMu       sync.Mutex
	replayJobs     sync.WaitGroup
	replayClosing  bool
	closeOnce      sync.Once
	closeErr       error
}

// Open binds the port before touching history, then starts a running session.
func Open(opts Options) (_ *Session, openErr error) {
	dir := opts.DataDir
	if dir == "" {
		var err error
		dir, err = config.ResolveDataDir()
		if err != nil {
			return nil, err
		}
	}
	settings, warnings, err := config.Load(dir, os.LookupEnv, opts.Overrides, opts.ValidateTheme)
	if err != nil {
		return nil, err
	}
	s := &Session{
		dataDir: dir, settings: settings, warnings: warnings, validateTheme: opts.ValidateTheme,
		history: &captureHistory{events: make(chan capture.Event, captureQueueEntries)},
	}
	ln, err := listener.Bind(listener.Config{
		Host: settings.Bind, Port: settings.Port, Status: settings.Status,
		ForwardTarget: opts.ForwardTarget,
		Admit:         func(d delivery.Delivery) bool { return s.pipeline.Offer(d) },
		ErrorLog:      log.New(&s.logs, "", 0),
	})
	if err != nil {
		var listenErr *net.OpError
		if errors.As(err, &listenErr) {
			return nil, fmt.Errorf("listening on %s:%d: %w (is the port taken? try --port)", settings.Bind, settings.Port, err)
		}
		return nil, err
	}
	s.listener = ln
	defer func() {
		if openErr != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			openErr = errors.Join(openErr, s.Close(ctx))
		}
	}()
	st, err := store.OpenWithLimits(dir, settings.Limits)
	if err != nil {
		return nil, fmt.Errorf("opening store in %s: %w", dir, err)
	}
	s.history.store = st
	s.logger, s.logFile, err = openDiagnostics(dir, settings.Debug)
	if err != nil {
		s.warnings = append(s.warnings, "could not open diagnostic log")
	}
	s.logs.log, s.history.log = s.logger, s.logger
	if s.logger != nil {
		s.logger.Debug("session_started")
	}
	if len(warnings) != 0 {
		s.Diagnostic("settings_read_failed")
	}
	if opts.Fresh {
		if _, err := st.Rotate(5); err != nil {
			s.Diagnostic("history_rotation_failed")
			var retention *store.RetentionError
			if !errors.As(err, &retention) {
				return nil, fmt.Errorf("rotating history: %w", err)
			}
			s.warnings = append(s.warnings, err.Error())
		}
	}
	s.initial, err = st.RecentPage(200)
	if err != nil {
		s.Diagnostic("history_read_failed")
		s.warnings = append(s.warnings, "could not read all saved history: "+err.Error())
	}
	if _, explicit := opts.Overrides["target"]; explicit {
		if err := s.SetTarget(settings.Target); err != nil {
			s.warnings = append(s.warnings, "could not save --target (using it for this session): "+err.Error())
		}
	}
	s.pipeline = capture.New(64, captureQueueBodyBytes, s.history.record, nil)
	s.replays = replay.NewEngine(4, 32)
	ln.Serve()
	return s, nil
}

func (s *Session) URL() string              { return s.listener.URL() }
func (s *Session) BindAddress() string      { return s.listener.BindAddress() }
func (s *Session) Port() int                { return s.listener.Port() }
func (s *Session) Status() int              { return s.listener.Status() }
func (s *Session) SetStatus(code int) error { return s.listener.SetStatus(code) }
func (s *Session) ServeErrors() <-chan error {
	return s.listener.ServeErrors()
}

// InitialHistory hands over the startup page and its continuation. Call
// once when attaching the session's consumer.
func (s *Session) InitialHistory() (store.Page, []string) {
	history, warnings := s.initial, s.warnings
	s.initial, s.warnings = store.Page{}, nil
	return history, warnings
}

func (s *Session) LoadBefore(cursor *store.Cursor, n int) (store.Page, error) {
	return s.history.store.BeforePage(cursor, n)
}

// Events has one consumer. After receiving an event, call Dequeued to
// release its reserved space in the live queue.
func (s *Session) Events() <-chan capture.Event { return s.history.events }
func (s *Session) Dequeued(event capture.Event) { s.history.dequeued(event) }

// Counters exposes live read-only counts to a session consumer.
type Counters struct {
	Dropped, HistoryWriteFailures, ListenerLogEntries *atomic.Int64
}

func (s *Session) Counters() Counters {
	return Counters{&s.history.dropped, &s.history.writeFailures, &s.logs.Int64}
}

func (s *Session) Clear() (generation uint64, err error) {
	if queueErr := s.pipeline.Barrier(func() {
		generation, err = s.history.clear()
	}); queueErr != nil {
		return 0, queueErr
	}
	return generation, err
}

func (s *Session) Target() string {
	return s.Settings().Target
}

func (s *Session) SetTarget(target string) error {
	return s.SavePreferences(config.Preferences{Target: &target})
}

// Settings returns the effective settings and current listener status.
func (s *Session) Settings() config.Config {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	value := s.settings
	value.Status = s.listener.Status()
	return value
}

// SavePreferences serializes concurrent updates while this session owns the
// data directory. The live listener status changes only after the save.
func (s *Session) SavePreferences(change config.Preferences) error {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if s.settingsClosed.Load() {
		return errors.New("settings are closed")
	}
	if err := config.Save(s.dataDir, change, s.validateTheme); err != nil {
		s.Diagnostic("settings_write_failed")
		return err
	}
	if change.Target != nil {
		s.settings.Target = *change.Target
	}
	if change.Theme != nil {
		s.settings.Theme = *change.Theme
	}
	if change.Sign != nil {
		s.settings.Sign = *change.Sign
	}
	if change.ReduceMotion != nil {
		s.settings.ReduceMotion = *change.ReduceMotion
	}
	if change.Status != nil {
		return s.listener.SetStatus(*change.Status)
	}
	return nil
}

// Replay sends to the target already reviewed by the caller.
func (s *Session) Replay(ctx context.Context, target string, d delivery.Delivery, opts ...replay.Option) (replay.Result, error) {
	s.history.mu.Lock()
	generation := s.history.generation
	s.history.mu.Unlock()
	outcome := s.RunReplay(ctx, generation, replay.Job{Delivery: d, Target: target, Options: opts})
	return outcome.Result, outcome.Err
}

// RunReplay sends a reviewed job and records its outcome in the matching
// history generation. A job from before a clear cannot recreate that history.
func (s *Session) RunReplay(ctx context.Context, generation uint64, job replay.Job) replay.Outcome {
	s.replayMu.Lock()
	if s.replayClosing {
		s.replayMu.Unlock()
		return replay.Outcome{JobID: job.ID, DeliveryID: job.Delivery.ID, Err: replay.ErrEngineClosed, At: time.Now()}
	}
	s.replayJobs.Add(1)
	s.replayMu.Unlock()
	defer s.replayJobs.Done()

	s.history.mu.Lock()
	stale := generation != s.history.generation
	s.history.mu.Unlock()
	if stale {
		return replay.Outcome{JobID: job.ID, DeliveryID: job.Delivery.ID, Err: context.Canceled, At: time.Now()}
	}
	outcome := s.replays.Run(ctx, job)
	if outcome.DeliveryID != "" && !errors.Is(outcome.Err, replay.ErrQueueFull) &&
		!errors.Is(outcome.Err, replay.ErrEngineClosed) {
		attempt := replay.Summarize(outcome.DeliveryID, outcome.At, outcome.Result, outcome.Err)
		s.history.recordReplay(generation, attempt)
	}
	return outcome
}

func (s *Session) stopReplays(ctx context.Context) error {
	s.replayMu.Lock()
	s.replayClosing = true
	s.replayMu.Unlock()
	done := make(chan struct{})
	go func() {
		s.replays.Close()
		s.replayJobs.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Session) Diagnostic(event string) { diagnostic(s.logger, event) }

func (s *Session) Close(ctx context.Context) error {
	s.closeOnce.Do(func() {
		s.settingsClosed.Store(true)
		if s.replays != nil {
			if err := s.stopReplays(ctx); err != nil {
				s.Diagnostic("replay_shutdown_failed")
				s.closeErr = errors.Join(s.closeErr, fmt.Errorf("stopping replay: %w", err))
			}
		}
		if err := s.listener.Stop(ctx); err != nil {
			s.Diagnostic("listener_shutdown_failed")
			s.closeErr = errors.Join(s.closeErr, fmt.Errorf("stopping listener: %w", err))
		}
		if s.pipeline != nil {
			if err := s.pipeline.Stop(ctx); err != nil {
				s.Diagnostic("capture_queue_drain_failed")
				s.closeErr = errors.Join(s.closeErr, fmt.Errorf("draining capture queue: %w", err))
			}
		}
		if err := s.history.shutdown(ctx, func() {
			// A save admitted before closing must finish before another
			// session can obtain the data-directory lease.
			s.settingsMu.Lock()
			s.settingsMu.Unlock() //nolint:staticcheck // Acquiring the lock waits for the in-flight save.
		}); err != nil {
			s.Diagnostic("history_close_failed")
			s.closeErr = errors.Join(s.closeErr, fmt.Errorf("closing history: %w", err))
		}
		if s.logFile != nil {
			if err := s.logFile.Close(ctx); err != nil {
				s.closeErr = errors.Join(s.closeErr, fmt.Errorf("closing diagnostic log: %w", err))
			}
		}
	})
	return s.closeErr
}
