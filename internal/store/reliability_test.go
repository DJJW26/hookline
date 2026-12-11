package store

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
)

func TestStoreLeaseAcrossProcesses(t *testing.T) {
	const workerDir = "HOOKLINE_TEST_LEASE_WORKER_DIR"
	if dir := os.Getenv(workerDir); dir != "" {
		s := mustOpen(t, dir)
		defer s.Close()
		if _, err := fmt.Fprintln(os.Stdout, "ready"); err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}

	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStoreLeaseAcrossProcesses$") // #nosec G204 G702 -- The subprocess is the current test executable.
	cmd.Env = append(os.Environ(), workerDir+"="+dir)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	ready, err := bufio.NewReader(stdout).ReadString('\n')
	if strings.TrimSpace(ready) != "ready" || err != nil {
		t.Fatalf("lease worker = %q, %v", ready, err)
	}

	if s, err := Open(dir); !errors.Is(err, ErrInUse) {
		if s != nil {
			_ = s.Close()
		}
		t.Fatalf("second process open = %v, want ErrInUse", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()

	// Killing a holder leaves the placeholder file in place but releases
	// the operating-system lock, so no stale lock cleanup is needed.
	s := mustOpen(t, dir)
	defer s.Close()
	if _, err := os.Stat(filepath.Join(dir, leaseName)); err != nil {
		t.Fatal(err)
	}
}

func TestAutomaticHistoryRotationAndClear(t *testing.T) {
	dir := t.TempDir()
	s := mustOpen(t, dir)
	defer s.Close()

	// Include a large header and a tiny body so a body-only estimate
	// would fail to trigger rotation.
	const limit = 1024
	s.maxBytes = limit
	for i := range backupRetention + 3 {
		d := mkDelivery(i)
		d.Headers = map[string][]string{"X-Hookline-Test": {strings.Repeat("<", 100)}}
		if err := s.Append(d); err != nil {
			t.Fatal(err)
		}
	}
	backups, err := historyBackups(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != backupRetention {
		t.Fatalf("retained %d backups, want %d", len(backups), backupRetention)
	}
	for i, path := range append(backups, s.path) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var d delivery.Delivery
		if err := json.Unmarshal(data, &d); err != nil {
			t.Fatal(err)
		}
		if want := mkDelivery(i + 2).ID; len(data) > limit || d.ID != want {
			t.Fatalf("%s: got %d bytes and %q, want at most %d bytes and %q", path, len(data), d.ID, limit, want)
		}
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = mustOpen(t, dir)
	defer s.Close()
	if got, err := s.LoadLast(200); err != nil || len(got) != 0 {
		t.Fatalf("history after clear and reopen = %v, %v", ids(got), err)
	}
}

func TestHistoryHeaderCompatibility(t *testing.T) {
	dir := t.TempDir()
	const oldLine = "{\"id\":\"old\",\"headers\":{\"X-Old\":[\"legacy\"]},\"body_b64\":\"AP8=\",\"force_query\":true}\n"
	if err := os.WriteFile(filepath.Join(dir, fileName), []byte(oldLine), 0o600); err != nil {
		t.Fatal(err)
	}
	s := mustOpen(t, dir)
	defer s.Close()

	d := mkDelivery(1)
	d.Headers = map[string][]string{
		"X-Signed":  {"", "\xff\x81", "normal �", "repeated"},
		"X-Empty":   {},
		"X-Absent":  nil,
		"X-Regular": {"plain"},
	}
	if err := s.Append(d); err != nil {
		t.Fatal(err)
	}
	legacy, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	_, newLine, _ := bytes.Cut(legacy, []byte{'\n'})
	var fallback delivery.Delivery
	if err := json.Unmarshal(newLine, &fallback); err != nil || fallback.ID != d.ID || !bytes.Equal(fallback.Body, d.Body) || fallback.Headers["X-Signed"][2] != d.Headers["X-Signed"][2] {
		t.Fatalf("original wire fields are unusable: %+v, %v", fallback, err)
	}

	got, err := s.LoadLast(2)
	if err != nil || len(got) != 2 {
		t.Fatalf("LoadLast(2) = %d records, %v", len(got), err)
	}
	if got[0].ID != "old" || !bytes.Equal(got[0].Body, []byte{0, 0xff}) || got[0].Headers["X-Old"][0] != "legacy" || !got[0].ForceQuery {
		t.Fatalf("legacy record changed: %+v", got[0])
	}
	if !reflect.DeepEqual(got[1].Headers, d.Headers) {
		t.Fatalf("headers = %#v, want %#v", got[1].Headers, d.Headers)
	}
}

func TestHistoryTailFitsLongHTTPHeaderAndFullBody(t *testing.T) {
	s := mustOpen(t, t.TempDir())
	defer s.Close()
	d := mkDelivery(1)
	d.Body = bytes.Repeat([]byte{0xff}, MaxBodyBytes)
	// Go's HTTP server allows up to about 1 MiB of request headers.
	// Characters escaped by JSON can expand to six bytes each.
	value := strings.Repeat("<", 900<<10) + "\xff"
	d.Headers = map[string][]string{"X-Long": {value}}
	if err := s.Append(d); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadLast(1)
	if err != nil || len(got) != 1 {
		t.Fatalf("LoadLast(1) = %d records, %v", len(got), err)
	}
	if got[0].Truncated || !bytes.Equal(got[0].Body, d.Body) || got[0].Headers["X-Long"][0] != value {
		t.Fatal("the stored delivery was truncated or changed")
	}
}

func TestHistoryTailBoundaries(t *testing.T) {
	var data bytes.Buffer
	var want []string
	for i := range 80 {
		if i%4 == 0 {
			data.WriteString("\r\n{\"method\":\"POST\"}\r\nnot-json\n")
		}
		id := fmt.Sprintf("record-%02d", i)
		fmt.Fprintf(&data, "{\"id\":%q,\"path\":%q}\r\n", id, strings.Repeat("x", i*i*723%130000))
		want = append(want, id)
	}
	data.WriteString(`{"id":"torn`)
	for _, n := range []int{1, 3, 7, len(want), len(want) + 5} {
		reader := bytes.NewReader(data.Bytes())
		got, err := readHistoryTail(reader, reader.Size(), n, historyScanLimit)
		if expected := want[len(want)-min(n, len(want)):]; err != nil || !slices.Equal(ids(got), expected) {
			t.Fatalf("tail %d = %v, %v, want %v", n, ids(got), err, expected)
		}
	}
}

type observedReader struct {
	*bytes.Reader
	floor int64
	read  int
}

func (r *observedReader) ReadAt(p []byte, off int64) (int, error) {
	if off < r.floor {
		return 0, io.ErrUnexpectedEOF
	}
	n, err := r.Reader.ReadAt(p, off)
	r.read += n
	return n, err
}

func TestHistoryTailLimitsAndReadErrors(t *testing.T) {
	prefix := bytes.Repeat([]byte{'x'}, maxHistoryRecord+1)
	data := append(prefix, []byte("\n{\"id\":\"latest\"}\n")...)
	reader := &observedReader{Reader: bytes.NewReader(data)}
	got, err := readHistoryTail(reader, reader.Size(), 1, historyScanLimit)
	if err != nil || !slices.Equal(ids(got), []string{"latest"}) || reader.read != historyReadBlock {
		t.Fatalf("tail = %v, %v, read %d bytes", ids(got), err, reader.read)
	}
	got, err = readHistoryTail(reader, reader.Size(), 2, historyScanLimit)
	if err != nil || !slices.Equal(ids(got), []string{"latest"}) {
		t.Fatalf("tail with oversized corrupt record = %v, %v", ids(got), err)
	}
	got, err = readHistoryTail(reader, reader.Size(), 2, historyReadBlock)
	if err == nil || !slices.Equal(ids(got), []string{"latest"}) {
		t.Fatalf("tail on scan exhaustion = %v, %v", ids(got), err)
	}
	reader.floor = reader.Size() - historyReadBlock
	got, err = readHistoryTail(reader, reader.Size(), 2, historyScanLimit)
	if !errors.Is(err, io.ErrUnexpectedEOF) || !slices.Equal(ids(got), []string{"latest"}) {
		t.Fatalf("tail after read error = %v, %v", ids(got), err)
	}
}
