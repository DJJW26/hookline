package store

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestInspectReportsSkippedArchives(t *testing.T) {
	dir := t.TempDir()
	for i := range backupRetention + 1 {
		path := filepath.Join(dir, fmt.Sprintf("hookline-202610%02d-120000.jsonl", i+1))
		line := fmt.Sprintf("{\"id\":\"capture-%d\"}\n", i)
		if err := os.WriteFile(path, []byte(line), historyMode); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"", "capture-0"} {
		result, err := Inspect(dir, id, InspectMaxLimit)
		if err != nil || !result.ScanLimited {
			t.Fatalf("inspection for %q = %+v, %v; skipped archives must limit the snapshot", id, result, err)
		}
		want := backupRetention
		if id != "" {
			want = 0
		}
		if len(result.Captures) != want {
			t.Fatalf("inspection for %q returned %d captures, want %d", id, len(result.Captures), want)
		}
	}
	// Satisfying an explicit selection still needs no completeness warning.
	result, err := Inspect(dir, "capture-5", InspectMaxLimit)
	if err != nil || result.ScanLimited || len(result.Captures) != 1 {
		t.Fatalf("found capture inspection = %+v, %v", result, err)
	}
	result, err = Inspect(dir, "", 1)
	if err != nil || result.ScanLimited || len(result.Captures) != 1 {
		t.Fatalf("satisfied limit inspection = %+v, %v", result, err)
	}
}

func TestInspectSkipsTornTailAndDuplicateID(t *testing.T) {
	dir := t.TempDir()
	active := filepath.Join(dir, fileName)
	lines := "{\"id\":\"legacy\",\"body_b64\":\"eA==\"}\n" +
		"{\"v\":1,\"type\":\"capture\",\"id\":\"twice\",\"path\":\"/old\"}\n" +
		"{\"v\":1,\"type\":\"capture\",\"id\":\"twice\",\"path\":\"/new\"}\n" +
		"{\"v\":1,\"type\":\"capture\",\"id\":\"partial"
	if err := os.WriteFile(active, []byte(lines), historyMode); err != nil {
		t.Fatal(err)
	}
	result, err := Inspect(dir, "", 3)
	if err != nil || result.ScanLimited || len(result.Captures) != 2 {
		t.Fatalf("inspection = %+v, %v", result, err)
	}
	if result.Captures[0].ID != "twice" || result.Captures[0].Path != "/new" || result.Captures[1].ID != "legacy" {
		t.Fatalf("unexpected captures %+v", result.Captures)
	}
	stored, err := os.ReadFile(active)
	if err != nil || string(stored) != lines {
		t.Fatalf("inspection changed history: %q, %v", stored, err)
	}
}

func TestInspectLimitsBytesAcrossActiveAndArchives(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "hookline-20261001-120000.jsonl")
	if err := os.WriteFile(archive, []byte("{\"id\":\"older\"}\n"), historyMode); err != nil {
		t.Fatal(err)
	}
	active := filepath.Join(dir, fileName)
	f, err := os.Create(active)
	if err != nil {
		t.Fatal(err)
	}
	truncateErr := f.Truncate(historyScanLimit)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if truncateErr != nil {
		t.Fatal(truncateErr)
	}
	result, err := Inspect(dir, "older", 1)
	if err != nil || !result.ScanLimited || len(result.Captures) != 0 {
		t.Fatalf("inspection = %+v, %v", result, err)
	}
}

func TestInspectReadHandleAllowsRotation(t *testing.T) {
	dir := t.TempDir()
	s := mustOpen(t, dir)
	defer s.Close()
	if err := s.Append(mkDelivery(1)); err != nil {
		t.Fatal(err)
	}
	snapshot, err := openInspectionHistory(filepath.Join(dir, fileName))
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	if _, err := s.Rotate(backupRetention); err != nil {
		t.Fatalf("inspection handle blocked rotation: %v", err)
	}
	info, err := snapshot.Stat()
	if err != nil {
		t.Fatal(err)
	}
	original, err := readHistoryTail(snapshot, info.Size(), 1, historyScanLimit)
	if err != nil || len(original) != 1 || original[0].ID != mkDelivery(1).ID {
		t.Fatalf("open inspection handle stopped reading the rotated log: %v, %v", original, err)
	}
	if err := s.Append(mkDelivery(2)); err != nil {
		t.Fatal(err)
	}
	result, err := Inspect(dir, "", 2)
	if err != nil || len(result.Captures) != 2 || result.Captures[0].ID != mkDelivery(2).ID ||
		result.Captures[1].ID != mkDelivery(1).ID {
		t.Fatalf("inspection after rotation = %+v, %v", result, err)
	}
}
