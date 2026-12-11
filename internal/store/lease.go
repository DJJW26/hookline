package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrInUse means another Hookline session owns the data directory.
var ErrInUse = errors.New("data directory already in use")

const leaseName = "hookline.lock"

func acquireLease(dir string) (*os.File, error) {
	path := filepath.Join(dir, leaseName)
	f, err := openRegular(path, os.O_RDWR)
	if err != nil {
		return nil, fmt.Errorf("store: open lease %s: %w", path, err)
	}

	// Keep the lock file in place between sessions so all processes contend
	// on the same file. The OS releases its lock when the handle closes.
	if err = lockLease(f); err == nil {
		err = secureHistory(path, f)
	}
	if err != nil {
		closeErr := f.Close()
		if errors.Is(err, ErrInUse) {
			return nil, fmt.Errorf("store: %s: %w (set HOOKLINE_DATA_DIR to run a separate session)", dir, errors.Join(err, closeErr))
		}
		return nil, fmt.Errorf("store: acquire lease %s: %w", path, errors.Join(err, closeErr))
	}
	return f, nil
}
