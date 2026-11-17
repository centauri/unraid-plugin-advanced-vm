// SPDX-License-Identifier: GPL-2.0-only
package telemetry

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"time"
	"unraid-advanced-vm/internal/storage"
)

type History struct {
	db    *sql.DB
	dir   *os.File
	check func() error
	path  string
}

func OpenHistory(path string) (*History, error) {
	g, e := storage.Open(path)
	if e != nil {
		return nil, e
	}
	d, e := g.Pin()
	if e != nil {
		return nil, e
	}
	p := filepath.Join(fmt.Sprintf("/proc/self/fd/%d", d.Fd()), "history.sqlite")
	h, e := openHistoryDB(p, g.Check)
	if e != nil {
		d.Close()
		return nil, e
	}
	h.dir = d
	return h, nil
}
func openHistoryDB(p string, check func() error) (*History, error) {
	if e := check(); e != nil {
		return nil, e
	}
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		if st, err := os.Lstat(p + suffix); err == nil && !st.Mode().IsRegular() {
			return nil, errors.New("history files must be regular files")
		}
	}
	db, e := sql.Open("sqlite", p)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	h := &History{db: db, check: check, path: p}
	var pageSize, version int
	if e = db.QueryRow("PRAGMA page_size").Scan(&pageSize); e != nil {
		h.Close()
		return nil, e
	}
	if e = db.QueryRow("PRAGMA user_version").Scan(&version); e != nil {
		h.Close()
		return nil, e
	}
	var application int
	if e = db.QueryRow("PRAGMA application_id").Scan(&application); e != nil {
		h.Close()
		return nil, e
	}
	if version == 0 {
		var count int
		if e = db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table'").Scan(&count); e != nil || count != 0 {
			h.Close()
			return nil, errors.New("history database is not empty")
		}
	}
	if pageSize != 4096 || version > 1 || (version == 1 && application != 1096174920) {
		h.Close()
		return nil, errors.New("unsupported history schema")
	}
	for _, q := range []string{"PRAGMA journal_mode=DELETE", "PRAGMA synchronous=NORMAL", "PRAGMA auto_vacuum=INCREMENTAL", "PRAGMA max_page_count=28672", "PRAGMA busy_timeout=2000"} {
		if _, e = db.Exec(q); e != nil {
			h.Close()
			return nil, e
		}
	}
	if version == 0 {
		tx, err := db.Begin()
		if err != nil {
			h.Close()
			return nil, err
		}
		for _, q := range []string{`CREATE TABLE samples(at INTEGER PRIMARY KEY, body BLOB NOT NULL)`, "PRAGMA application_id=1096174920", "PRAGMA user_version=1"} {
			if _, err = tx.Exec(q); err != nil {
				tx.Rollback()
				h.Close()
				return nil, err
			}
		}
		if err = tx.Commit(); err != nil {
			h.Close()
			return nil, err
		}
	}
	if err := os.Chmod(p, 0600); err != nil {
		h.Close()
		return nil, err
	}
	return h, nil
}
func (h *History) Close() {
	h.db.Close()
	if h.dir != nil {
		h.dir.Close()
	}
}
func (h *History) Append(entries []Entry) error {
	if len(entries) == 0 {
		return nil
	}
	if e := h.check(); e != nil {
		return e
	}
	var size int64
	for _, suffix := range []string{"", "-journal"} {
		if st, e := os.Stat(h.path + suffix); e == nil {
			size += st.Size()
		}
	}
	if size > 224<<20 {
		return errors.New("history file budget reached")
	}
	tx, e := h.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("DELETE FROM samples WHERE at < ?", time.Now().Add(-7*24*time.Hour).UnixNano()); e != nil {
		return e
	}
	// Admit the complete RAM window in one transaction, leaving room for
	// SQLite pages and the rollback journal within the history quota.
	pending := 0
	for _, entry := range entries {
		pending += len(entry.Data)
	}
	if pending > 48<<20 {
		return errors.New("history batch exceeds the RAM budget")
	}
	for {
		var used int64
		if e = tx.QueryRow("SELECT COALESCE(SUM(length(body)),0) FROM samples").Scan(&used); e != nil {
			return e
		}
		if used+int64(pending) <= 80<<20 {
			break
		}
		if _, e = tx.Exec("DELETE FROM samples WHERE at IN (SELECT at FROM samples ORDER BY at LIMIT 128)"); e != nil {
			return e
		}
	}
	inserted := int64(0)
	for _, v := range entries {
		if len(v.Data) > 2<<20 || !json.Valid(v.Data) || v.At.Before(time.Now().Add(-7*24*time.Hour)) || v.At.After(time.Now().Add(time.Minute)) {
			continue
		}
		r, err := tx.Exec("INSERT OR IGNORE INTO samples VALUES(?,?)", v.At.UnixNano(), []byte(v.Data))
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return err
		}
		inserted += n
	}
	if inserted == 0 {
		return nil
	}
	if _, e = tx.Exec("CREATE TABLE IF NOT EXISTS history_flush (id INTEGER PRIMARY KEY CHECK(id=1), written_at INTEGER NOT NULL)"); e != nil {
		return e
	}
	if _, e = tx.Exec("INSERT OR REPLACE INTO history_flush VALUES(1,?)", time.Now().UTC().UnixNano()); e != nil {
		return e
	}
	if _, e = tx.Exec(`DELETE FROM samples WHERE at IN (SELECT at FROM samples ORDER BY at LIMIT MAX(0,(SELECT count(*) FROM samples)-10080))`); e != nil {
		return e
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	_, e = h.db.Exec("PRAGMA incremental_vacuum(128)")
	return e
}
