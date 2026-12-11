//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd && !solaris && !windows

package store

import (
	"errors"
	"os"
)

func lockLease(*os.File) error {
	return errors.New("data directory leases are unavailable on this platform")
}
