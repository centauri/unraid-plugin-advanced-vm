package journal

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"unraid-advanced-vm/internal/model"
)

func TestHistoryAcrossBusyHostAndConcurrentUpdates(t *testing.T) {
	const vm = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	const other = "11111111-2222-3333-4444-555555555555"
	s, err := Open(filepath.Join(t.TempDir(), "operations.sqlite"), func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	recorded := time.Now().UTC().Add(-time.Minute)
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	insert := func(n int, kind, vmID, order string) model.Job {
		t.Helper()
		j := model.Job{ID: fmt.Sprintf("%032x", n), State: "succeeded", Updated: recorded,
			Plan: model.Plan{Change: model.Change{VMID: vmID, Kind: kind}, Before: map[string]string{"order": order}}}
		body, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec("INSERT INTO jobs VALUES(?,?,?,?,?)", j.ID, j.ID, j.State, j.Updated.Unix(), body); err != nil {
			t.Fatal(err)
		}
		return j
	}
	oldest := insert(1, "backup.complete", vm, "")
	startup := insert(2, "startup.start", other, other+","+strings.ToUpper(vm))
	for i := 3; i <= 53; i++ {
		insert(i, "backup.complete", vm, "")
	}
	// These later submissions push every matching task outside the legacy host list.
	for i := 54; i <= 560; i++ {
		insert(i, "startup.start", other, vm+"0")
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	host, err := s.List()
	if err != nil || len(host) != 500 {
		t.Fatalf("host rows %d: %v", len(host), err)
	}
	recent, err := s.Recent(t.Context(), vm)
	if err != nil || len(recent) != 53 {
		t.Fatalf("scoped rows %d: %v", len(recent), err)
	}
	first, err := s.History(t.Context(), vm, "", 0)
	if err != nil || len(first.Jobs) != 50 || first.NextBefore == "" {
		t.Fatalf("first page: rows %d, cursor %q, error %v", len(first.Jobs), first.NextBefore, err)
	}
	before, err := strconv.ParseInt(first.NextBefore, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	startup.State = "recovery_required"
	startup.Updated = time.Now()
	if err = s.Update(startup); err != nil {
		t.Fatal(err)
	}
	newer := newJob("newer", "another resource")
	newer.Plan.Change.VMID = vm
	if _, err = s.Create(newer); err != nil {
		t.Fatal(err)
	}
	older, err := s.History(t.Context(), vm, "", before)
	if err != nil || len(older.Jobs) != 3 || older.NextBefore != "" || older.Jobs[1].ID != startup.ID || older.Jobs[1].State != startup.State || older.Jobs[2].ID != oldest.ID {
		t.Fatalf("older page after progress: %#v, %v", older, err)
	}
	for _, scope := range []string{"", vm, other} {
		result, err := s.History(t.Context(), scope, oldest.ID, 0)
		want := 1
		if scope == other {
			want = 0
		}
		if err != nil || len(result.Jobs) != want || result.NextBefore != "" {
			t.Fatalf("ID lookup for %q: %v, %v", scope, result, err)
		}
	}
	recent, err = s.Recent(t.Context(), vm)
	if err != nil || len(recent) == 0 || recent[0].ID != startup.ID {
		t.Fatal("recent view must prioritize recovery", err)
	}
}
