package store

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/DJJW26/hookline/internal/delivery"
)

// Keep the existing JSONL fields and body encoding independent of the
// in-memory delivery shape. The supplemental byte fields are only present
// when encoding headers as JSON strings would lose bytes.
type historyDelivery struct {
	ID             string              `json:"id"`
	TS             time.Time           `json:"ts"`
	Method         string              `json:"method"`
	Path           string              `json:"path"`
	Query          string              `json:"query,omitempty"`
	ForceQuery     bool                `json:"force_query,omitempty"`
	Headers        map[string][]string `json:"headers,omitempty"`
	Body           []byte              `json:"body_b64"`
	SrcIP          string              `json:"src_ip,omitempty"`
	ResponseStatus int                 `json:"response_status"`
	Truncated      bool                `json:"truncated,omitempty"`
	Forwarding     bool                `json:"forwarding,omitempty"`
}

type historyRecord struct {
	Version int    `json:"v,omitempty"`
	Type    string `json:"type,omitempty"`
	historyDelivery
	RawHeaders []historyHeader         `json:"headers_b64_v1,omitempty"`
	Replay     *delivery.ReplayAttempt `json:"replay,omitempty"`
}

type historyHeader struct {
	Name   []byte   `json:"name"`
	Values [][]byte `json:"values"`
}

func encodeReplayRecord(a delivery.ReplayAttempt) ([]byte, error) {
	return json.Marshal(struct {
		Version int                    `json:"v"`
		Type    string                 `json:"type"`
		Replay  delivery.ReplayAttempt `json:"replay"`
	}{1, "replay", a})
}

func encodeRecord(d delivery.Delivery) ([]byte, error) {
	record := historyRecord{Version: 1, Type: "capture", historyDelivery: historyDelivery(d)}
	if headersNeedBytes(d.Headers) {
		names := make([]string, 0, len(d.Headers))
		for name := range d.Headers {
			names = append(names, name)
		}
		slices.Sort(names)
		record.RawHeaders = make([]historyHeader, 0, len(names))
		for _, name := range names {
			var raw [][]byte
			if values := d.Headers[name]; values != nil {
				raw = make([][]byte, 0, len(values))
				for _, value := range values {
					raw = append(raw, []byte(value))
				}
			}
			record.RawHeaders = append(record.RawHeaders, historyHeader{[]byte(name), raw})
		}
	}
	return json.Marshal(record)
}

func headersNeedBytes(headers map[string][]string) bool {
	for name, values := range headers {
		if !utf8.ValidString(name) {
			return true
		}
		for _, value := range values {
			if !utf8.ValidString(value) {
				return true
			}
		}
	}
	return false
}

func decodeRecord(line []byte, onReplay func(delivery.ReplayAttempt)) (delivery.Delivery, bool, error) {
	var record historyRecord
	err := json.Unmarshal(line, &record)
	if record.Version > 1 {
		return delivery.Delivery{}, false, fmt.Errorf("unsupported history record version %d", record.Version)
	}
	if err == nil && record.Version == 1 && record.Type == "replay" && onReplay != nil &&
		record.Replay != nil && validReplayAttempt(*record.Replay) {
		onReplay(*record.Replay)
	}
	if err != nil || record.Version < 0 || record.Type != "" && record.Type != "capture" || record.ID == "" {
		return delivery.Delivery{}, false, nil
	}
	if record.RawHeaders != nil {
		record.Headers = make(map[string][]string, len(record.RawHeaders))
		for _, header := range record.RawHeaders {
			var values []string
			if header.Values != nil {
				values = make([]string, 0, len(header.Values))
				for _, value := range header.Values {
					values = append(values, string(value))
				}
			}
			record.Headers[string(header.Name)] = values
		}
	}
	return delivery.Delivery(record.historyDelivery), true, nil
}

func validReplayAttempt(a delivery.ReplayAttempt) bool {
	if a.DeliveryID == "" || a.At.IsZero() || a.Duration < 0 {
		return false
	}
	switch a.Failure {
	case "":
		return a.StatusCode >= 100 && a.StatusCode <= 999
	case "failed", "canceled", "timed out":
		return a.StatusCode == 0
	default:
		return false
	}
}
