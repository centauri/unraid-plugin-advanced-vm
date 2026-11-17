package journal

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func inspectWithoutWrites(t *testing.T, path string, check func() error) (bool, error) {
	t.Helper()
	before, readErr := os.ReadFile(path)
	stat, _ := os.Stat(path)
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	result, inspectErr := readUnresolved(context.Background(), path, check)
	after, err := os.ReadFile(path)
	if readErr == nil {
		now, statErr := os.Stat(path)
		if err != nil || statErr != nil || sha256.Sum256(before) != sha256.Sum256(after) || !stat.ModTime().Equal(now.ModTime()) {
			t.Fatal("inspection wrote existing journal")
		}
	} else if !os.IsNotExist(readErr) || !os.IsNotExist(err) {
		t.Fatal("inspection initialized missing journal")
	}
	remaining, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != len(remaining) {
		t.Fatal("inspection changed journal side files")
	}
	for i := range entries {
		if entries[i].Name() != remaining[i].Name() {
			t.Fatal("inspection changed directory contents")
		}
	}
	return result, inspectErr
}

func TestReadOnlyRecoveryInspection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operations.sqlite")
	check := func() error { return nil }
	if pending, err := inspectWithoutWrites(t, path, check); err != nil || pending {
		t.Fatal("empty directory rejected", err)
	}
	store, err := Open(path, check)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	job := newJob("retained", "vm:fixture")
	job, err = store.Create(job)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"queued", "running", "verifying", "partial", "recovery_required"} {
		job.State = state
		if err = store.Update(job); err != nil {
			t.Fatal(err)
		}
		if pending, err := inspectWithoutWrites(t, path, check); err != nil || !pending {
			t.Fatal("unresolved task was abandoned", state, err)
		}
	}
	for _, state := range []string{"succeeded", "failed", "cancelled"} {
		job.State = state
		if err = store.Update(job); err != nil {
			t.Fatal(err)
		}
		if pending, err := inspectWithoutWrites(t, path, check); err != nil || pending {
			t.Fatal("completed journal blocked relocation", state, err)
		}
	}
	if _, err = store.db.Exec("INSERT INTO resources VALUES('retained-resource', ?)", job.ID); err != nil {
		t.Fatal(err)
	}
	if pending, err := inspectWithoutWrites(t, path, check); err != nil || !pending {
		t.Fatal("stray resource lock was ignored", err)
	}
}

func TestRecoveryInspectionBeyondTaskPageAndMountLoss(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operations.sqlite")
	store, err := Open(path, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	// An older unknown state behind more than one task page must not disappear.
	tx, err := store.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 501; i++ {
		job := newJob("", "")
		if _, err = tx.Exec("INSERT INTO jobs VALUES(?,?,?,?,?)", job.ID, job.ID, "succeeded", time.Now().Unix(), "{}"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = tx.Exec("INSERT INTO jobs VALUES('old','old','future-state',1,'{}')"); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if pending, err := inspectWithoutWrites(t, path, func() error { return nil }); err != nil || !pending {
		t.Fatal("old unresolved record hidden by pagination", err)
	}
	calls := 0
	changed := func() error {
		calls++
		if calls == 2 {
			return errors.New("mount replaced")
		}
		return nil
	}
	if _, err := inspectWithoutWrites(t, path, changed); err == nil {
		t.Fatal("changed pool accepted after inspection")
	}
}

func TestRecoveryInspectionRejectsUncertainStorage(t *testing.T) {
	for _, fixture := range []string{"orphan-journal", "orphan-wal", "symlink", "foreign", "newer", "corrupt"} {
		t.Run(fixture, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "operations.sqlite")
			switch fixture {
			case "orphan-journal":
				os.WriteFile(path+"-journal", []byte("recovery"), 0600)
			case "orphan-wal":
				os.WriteFile(path+"-wal", []byte("recovery"), 0600)
			case "symlink":
				target := filepath.Join(t.TempDir(), "target")
				if err := os.WriteFile(target, []byte("unrelated"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			case "corrupt":
				os.WriteFile(path, []byte("not sqlite"), 0600)
			default:
				db, err := sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				statement := "CREATE TABLE unrelated(value TEXT)"
				if fixture == "newer" {
					statement = "PRAGMA user_version=99"
				}
				if _, err = db.Exec(statement); err != nil {
					t.Fatal(err)
				}
				db.Close()
			}
			if _, err := inspectWithoutWrites(t, path, func() error { return nil }); err == nil {
				t.Fatal("uncertain recovery data accepted")
			}
		})
	}
}
