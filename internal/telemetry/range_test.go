// SPDX-License-Identifier: GPL-2.0-only
package telemetry

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestRangeReadsWeekFromClosedDBWithActualRateNeighbours(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.sqlite")
	check := func() error { return nil }
	h, err := openHistoryDB(path, check)
	if err != nil {
		t.Fatal(err)
	}
	end := time.Now().UTC()
	var entries []Entry
	for i := 0; i < 7*24*12; i++ {
		at := end.Add(time.Duration(-i) * 5 * time.Minute)
		body, _ := json.Marshal(map[string]any{historyID: map[string]int{"cpu.time": i + 1, "sample.interval": 300}, "another": map[string]int{"cpu.time": 3}})
		entries = append(entries, Entry{at, body})
	}
	if err = h.Append(entries); err != nil {
		t.Fatal(err)
	}
	h.Close()
	for name, window := range windows {
		b := rangeBuilder{id: historyID, start: end.Add(-window), end: end, width: window / 360, cadence: 300, bins: map[int64]RangePoint{}}
		if err = withHistoryDB(context.Background(), path, check, b.scan); err != nil {
			t.Fatal(err)
		}
		if len(b.bins) == 0 || len(b.bins) > 361 {
			t.Fatalf("%s has %d bins", name, len(b.bins))
		}
		earliest := end
		for _, v := range b.bins {
			if v.At.Before(earliest) {
				earliest = v.At
			}
			if v.Prior != nil && v.At.Sub(v.Prior.At) != 5*time.Minute {
				t.Fatal("nonadjacent rate reference")
			}
			var data map[string]json.RawMessage
			if json.Unmarshal(v.Data, &data) != nil || len(data) != 1 || data[historyID] == nil {
				t.Fatal("wrong VM scope")
			}
		}
		if earliest.Before(b.start) || earliest.Sub(b.start) > b.width+5*time.Minute {
			t.Fatal("start of window missing", name, earliest)
		}
	}
}
