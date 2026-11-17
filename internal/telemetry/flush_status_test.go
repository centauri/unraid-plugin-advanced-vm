package telemetry

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unraid-advanced-vm/internal/config"
)

func TestDurableFlushTimestampDistinguishesNoWriteAndFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.sqlite")
	check := func() error { return nil }
	read := func() FlushStatus {
		t.Helper()
		var out FlushStatus
		if err := readFlushStatus(context.Background(), path, check, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if read().LastWrite != nil {
		t.Fatal("invented write")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("status read created a database")
	}
	h, err := openHistoryDB(path, check)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	now := time.Now().UTC()
	if _, err = h.db.Exec("INSERT INTO samples VALUES(?,?)", now.Add(-time.Minute).UnixNano(), []byte("{}")); err != nil {
		t.Fatal(err)
	}
	legacy := read()
	if legacy.LastWrite != nil || legacy.LegacyModified == nil {
		t.Fatal("legacy timestamps conflated", legacy)
	}
	row := Entry{At: now, Data: json.RawMessage(`{"one":{}}`)}
	if err = h.Append([]Entry{row}); err != nil {
		t.Fatal(err)
	}
	written := read()
	if written.LastWrite == nil || written.LastWrite.Before(now) || written.LegacyModified != nil {
		t.Fatal(written)
	}
	if err = h.Append([]Entry{row}); err != nil {
		t.Fatal(err)
	}
	if !read().LastWrite.Equal(*written.LastWrite) {
		t.Fatal("duplicate counted as write")
	}
	if _, err = h.db.Exec("CREATE TRIGGER stop_test BEFORE INSERT ON history_flush BEGIN SELECT RAISE(ABORT,'injected'); END"); err != nil {
		t.Fatal(err)
	}
	row.At = now.Add(time.Second)
	if h.Append([]Entry{row}) == nil {
		t.Fatal("expected rollback")
	}
	if !read().LastWrite.Equal(*written.LastWrite) {
		t.Fatal("failed batch changed timestamp")
	}
	var n int
	if h.db.QueryRow("SELECT count(*) FROM samples").Scan(&n) != nil || n != 2 {
		t.Fatal("partial batch")
	}
}

func TestForecastReflectsSamplingAndDisabledCollection(t *testing.T) {
	c := NewCollector(nil, nil)
	s := config.Defaults()
	s.StateDirectory = "/mnt/test/state"
	s.HistoryFlushHours = .25
	start := time.Now().UTC()
	c.setRound(s.StateDirectory, start, false)
	c.nextSample = start.Add(time.Minute)
	due, _ := c.forecast(s)
	if due == nil || !due.Equal(start.Add(15*time.Minute)) {
		t.Fatal(due)
	}
	s.SampleSeconds = 3600
	c.nextSample = start.Add(time.Hour)
	due, _ = c.forecast(s)
	if due == nil || !due.Equal(c.nextSample) {
		t.Fatal("round cannot run before sampling")
	}
	s.Monitoring = false
	if due, _ = c.forecast(s); due != nil {
		t.Fatal("disabled collector has a deadline")
	}
}
