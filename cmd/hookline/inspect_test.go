package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/store"
)

func TestInspectMetadataWithOpenWriter(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOOKLINE_DATA_DIR", dir)
	// Inspection only resolves the data directory, even if session
	// configuration is invalid.
	t.Setenv("HOOKLINE_PORT", "invalid")
	history, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer history.Close()
	capture := delivery.Delivery{
		ID: "older", TS: time.Unix(100, 0).UTC(), Method: "POST",
		Path: "/hooks/%3Forder", Query: "token=synthetic-query",
		Headers: map[string][]string{"X-Secret": {"synthetic-header"}},
		Body:    []byte("synthetic-body"), SrcIP: "192.0.2.1", ResponseStatus: 204,
		Truncated: true,
	}
	if err := history.Append(capture); err != nil {
		t.Fatal(err)
	}
	if _, err := history.Rotate(5); err != nil {
		t.Fatal(err)
	}
	newer := capture
	newer.ID = "newer"
	newer.Path = "/hooks/\x1b[32m?synthetic-inline-query"
	if err := history.Append(newer); err != nil {
		t.Fatal(err)
	}
	if err := history.AppendReplay(delivery.ReplayAttempt{DeliveryID: capture.ID, At: capture.TS, StatusCode: 202}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	activePath := filepath.Join(dir, "hookline.jsonl")
	onDisk, err := os.ReadFile(activePath)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runInspect(nil, &out); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out.Bytes(), []byte{0x1b}) {
		t.Fatalf("raw control byte in inspect JSON: %q", out.Bytes())
	}
	var got struct {
		Version     int               `json:"version"`
		Captures    []json.RawMessage `json:"captures"`
		ScanLimited bool              `json:"scan_limited"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Version != 1 || got.ScanLimited || len(got.Captures) != 2 {
		t.Fatalf("inspect returned %s (%v)", &out, err)
	}
	for i, want := range []delivery.Delivery{newer, capture} {
		path := want.Path
		if i == 0 {
			path = "/hooks/\x1b[32m"
		}
		wantJSON, err := json.Marshal(map[string]any{
			"id": want.ID, "ts": want.TS, "method": want.Method, "path": path,
			"response_status": want.ResponseStatus, "truncated": want.Truncated,
		})
		if err != nil {
			t.Fatal(err)
		}
		var gotFields, wantFields map[string]json.RawMessage
		if err := errors.Join(json.Unmarshal(got.Captures[i], &gotFields), json.Unmarshal(wantJSON, &wantFields)); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(gotFields, wantFields) {
			t.Fatalf("capture %d = %s, want %s", i, got.Captures[i], wantJSON)
		}
	}
	for _, test := range []struct {
		args []string
		id   string
	}{
		{args: []string{"--limit", "1"}, id: "newer"},
		{args: []string{"--id", "older"}, id: "older"},
		{args: []string{"--id", "absent"}},
	} {
		out.Reset()
		if err := runInspect(test.args, &out); err != nil {
			t.Fatal(err)
		}
		var selected struct {
			Captures []struct {
				ID string `json:"id"`
			} `json:"captures"`
		}
		if err := json.Unmarshal(out.Bytes(), &selected); err != nil {
			t.Fatal(err)
		}
		if test.id == "" && (selected.Captures == nil || len(selected.Captures) != 0) ||
			test.id != "" && (len(selected.Captures) != 1 || selected.Captures[0].ID != test.id) {
			t.Fatalf("inspect %v returned %s", test.args, &out)
		}
	}
	after, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	final, err := os.ReadFile(activePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != len(after) || !bytes.Equal(final, onDisk) {
		t.Fatal("inspect modified the open history")
	}
	for i := range before {
		if before[i].Name() != after[i].Name() {
			t.Fatal("inspect changed the history directory entries")
		}
	}
}

func TestInspectMissingHistoryAndInvalidArguments(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	t.Setenv("HOOKLINE_DATA_DIR", dir)
	var out bytes.Buffer
	if err := runInspect(nil, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "{\"version\":1,\"captures\":[],\"scan_limited\":false}\n" {
		t.Fatalf("empty history returned %s", &out)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("inspection created a data directory: %v", err)
	}
	for _, args := range [][]string{{"--limit", "0"}, {"--limit", "201"}, {"--id", ""}, {"extra"}} {
		if err := runInspect(args, io.Discard); err == nil {
			t.Fatalf("expected validation error for %v", args)
		}
	}
}
