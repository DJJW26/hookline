package store

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// repeatedHistory stands in for a large log without allocating gigabytes
// to measure how much work the tail reader does.
type repeatedHistory struct {
	line []byte
	size int64
}

func (r repeatedHistory) ReadAt(p []byte, offset int64) (int, error) {
	n := 0
	for n < len(p) && offset < r.size {
		i := int(offset % int64(len(r.line)))
		copied := copy(p[n:], r.line[i:])
		n += copied
		offset += int64(copied)
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func BenchmarkHistoryTailScale(b *testing.B) {
	d := mkDelivery(1)
	d.Body = bytes.Repeat([]byte{'x'}, 50<<10)
	line, err := encodeRecord(d)
	if err != nil {
		b.Fatal(err)
	}
	line = append(line, '\n')
	for name, count := range map[string]int{"1k": 1000, "100k": 100000} {
		b.Run(name, func(b *testing.B) {
			r := repeatedHistory{line: line, size: int64(count) * int64(len(line))}
			for range b.N {
				items, err := readHistoryTail(r, r.size, 200, historyScanLimit)
				if err != nil || len(items) != 200 {
					b.Fatalf("history tail: %d records, %v", len(items), err)
				}
			}
		})
	}
}

func TestHistoryPagesCrossRotationAndInvalidateOnClear(t *testing.T) {
	s := mustOpen(t, t.TempDir())
	defer s.Close()
	for i := 0; i < 5; i++ {
		if i == 2 {
			if _, err := s.Rotate(5); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.Append(mkDelivery(i)); err != nil {
			t.Fatal(err)
		}
	}
	first, cursor, err := s.LoadRecent(1)
	if err != nil || !slices.Equal(ids(first), []string{mkDelivery(4).ID}) || cursor == nil {
		t.Fatalf("startup: %v %v", ids(first), err)
	}
	if _, err := s.Rotate(5); err != nil {
		t.Fatal(err)
	}
	if err := s.Append(mkDelivery(5)); err != nil {
		t.Fatal(err)
	}
	next, cursor, err := s.LoadBefore(cursor, 3)
	if err != nil || !slices.Equal(ids(next), []string{mkDelivery(1).ID, mkDelivery(2).ID, mkDelivery(3).ID}) || cursor == nil {
		t.Fatalf("older page: %v %v", ids(next), err)
	}
	last, end, err := s.LoadBefore(cursor, 3)
	if err != nil || !slices.Equal(ids(last), []string{mkDelivery(0).ID}) || end != nil {
		t.Fatalf("last page: %v %v", ids(last), err)
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.LoadBefore(cursor, 3); err == nil {
		t.Fatal("clear left an old snapshot usable")
	}
}

func TestHistoryRecordVersions(t *testing.T) {
	dir := t.TempDir()
	const input = "{\"id\":\"old\"}\n{\"id\":\"new\",\"v\":1,\"type\":\"capture\"}\n{\"id\":\"skipped\",\"v\":1,\"type\":\"replay\"}\n"
	if err := os.WriteFile(filepath.Join(dir, fileName), []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	s := mustOpen(t, dir)
	defer s.Close()
	d := mkDelivery(1)
	if err := s.Append(d); err != nil {
		t.Fatal(err)
	}
	items, err := s.LoadLast(10)
	if err != nil || !slices.Equal(ids(items), []string{"old", "new", d.ID}) {
		t.Fatalf("mixed history: %v %v", ids(items), err)
	}
	line, err := encodeRecord(d)
	if err != nil || !strings.Contains(string(line), `"v":1,"type":"capture"`) {
		t.Fatalf("encoded record is not versioned: %v", err)
	}
	if _, ok, err := decodeRecord([]byte(`{"v":2,"type":"capture","id":"future"}`), nil); ok || err == nil || !strings.Contains(err.Error(), "version 2") {
		t.Fatalf("future version did not fail explicitly: %v", err)
	}
	incompatible := bytes.NewReader([]byte("{\"id\":\"old\"}\n{\"v\":2,\"type\":\"capture\"}\n{\"id\":\"latest\"}\n"))
	partial, err := readHistoryTail(incompatible, incompatible.Size(), 10, historyScanLimit)
	if err == nil || !strings.Contains(err.Error(), "version 2") || !slices.Equal(ids(partial), []string{"latest"}) {
		t.Fatalf("future version read = %v, %v", ids(partial), err)
	}
}
