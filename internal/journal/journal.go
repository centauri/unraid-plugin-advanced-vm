// SPDX-License-Identifier: GPL-2.0-only
package journal

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	_ "modernc.org/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

type Store struct {
	mu    sync.Mutex
	db    *sql.DB
	check func() error
	path  string
}

func Open(path string, check func() error) (*Store, error) {
	if e := check(); e != nil {
		return nil, e
	}
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		if st, e := os.Lstat(path + suffix); e == nil && !st.Mode().IsRegular() {
			return nil, errors.New("journal files must be regular files")
		} else if e != nil && !os.IsNotExist(e) {
			return nil, e
		}
	}
	// DELETE commits finish by unlinking the rollback journal. Sync that
	// directory entry on every connection before acting on a committed intent.
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "_pragma=synchronous(EXTRA)"}
	db, e := sql.Open("sqlite", uri.String())
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, check: check, path: path}
	fail := func(e error) (*Store, error) { db.Close(); return nil, e }
	var pageSize int
	if e = db.QueryRow("PRAGMA page_size").Scan(&pageSize); e != nil {
		return fail(e)
	}
	if pageSize != 4096 {
		return fail(errors.New("unsupported journal page size"))
	}
	var version int
	if e = db.QueryRow("PRAGMA user_version").Scan(&version); e != nil {
		return fail(e)
	}
	var application int
	if e = db.QueryRow("PRAGMA application_id").Scan(&application); e != nil {
		return fail(e)
	}
	if version == 0 {
		var count int
		if e = db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table'").Scan(&count); e != nil || count != 0 {
			return fail(errors.New("journal database is not empty"))
		}
	}
	if version > 1 || (version == 1 && application != 1096174922) {
		return fail(errors.New("journal schema is newer than this binary"))
	}
	for _, q := range []string{"PRAGMA journal_mode=DELETE", "PRAGMA busy_timeout=5000", "PRAGMA max_page_count=16384", "PRAGMA foreign_keys=ON"} {
		if _, e = db.Exec(q); e != nil {
			return fail(e)
		}
	}
	if version == 0 {
		tx, e := db.Begin()
		if e != nil {
			return fail(e)
		}
		for _, q := range []string{`CREATE TABLE jobs(id TEXT PRIMARY KEY, key TEXT NOT NULL UNIQUE, state TEXT NOT NULL, updated INTEGER NOT NULL, body BLOB NOT NULL)`, `CREATE TABLE resources(name TEXT PRIMARY KEY, job TEXT NOT NULL REFERENCES jobs(id))`, `PRAGMA application_id=1096174922`, `PRAGMA user_version=1`} {
			if _, e = tx.Exec(q); e != nil {
				tx.Rollback()
				return fail(e)
			}
		}
		if e = tx.Commit(); e != nil {
			return fail(e)
		}
	}
	if e = os.Chmod(path, 0600); e != nil {
		return fail(e)
	}
	return s, nil
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) budget() error {
	if e := s.check(); e != nil {
		return e
	}
	var size int64
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		if st, e := os.Stat(s.path + suffix); e == nil {
			size += st.Size()
		}
	}
	if size > 128<<20 {
		return errors.New("journal quota reached; unresolved operations are retained")
	}
	return nil
}
func (s *Store) ByKey(key string) (model.Job, error) {
	if e := s.check(); e != nil {
		return model.Job{}, e
	}
	var b []byte
	e := s.db.QueryRow("SELECT body FROM jobs WHERE key=?", key).Scan(&b)
	var j model.Job
	if e == nil {
		e = json.Unmarshal(b, &j)
	}
	j.Key = key
	return j, e
}
func (s *Store) Get(id string) (model.Job, error) {
	if e := s.check(); e != nil {
		return model.Job{}, e
	}
	var b []byte
	var j model.Job
	e := s.db.QueryRow("SELECT key,body FROM jobs WHERE id=?", id).Scan(&j.Key, &b)
	if e == nil {
		e = json.Unmarshal(b, &j)
	}
	return j, e
}
func (s *Store) List() ([]model.Job, error) {
	return s.Recent(context.Background(), "")
}
func (s *Store) Create(j model.Job) (model.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.budget(); e != nil {
		return j, e
	}
	if err := storage.RequireSpace(filepath.Dir(s.path), 64<<20); err != nil {
		return j, err
	}
	if err := s.reserve(); err != nil {
		return j, err
	}
	if old, e := s.ByKey(j.Key); e == nil {
		return old, nil
	} else if e != sql.ErrNoRows {
		return j, e
	}
	b, e := json.Marshal(j)
	if e != nil {
		return j, e
	}
	if len(b) > 64<<10 {
		return j, errors.New("operation record exceeds limit")
	}
	if j.Plan.Change.Kind == "maintenance.run" {
		// Keep room for eight timestamped milestones per guest, skipped UUIDs,
		// and the guest names in a timeout report before admitting any downtime.
		reserved := 1024
		for key, name := range j.Plan.Before {
			if strings.HasPrefix(key, "name-") {
				encodedName, err := json.Marshal(name)
				if err != nil {
					return j, err
				}
				reserved += 320 + 2*len(encodedName)
			}
		}
		if len(b)+reserved > 64<<10 {
			return j, errors.New("The maintenance timeline exceeds the task record limit. Select fewer VMs.")
		}
	}
	tx, e := s.db.Begin()
	if e != nil {
		return j, e
	}
	defer tx.Rollback()
	// Preserve the latest verified copy and restore test when older task history expires.
	_, e = tx.Exec("DELETE FROM jobs WHERE state IN ('succeeded','failed','cancelled') AND updated < ? AND id NOT IN ("+latestProtectionJobs+")", time.Now().Add(-30*24*time.Hour).Unix())
	if e != nil {
		return j, e
	}
	var count int
	if e = tx.QueryRow("SELECT count(*) FROM jobs").Scan(&count); e != nil {
		return j, e
	}
	if count >= 10000 {
		return j, errors.New("operation record limit reached")
	}
	if j.Plan.Change.Kind == "maintenance.run" && j.Plan.Change.Mode == "resume" {
		// Link the parent in the same transaction as admission and resource locks.
		// A retry is possible if the previous child never reached a power command.
		res, err := tx.Exec(`UPDATE jobs SET body=CAST(json_set(CAST(body AS TEXT),'$.maintenanceNext',?) AS BLOB)
  WHERE id=? AND state='failed' AND json_extract(CAST(body AS TEXT),'$.code')='STARTUP_BLOCKED'
  AND (json_extract(CAST(body AS TEXT),'$.maintenanceNext') IS NULL OR
  json_extract(CAST(body AS TEXT),'$.maintenanceNext') IN (SELECT id FROM jobs WHERE state='cancelled' OR
  (state='failed' AND json_extract(CAST(body AS TEXT),'$.stage')='preflight')))`, j.ID, j.Plan.Change.Target)
		if err != nil {
			return j, err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return j, errors.New("This maintenance task has already been continued or is unavailable.")
		}
	}
	if _, e = tx.Exec("INSERT INTO jobs VALUES(?,?,?,?,?)", j.ID, j.Key, j.State, j.Updated.Unix(), b); e != nil {
		return j, e
	}
	for _, resource := range j.Plan.Resources {
		if _, e = tx.Exec("INSERT INTO resources VALUES(?,?)", resource, j.ID); e != nil {
			return j, errors.New("resource has an active or unresolved operation")
		}
	}
	return j, tx.Commit()
}
func (s *Store) Update(j model.Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.update(j)
	// Free preallocated pool capacity only to finish recovery recording, never to admit work.
	if isFull(err) {
		if releaseErr := s.releaseReserve(); releaseErr == nil {
			return s.update(j)
		}
	}
	return err
}
func (s *Store) update(j model.Job) error {
	if e := s.check(); e != nil {
		return e
	}
	b, e := json.Marshal(j)
	if e != nil {
		return e
	}
	if len(b) > 64<<10 {
		return errors.New("operation record exceeds limit")
	}
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	res, e := tx.Exec("UPDATE jobs SET state=?,updated=?,body=? WHERE id=?", j.State, j.Updated.Unix(), b, j.ID)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return errors.New("job missing")
	}
	if j.Terminal() {
		if _, e = tx.Exec("DELETE FROM resources WHERE job=?", j.ID); e != nil {
			return e
		}
	}
	return tx.Commit()
}

// Recovery never replays a queued or submitted change. Locks remain until inspected.
func (s *Store) Recover() error {
	rows, e := s.db.Query("SELECT body FROM jobs WHERE state NOT IN ('succeeded','failed','cancelled','recovery_required','partial')")
	if e != nil {
		return e
	}
	var jobs []model.Job
	for rows.Next() {
		var b []byte
		var j model.Job
		if e = rows.Scan(&b); e != nil {
			rows.Close()
			return e
		}
		if e = json.Unmarshal(b, &j); e != nil {
			rows.Close()
			return e
		}
		jobs = append(jobs, j)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, j := range jobs {
		j.State = "recovery_required"
		j.Code = "INTERRUPTED"
		j.Message = "The service restarted. Inspect actual VM state before resolving this operation."
		j.Updated = time.Now().UTC()
		if e = s.Update(j); e != nil {
			return e
		}
	}
	return nil
}
func SafePath(root, name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
		return "", fmt.Errorf("invalid artifact name")
	}
	return filepath.Join(root, name), nil
}

// RetentionIdle also catches unknown states and orphaned locks; never rely on a paginated task list.
func (s *Store) RetentionIdle(ctx context.Context, current string) error {
	if e := s.check(); e != nil {
		return e
	}
	var blocked bool
	e := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM jobs WHERE id!=? AND state NOT IN ('succeeded','failed','cancelled')) OR EXISTS(SELECT 1 FROM resources WHERE job!=?)`, current, current).Scan(&blocked)
	if e != nil {
		return e
	}
	if blocked {
		return errors.New("another operation is active or requires recovery")
	}
	return s.check()
}
