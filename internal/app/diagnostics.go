package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

const diagnosticLimit = 1 << 20

type diagnosticFile struct {
	mu        sync.Mutex
	queue     chan []byte
	done      chan struct{}
	remaining int
	closed    bool
	err       error
}

func openDiagnostics(dir string, debug bool) (*slog.Logger, *diagnosticFile, error) {
	path := filepath.Join(dir, "hookline.log")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- The log lives in the configured data directory and is created exclusively.
	if errors.Is(err, os.ErrExist) {
		info, statErr := os.Lstat(path)
		if statErr != nil {
			return nil, nil, statErr
		}
		if !info.Mode().IsRegular() {
			return nil, nil, errors.New("diagnostic log is not a regular file")
		}
		f, err = os.OpenFile(path, os.O_WRONLY, 0) // #nosec G304 -- Reopening the configured log is followed by a file identity check.
		if err == nil {
			actual, statErr := f.Stat()
			if statErr != nil || !os.SameFile(info, actual) {
				err = errors.Join(errors.New("diagnostic log changed while opening"), statErr, f.Close())
			}
		}
	}
	if err != nil {
		return nil, nil, err
	}
	if runtime.GOOS != "windows" {
		if err := f.Chmod(0o600); err != nil {
			return nil, nil, errors.Join(err, f.Close())
		}
	}
	if err := f.Truncate(0); err != nil {
		return nil, nil, errors.Join(err, f.Close())
	}
	logFile := &diagnosticFile{queue: make(chan []byte, 256), done: make(chan struct{}), remaining: diagnosticLimit}
	go logFile.drain(f)
	level := slog.LevelWarn
	if debug {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewJSONHandler(logFile, &slog.HandlerOptions{Level: level})), logFile, nil
}

func (d *diagnosticFile) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || len(p) > d.remaining || len(d.queue) == cap(d.queue) {
		return len(p), nil
	}
	d.queue <- append([]byte(nil), p...)
	d.remaining -= len(p)
	return len(p), nil
}

func (d *diagnosticFile) drain(file *os.File) {
	defer close(d.done)
	for line := range d.queue {
		if d.err == nil {
			if _, err := file.Write(line); err != nil {
				d.err = fmt.Errorf("write diagnostic log: %w", err)
			}
		}
	}
	d.err = errors.Join(d.err, file.Close())
}

func (d *diagnosticFile) Close(ctx context.Context) error {
	d.mu.Lock()
	if !d.closed {
		d.closed = true
		close(d.queue)
	}
	d.mu.Unlock()
	select {
	case <-d.done:
		return d.err
	case <-ctx.Done():
		return ctx.Err()
	}
}
