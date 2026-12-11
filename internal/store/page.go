package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/DJJW26/hookline/internal/delivery"
)

// Cursor identifies the remaining files and offset in a history snapshot.
// It remains usable across rotation until the relevant backups are pruned.
type Cursor struct {
	store *Store
	epoch uint64
	files []historyFile
}

type historyFile struct {
	path string
	info os.FileInfo
	end  int64
}

// Page holds captures and the recent replay attempts traversed by the same
// scan. Attempts run newest first and may refer to older pages.
type Page struct {
	Deliveries []delivery.Delivery
	Attempts   []delivery.ReplayAttempt
	Next       *Cursor
}

func (p *Page) addAttempt(attempt delivery.ReplayAttempt) {
	if len(p.Attempts) < 4096 {
		p.Attempts = append(p.Attempts, attempt)
	}
}

// LoadRecent reads from the active log and returns a cursor for opt-in
// paging through older active records and retained archives.
func (s *Store) LoadRecent(n int) ([]delivery.Delivery, *Cursor, error) {
	page, err := s.RecentPage(n)
	return page.Deliveries, page.Next, err
}

func (s *Store) RecentPage(n int) (Page, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return Page{}, errors.New("history is closed")
	}
	active, err := s.f.Stat()
	if err != nil {
		return Page{}, err
	}
	var page Page
	items, next, readErr := readHistoryPage(s.f, active.Size(), n, historyScanLimit, page.addAttempt)
	cursor := &Cursor{store: s, epoch: s.pageEpoch}
	if next > 0 {
		cursor.files = append(cursor.files, historyFile{s.path, active, next})
	}
	backups, err := historyBackups(filepath.Dir(s.path))
	slices.Reverse(backups)
	for _, path := range backups {
		info, statErr := os.Lstat(path)
		if statErr != nil {
			err = errors.Join(err, statErr)
			continue
		}
		if info.Mode().IsRegular() && info.Size() > 0 {
			cursor.files = append(cursor.files, historyFile{path, info, info.Size()})
		}
	}
	if len(cursor.files) == 0 {
		cursor = nil
	}
	page.Deliveries, page.Next = items, cursor
	return page, errors.Join(readErr, err)
}

// LoadBefore loads an older page in chronological order. A nil cursor
// indicates that the snapshot has reached the oldest available record.
func (s *Store) LoadBefore(cursor *Cursor, n int) ([]delivery.Delivery, *Cursor, error) {
	page, err := s.BeforePage(cursor, n)
	return page.Deliveries, page.Next, err
}

func (s *Store) BeforePage(cursor *Cursor, n int) (Page, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cursor == nil || n <= 0 {
		return Page{Next: cursor}, nil
	}
	if s.f == nil || cursor.store != s || cursor.epoch != s.pageEpoch {
		return Page{}, errors.New("history snapshot is no longer available")
	}
	files := slices.Clone(cursor.files)
	var newestFirst []delivery.Delivery
	budget := int64(historyScanLimit)
	var page Page
	var err error
	for len(files) > 0 && len(newestFirst) < n && budget > 0 {
		file := files[0]
		f, openErr := s.openSnapshot(file)
		if errors.Is(openErr, os.ErrNotExist) {
			files = files[1:]
			continue
		}
		if openErr != nil {
			err = openErr
			break
		}
		items, next, readErr := readHistoryPage(f, file.end, n-len(newestFirst), budget, page.addAttempt)
		closeErr := f.Close()
		slices.Reverse(items)
		newestFirst = append(newestFirst, items...)
		budget -= file.end - next
		if next == 0 {
			files = files[1:]
		} else {
			files[0].end = next
		}
		if err = errors.Join(readErr, closeErr); err != nil {
			break
		}
	}
	slices.Reverse(newestFirst)
	page.Deliveries = newestFirst
	if len(files) != 0 {
		page.Next = &Cursor{store: s, epoch: cursor.epoch, files: files}
	}
	return page, err
}

func (s *Store) openSnapshot(file historyFile) (*os.File, error) {
	paths := []string{file.path}
	if file.path == s.path {
		backups, err := historyBackups(filepath.Dir(s.path))
		if err != nil {
			return nil, err
		}
		paths = append(paths, backups...)
	}
	for _, path := range paths {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || !os.SameFile(file.info, info) {
			continue
		}
		f, err := os.Open(path) // #nosec G304 -- The cursor contains discovered history files and the open is followed by an identity check.
		if err != nil {
			return nil, err
		}
		current, err := historyInfo(path, f)
		if err != nil || !os.SameFile(file.info, current) || current.Size() < file.end {
			return nil, errors.Join(fmt.Errorf("history snapshot changed: %s", path), err, f.Close())
		}
		return f, nil
	}
	return nil, os.ErrNotExist
}
