// SPDX-License-Identifier: GPL-2.0-only
package scheduler

import (
	"database/sql"
	"errors"
	"fmt"
	_ "modernc.org/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"time"
	"unraid-advanced-vm/internal/storage"
)

type State struct {
	Kind     string    `json:"kind,omitempty"`
	VMID     string    `json:"vmId"`
	Revision string    `json:"-"`
	Next     time.Time `json:"next"`
	HighDay  string    `json:"-"`
}
type Run struct {
	Key      string    `json:"key"`
	VMID     string    `json:"vmId"`
	Due      time.Time `json:"due"`
	Recorded time.Time `json:"recorded"`
	State    string    `json:"state"`
	Reason   string    `json:"reason"`
	JobID    string    `json:"jobId,omitempty"`
}
type Store struct {
	db    *sql.DB
	dir   *os.File
	check func() error
	path  string
}

func Open(directory string) (*Store, error) {
	g, e := storage.Open(directory)
	if e != nil {
		return nil, e
	}
	dir, e := g.Pin()
	if e != nil {
		return nil, e
	}
	s, e := openDB(filepath.Join(fmt.Sprintf("/proc/self/fd/%d", dir.Fd()), "schedules.sqlite"), g.Check)
	if e != nil {
		dir.Close()
		return nil, e
	}
	s.dir = dir
	return s, nil
}
func openDB(path string, check func() error) (*Store, error) {
	if e := check(); e != nil {
		return nil, e
	}
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		st, e := os.Lstat(path + suffix)
		if e == nil && !st.Mode().IsRegular() {
			return nil, errors.New("schedule files must be regular")
		}
		if e != nil && !os.IsNotExist(e) {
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
	fail := func(e error) (*Store, error) { db.Close(); return nil, e }
	var size, version, app int
	for q, p := range map[string]*int{"PRAGMA page_size": &size, "PRAGMA user_version": &version, "PRAGMA application_id": &app} {
		if e = db.QueryRow(q).Scan(p); e != nil {
			return fail(e)
		}
	}
	if size != 4096 || (version != 0 && version != 1) || (version == 1 && app != 1096174923) {
		return fail(errors.New("unsupported schedule database schema"))
	}
	if version == 0 {
		var n int
		if e = db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table'").Scan(&n); e != nil || n != 0 {
			return fail(errors.New("schedule database is not empty"))
		}
	}
	for _, q := range []string{"PRAGMA journal_mode=DELETE", "PRAGMA busy_timeout=2000", "PRAGMA max_page_count=4096"} {
		if _, e = db.Exec(q); e != nil {
			return fail(e)
		}
	}
	if version == 0 {
		tx, e := db.Begin()
		if e != nil {
			return fail(e)
		}
		for _, q := range []string{`CREATE TABLE schedules(vm TEXT PRIMARY KEY, revision TEXT NOT NULL, next INTEGER NOT NULL, high_day TEXT NOT NULL)`, `CREATE TABLE runs(key TEXT PRIMARY KEY, vm TEXT NOT NULL, due INTEGER NOT NULL, recorded INTEGER NOT NULL, state TEXT NOT NULL, reason TEXT NOT NULL, job TEXT NOT NULL)`, `PRAGMA application_id=1096174923`, `PRAGMA user_version=1`} {
			if _, e = tx.Exec(q); e != nil {
				tx.Rollback()
				return fail(e)
			}
		}
		if e = tx.Commit(); e != nil {
			return fail(e)
		}
	}
	// Additive tables leave the version-one schedule and run formats readable by older builds.
	if _, e = db.Exec(`CREATE TABLE IF NOT EXISTS restore_watch(slot TEXT PRIMARY KEY, scope TEXT NOT NULL, occurrence TEXT NOT NULL, deadline INTEGER NOT NULL, incident INTEGER NOT NULL, success INTEGER NOT NULL);
	CREATE TABLE IF NOT EXISTS restore_notice(id TEXT PRIMARY KEY, slot TEXT NOT NULL, recovered INTEGER NOT NULL)`); e != nil {
		return fail(e)
	}
	if e = os.Chmod(path, 0600); e != nil {
		return fail(e)
	}
	s := &Store{db: db, check: check, path: path}
	if e = check(); e != nil {
		return fail(e)
	}
	return s, nil
}
func (s *Store) Close() error {
	e := s.db.Close()
	if s.dir != nil {
		s.dir.Close()
	}
	return e
}
func (s *Store) beforeWrite() error {
	if e := s.check(); e != nil {
		return e
	}
	var total int64
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		if st, e := os.Stat(s.path + suffix); e == nil {
			total += st.Size()
		} else if !os.IsNotExist(e) {
			return e
		}
	}
	if total > 32<<20 {
		return errors.New("schedule journal quota reached")
	}
	return storage.RequireSpace(filepath.Dir(s.path), 8<<20)
}
func (s *Store) Get(id string) (State, error) {
	out := State{VMID: id}
	if e := s.check(); e != nil {
		return out, e
	}
	var next int64
	e := s.db.QueryRow("SELECT revision,next,high_day FROM schedules WHERE vm=?", id).Scan(&out.Revision, &next, &out.HighDay)
	if next != 0 {
		out.Next = time.Unix(next, 0).UTC()
	}
	return out, e
}
func (s *Store) Save(state State) error {
	if e := s.beforeWrite(); e != nil {
		return e
	}
	var count int
	if e := s.db.QueryRow("SELECT count(*) FROM schedules").Scan(&count); e != nil {
		return e
	}
	if count >= 1024 {
		if _, e := s.Get(state.VMID); e != nil {
			return errors.New("schedule identity limit reached")
		}
	}
	next := int64(0)
	if !state.Next.IsZero() {
		next = state.Next.Unix()
	}
	_, e := s.db.Exec("INSERT INTO schedules VALUES(?,?,?,?) ON CONFLICT(vm) DO UPDATE SET revision=excluded.revision,next=excluded.next,high_day=excluded.high_day", state.VMID, state.Revision, next, state.HighDay)
	if e != nil {
		return e
	}
	return s.check()
}

// Claim and advance atomically BEFORE enqueueing. A crash never replays a claim.
func (s *Store) Claim(old, next State, run Run, spec Spec) (bool, error) {
	if e := s.beforeWrite(); e != nil {
		return false, e
	}
	tx, e := s.db.Begin()
	if e != nil {
		return false, e
	}
	defer tx.Rollback()
	result, e := tx.Exec("UPDATE schedules SET next=?,high_day=? WHERE vm=? AND revision=? AND next=?", next.Next.Unix(), next.HighDay, old.VMID, old.Revision, old.Next.Unix())
	if e != nil {
		return false, e
	}
	n, e := result.RowsAffected()
	if e != nil || n != 1 {
		return false, errors.New("schedule changed before claim")
	}
	result, e = tx.Exec("INSERT OR IGNORE INTO runs VALUES(?,?,?,?,?,?,?)", run.Key, run.VMID, run.Due.Unix(), run.Recorded.Unix(), "claimed", run.Reason, "")
	if e != nil {
		return false, e
	}
	n, e = result.RowsAffected()
	if e != nil {
		return false, e
	}
	if n == 1 && spec.IsRestoreTest() {
		_, e = tx.Exec(`INSERT INTO restore_watch VALUES(?,?,?,?,0,0) ON CONFLICT(slot) DO UPDATE SET
		incident=CASE WHEN scope=excluded.scope THEN incident ELSE 0 END,
		success=CASE WHEN scope=excluded.scope THEN success ELSE 0 END,
		scope=excluded.scope,occurrence=excluded.occurrence,deadline=excluded.deadline`, spec.Slot(), spec.restoreScope(), run.Key, run.Due.Add(time.Duration(spec.WindowMinutes)*time.Minute).Unix())
		if e != nil {
			return false, e
		}
	}
	// Never prune claimed records. Completed task details remain in operations.sqlite.
	if _, e = tx.Exec("DELETE FROM runs WHERE state!='claimed' AND key NOT IN (SELECT key FROM runs WHERE state!='claimed' ORDER BY recorded DESC LIMIT 1000)"); e != nil {
		return false, e
	}
	if e = tx.Commit(); e != nil {
		return false, e
	}
	if e = s.check(); e != nil {
		return false, e
	}
	return n == 1, nil
}
func (s *Store) Finish(key, state, reason, job string) error {
	if state != "up_to_date" && state != "submitted" && state != "skipped" && state != "interrupted" {
		return errors.New("invalid schedule outcome")
	}
	if len(reason) > 512 {
		reason = reason[:512]
	}
	if e := s.beforeWrite(); e != nil {
		return e
	}
	_, e := s.db.Exec("UPDATE runs SET state=?,reason=?,job=? WHERE key=? AND state='claimed'", state, reason, job, key)
	if e != nil {
		return e
	}
	return s.check()
}
func (s *Store) Runs(pending bool) ([]Run, error) {
	if e := s.check(); e != nil {
		return nil, e
	}
	q := "SELECT key,vm,due,recorded,state,reason,job FROM runs"
	if pending {
		q += " WHERE state='claimed'"
	}
	q += " ORDER BY recorded DESC LIMIT 1100"
	rows, e := s.db.Query(q)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var r Run
		var due, at int64
		if e = rows.Scan(&r.Key, &r.VMID, &due, &at, &r.State, &r.Reason, &r.JobID); e != nil {
			return nil, e
		}
		r.Due = time.Unix(due, 0).UTC()
		r.Recorded = time.Unix(at, 0).UTC()
		if !pending && r.State == "claimed" && r.Reason == waitingReason {
			r.State = "waiting"
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
