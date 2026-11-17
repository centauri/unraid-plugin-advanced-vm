package telemetry

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryRetentionAndFullTransaction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.sqlite")
	present := true
	check := func() error {
		if !present {
			return errors.New("pool lost")
		}
		return nil
	}
	h, err := openHistoryDB(path, check)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	now := time.Now().UTC()
	entries := []Entry{{At: now, Data: json.RawMessage(`{"cpu":1}`)}, {At: now.Add(-8 * 24 * time.Hour), Data: json.RawMessage(`{"old":1}`)}}
	if err = h.Append(entries); err != nil {
		t.Fatal(err)
	}
	var count int
	h.db.QueryRow("SELECT count(*) FROM samples").Scan(&count)
	if count != 1 {
		t.Fatal("expired history was retained")
	}
	if _, err = h.db.Exec("PRAGMA max_page_count=16"); err != nil {
		t.Fatal(err)
	}
	large, _ := json.Marshal(strings.Repeat("data", 64000))
	if h.Append([]Entry{{At: now.Add(time.Second), Data: large}}) == nil {
		t.Fatal("capacity failure not reported")
	}
	h.db.QueryRow("SELECT count(*) FROM samples").Scan(&count)
	if count != 1 {
		t.Fatal("failed transaction damaged existing history")
	}
	present = false
	if h.Append(entries) == nil {
		t.Fatal("history wrote after pool loss")
	}
}
func TestHistoryRejectsForeignOrNewerDatabase(t *testing.T) {
	for _, statement := range []string{"CREATE TABLE foreign_data(value TEXT)", "PRAGMA user_version=99"} {
		path := filepath.Join(t.TempDir(), "history.sqlite")
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		db.Exec(statement)
		db.Close()
		h, err := openHistoryDB(path, func() error { return nil })
		if err == nil {
			h.Close()
			t.Fatal("foreign or newer database accepted")
		}
	}
}

func TestTwelveHourBatchRetainsMoreThanFourMiB(t *testing.T) {
	h, err := openHistoryDB(filepath.Join(t.TempDir(), "history.sqlite"), func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	// Circa 9 KiB per minute on a host with several VMs.
	payload, _ := json.Marshal(strings.Repeat("x", 9<<10))
	now := time.Now().UTC()
	var entries []Entry
	for i := 0; i < 720; i++ {
		entries = append(entries, Entry{At: now.Add(time.Duration(i-720) * time.Minute), Data: payload})
	}
	if err = h.Append(entries); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = h.db.QueryRow("SELECT count(*) FROM samples").Scan(&count); err != nil || count != 720 {
		t.Fatal(count, err)
	}
}
