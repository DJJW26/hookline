package store

import (
	"bytes"
	"fmt"
	"io"
	"slices"

	"github.com/DJJW26/hookline/internal/delivery"
)

const (
	historyReadBlock = 64 << 10
	historyScanLimit = defaultHistoryBytes

	// Include space for the base64 body, header and request-target JSON
	// escapes, and the optional raw byte representation of HTTP headers.
	maxHistoryRecord = 16 << 20
)

// readHistoryTail finds record boundaries in fixed-size blocks. Most lines
// decode from their block; a line crossing blocks is read again once its
// size is known. The scan stops as soon as n records have been decoded.
func readHistoryTail(r io.ReaderAt, size int64, n int, maxScan int64) (out []delivery.Delivery, err error) {
	out, _, err = readHistoryPage(r, size, n, maxScan, nil)
	return out, err
}

// next is the exclusive byte offset for the next older page.
func readHistoryPage(r io.ReaderAt, size int64, n int, maxScan int64, onReplay func(delivery.ReplayAttempt)) ([]delivery.Delivery, int64, error) {
	if n <= 0 {
		return nil, size, nil
	}
	out := make([]delivery.Delivery, 0, min(n, 200))
	next, limited, err := readHistoryRecords(r, size, maxScan, func(line []byte) (bool, error) {
		d, ok, err := decodeRecord(line, onReplay)
		if ok {
			out = append(out, d)
		}
		return len(out) == n, err
	})
	slices.Reverse(out)
	if limited {
		err = fmt.Errorf("only the last %d bytes of history were scanned", maxScan)
	}
	return out, next, err
}

// readHistoryRecords visits bounded JSONL records newest first. The visitor
// returns true when it has all the records it needs.
func readHistoryRecords(r io.ReaderAt, size, maxScan int64, visit func([]byte) (bool, error)) (next int64, limited bool, err error) {
	floor := max(0, size-maxScan)
	lineEnd := size

	block := make([]byte, min(historyReadBlock, size-floor))
	var scratch []byte
	loadLine := func(start, end, blockStart int64, chunk []byte) (bool, error) {
		if end == start || end-start > maxHistoryRecord {
			return false, nil
		}
		var line []byte
		if end <= blockStart+int64(len(chunk)) {
			line = chunk[start-blockStart : end-blockStart]
		} else {
			size := int(end - start)
			if cap(scratch) < size {
				scratch = make([]byte, min(maxHistoryRecord, max(size, 2*cap(scratch))))
			}
			line = scratch[:size]
			if _, err := r.ReadAt(line, start); err != nil {
				return false, err
			}
		}
		return visit(line)
	}

	for offset := size; offset > floor; {
		start := max(floor, offset-int64(len(block)))
		chunk := block[:offset-start]
		if _, err := r.ReadAt(chunk, start); err != nil {
			return offset, false, err
		}
		for prefix := chunk; ; {
			newline := bytes.LastIndexByte(prefix, '\n')
			if newline == -1 {
				break
			}
			stop, err := loadLine(start+int64(newline)+1, lineEnd, start, chunk)
			if err != nil {
				return start + int64(newline) + 1, false, err
			}
			if stop {
				return start + int64(newline), false, nil
			}
			lineEnd = start + int64(newline)
			prefix = prefix[:newline]
		}
		if start == 0 {
			_, err := loadLine(0, lineEnd, start, chunk)
			return 0, false, err
		}
		offset = start
	}
	if floor > 0 {
		return lineEnd, true, nil
	}
	return 0, false, nil
}
