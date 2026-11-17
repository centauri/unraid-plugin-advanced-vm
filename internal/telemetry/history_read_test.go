package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

const historyID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

func TestHistoryReadIsBoundedUUIDScopedAndReadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.sqlite")
	check := func() error { return nil }
	missing, err := readHistoryDB(context.Background(), path, check, historyID, "")
	if err != nil || len(missing.Samples) != 0 {
		t.Fatal("missing history should be empty")
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("reading created a database")
	}
	h, err := openHistoryDB(path, check)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	var entries []Entry
	for i := 0; i < 125; i++ {
		data, _ := json.Marshal(map[string]map[string]uint64{historyID: {"cpu.time": uint64(i)}, "other-vm-name": {"cpu.time": 999999}})
		entries = append(entries, Entry{At: now.Add(time.Duration(i-125) * time.Minute), Data: data})
	}
	if err = h.Append(entries); err != nil {
		t.Fatal(err)
	}
	h.Close()
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stat, _ := os.Stat(path)
	page, err := readHistoryDB(context.Background(), path, check, historyID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Samples) != 120 || page.NextBefore == "" {
		t.Fatal("history page was not bounded")
	}
	for _, sample := range page.Samples {
		var values map[string]map[string]uint64
		json.Unmarshal(sample.Data, &values)
		if len(values) != 1 || values[historyID] == nil {
			t.Fatal("history crossed VM identities")
		}
	}
	older, err := readHistoryDB(context.Background(), path, check, historyID, page.NextBefore)
	if err != nil || len(older.Samples) != 5 || older.NextBefore != "" {
		t.Fatal("history cursor lost or duplicated samples", err)
	}
	if !older.Samples[len(older.Samples)-1].At.Before(page.Samples[0].At) {
		t.Fatal("history cursor overlapped")
	}
	after, _ := os.ReadFile(path)
	afterStat, _ := os.Stat(path)
	if !reflect.DeepEqual(original, after) || !stat.ModTime().Equal(afterStat.ModTime()) {
		t.Fatal("reading changed history")
	}
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		if _, err = os.Stat(path + suffix); !os.IsNotExist(err) {
			t.Fatal("reading created a side file")
		}
	}
	empty, err := readHistoryDB(context.Background(), path, check, "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee", "")
	if err != nil || len(empty.Samples) != 0 || empty.NextBefore == "" {
		t.Fatal("missing identity did not advance cursor safely")
	}
}
func TestHistoryReadRejectsPoolLossInvalidCursorAndForeignSchemas(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.sqlite")
	check := func() error { return nil }
	h, err := openHistoryDB(path, check)
	if err != nil {
		t.Fatal(err)
	}
	h.Close()
	for _, cursor := range []string{"invalid", time.Now().Add(-8 * 24 * time.Hour).Format(time.RFC3339Nano), time.Now().Add(time.Hour).Format(time.RFC3339Nano)} {
		if _, err = readHistoryDB(context.Background(), path, check, historyID, cursor); err == nil {
			t.Fatal("invalid cursor accepted")
		}
	}
	calls := 0
	lost := func() error {
		calls++
		if calls > 1 {
			return errors.New("pool replaced")
		}
		return nil
	}
	if _, err = readHistoryDB(context.Background(), path, lost, historyID, ""); err == nil {
		t.Fatal("pool replacement ignored")
	}
	h, err = openHistoryDB(path, check)
	if err != nil {
		t.Fatal(err)
	}
	h.db.Exec("PRAGMA user_version=99")
	h.Close()
	if _, err = readHistoryDB(context.Background(), path, check, historyID, ""); err == nil {
		t.Fatal("foreign schema read")
	}
}
