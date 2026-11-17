// SPDX-License-Identifier: GPL-2.0-only
package journal

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"
	"unraid-advanced-vm/internal/storage"
)

// UnresolvedInDirectory checks the old journal before selecting different state
// storage. It never creates a database, recovers a hot journal or migrates data.
func UnresolvedInDirectory(ctx context.Context, directory string) (bool, error) {
	guard, err := storage.Open(directory)
	if err != nil {
		return false, err
	}
	dir, err := guard.Pin()
	if err != nil {
		return false, err
	}
	defer dir.Close()
	path := filepath.Join(fmt.Sprintf("/proc/self/fd/%d", dir.Fd()), "operations.sqlite")
	return readUnresolved(ctx, path, guard.Check)
}

func readUnresolved(parent context.Context, path string, check func() error) (bool, error) {
	if err := check(); err != nil {
		return false, err
	}
	missing, sideFile := false, false
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		stat, err := os.Lstat(path + suffix)
		if os.IsNotExist(err) {
			if suffix == "" {
				missing = true
			}
			continue
		}
		if err != nil {
			return false, err
		}
		if !stat.Mode().IsRegular() {
			return false, errors.New("journal files must be regular files")
		}
		if suffix != "" {
			sideFile = true
		}
	}
	if missing {
		if sideFile {
			return false, errors.New("operation database is missing but recovery side files remain")
		}
		return false, check()
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return false, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	if _, err = db.ExecContext(ctx, "PRAGMA busy_timeout=2000"); err != nil {
		return false, err
	}
	var version, application int
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return false, err
	}
	if err = db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&application); err != nil {
		return false, err
	}
	if version != 1 || application != 1096174922 {
		return false, errors.New("unsupported operation journal schema")
	}
	var unresolved bool
	// Inspect every record, not the paginated task listing. Stray locks and
	// unknown states also prevent abandoning the existing recovery directory.
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM jobs WHERE state NOT IN ('succeeded','failed','cancelled')) OR EXISTS(SELECT 1 FROM resources)`).Scan(&unresolved)
	if err != nil {
		return false, err
	}
	if err = check(); err != nil {
		return false, err
	}
	return unresolved, nil
}
