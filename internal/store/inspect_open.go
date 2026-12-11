//go:build !windows

package store

import "os"

func openInspectionHistory(path string) (*os.File, error) {
	return os.Open(path) // #nosec G304 G703 -- The history path was discovered and checked with Lstat.
}
