package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	InspectDefaultLimit = 50
	InspectMaxLimit     = 200
)

// CaptureMetadata is the part of a saved delivery used to select captures.
// The persisted ID is returned unchanged.
type CaptureMetadata struct {
	ID             string    `json:"id"`
	Timestamp      time.Time `json:"ts"`
	Method         string    `json:"method"`
	Path           string    `json:"path"`
	ResponseStatus int       `json:"response_status"`
	Truncated      bool      `json:"truncated"`
	Forwarding     bool      `json:"forwarding,omitempty"`
}

// Inspection is a read-only view of saved capture metadata.
type Inspection struct {
	Captures    []CaptureMetadata
	ScanLimited bool
}

// Inspect reads newest-first from the active history and retained backups
// without taking the writer lease. A nonempty id selects one capture.
// Each file is read up to its size at open, so concurrent appends are allowed.
func Inspect(dir, id string, limit int) (Inspection, error) {
	if limit < 1 || limit > InspectMaxLimit {
		return Inspection{}, fmt.Errorf("inspect limit must be between 1 and %d", InspectMaxLimit)
	}
	if id != "" {
		limit = 1
	}
	result := Inspection{Captures: make([]CaptureMetadata, 0, limit)}
	seen := make(map[string]struct{}, limit)
	budget := int64(historyScanLimit)
	visit := func(line []byte) (bool, error) {
		record, ok, err := decodeCaptureMetadata(line)
		if !ok || id != "" && record.ID != id {
			return false, err
		}
		if _, exists := seen[record.ID]; exists {
			return false, nil
		}
		seen[record.ID] = struct{}{}
		result.Captures = append(result.Captures, record)
		return len(result.Captures) == limit, nil
	}

	active, err := inspectHistoryFile(filepath.Join(dir, fileName), nil, &budget, visit)
	if err != nil || len(result.Captures) == limit || budget < 0 {
		result.ScanLimited = budget < 0
		return result, err
	}
	backups, err := historyBackups(dir)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	for i := len(backups) - 1; i >= max(0, len(backups)-backupRetention); i-- {
		_, err := inspectHistoryFile(backups[i], active, &budget, visit)
		if err != nil || len(result.Captures) == limit || budget < 0 {
			result.ScanLimited = budget < 0
			return result, err
		}
	}
	// Files beyond the archive bound may still contain matching captures.
	// Report the incomplete scan so scripts cannot mistake absence in the
	// inspected snapshot for absence in all saved history.
	result.ScanLimited = len(backups) > backupRetention
	return result, nil
}

func inspectHistoryFile(path string, active os.FileInfo, budget *int64, visit func([]byte) (bool, error)) (_ os.FileInfo, err error) {
	named, err := os.Lstat(path) // #nosec G703 -- The name is generated or discovered inside the configured history directory.
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !named.Mode().IsRegular() {
		return nil, fmt.Errorf("history path is not a regular file: %s", path)
	}
	f, err := openInspectionHistory(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil // The active file can move into a backup during rotation.
	}
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("history path changed while opening: %s", path)
	}
	if !os.SameFile(named, info) {
		// A rotation may have replaced the active path between Lstat and open.
		if _, err := historyInfo(path, f); err != nil {
			return nil, fmt.Errorf("history path changed while opening: %s: %w", path, err)
		}
	}
	if info.Size() == 0 || active != nil && os.SameFile(active, info) {
		return info, nil
	}
	next, limited, err := readHistoryRecords(f, info.Size(), *budget, visit)
	if limited {
		// A negative budget distinguishes a skipped record range from an
		// exact boundary with no older records.
		*budget = -1
	} else {
		*budget -= info.Size() - next
	}
	if err != nil {
		return nil, fmt.Errorf("read saved history %s: %w", path, err)
	}
	return info, nil
}

func decodeCaptureMetadata(line []byte) (CaptureMetadata, bool, error) {
	var record struct {
		Version int    `json:"v"`
		Type    string `json:"type"`
		CaptureMetadata
	}
	err := json.Unmarshal(line, &record)
	if record.Version > 1 {
		return CaptureMetadata{}, false, fmt.Errorf("unsupported history record version %d", record.Version)
	}
	if err != nil || record.Version < 0 || record.Type != "" && record.Type != "capture" || record.ID == "" {
		return CaptureMetadata{}, false, nil
	}
	// Captured paths are escaped and store their queries separately. Strip
	// any raw query delimiter in records written by another producer.
	record.Path, _, _ = strings.Cut(record.Path, "?")
	return record.CaptureMetadata, true, nil
}
