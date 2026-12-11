package store

import (
	"bytes"
	"testing"
)

func FuzzHistoryTail(f *testing.F) {
	f.Add([]byte("{\"id\":\"old\"}\ninvalid\n{\"id\":\"new\",\"v\":1,\"type\":\"capture\"}\n"))
	f.Add([]byte("{\"v\":2,\"type\":\"capture\",\"id\":\"future\"}\n"))
	f.Add([]byte("{\"id\":\"old\"}\n{\"id\":\"torn"))
	f.Fuzz(func(t *testing.T, input []byte) {
		if len(input) > 2*historyReadBlock {
			t.Skip()
		}
		records, _, _ := readHistoryPage(bytes.NewReader(input), int64(len(input)), 10, historyScanLimit, nil)
		if len(records) > 10 {
			t.Fatal("history read exceeded record limit")
		}
		for _, record := range records {
			if record.ID == "" {
				t.Fatal("history returned a record without an ID")
			}
		}
	})
}
