// SPDX-License-Identifier: GPL-2.0-only
package telemetry

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unraid-advanced-vm/internal/storage"
	"unraid-advanced-vm/internal/virt"
)

type HistoryPage struct {
	Samples    []Entry `json:"samples"`
	NextBefore string  `json:"nextBefore,omitempty"`
}

// ReadHistory never initializes or upgrades storage. Reading retained samples
// is explicit and remains possible with background collection disabled.
func ReadHistory(ctx context.Context, directory, id, before string) (HistoryPage, error) {
	g, err := storage.Open(directory)
	if err != nil {
		return HistoryPage{}, err
	}
	dir, err := g.Pin()
	if err != nil {
		return HistoryPage{}, err
	}
	defer dir.Close()
	path := filepath.Join(fmt.Sprintf("/proc/self/fd/%d", dir.Fd()), "history.sqlite")
	return readHistoryDB(ctx, path, g.Check, id, before)
}
func readHistoryDB(parent context.Context, path string, check func() error, id, before string) (HistoryPage, error) {
	page := HistoryPage{Samples: []Entry{}}
	if !virt.ValidUUID(id) {
		return page, errors.New("invalid history VM identity")
	}
	id = strings.ToLower(id)
	now := time.Now().UTC()
	end := now.Add(time.Minute)
	if before != "" {
		var err error
		end, err = time.Parse(time.RFC3339Nano, before)
		if err != nil || end.Before(now.Add(-7*24*time.Hour)) || end.After(now.Add(time.Minute)) {
			return page, errors.New("invalid history cursor")
		}
	}
	err := withHistoryDB(parent, path, check, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT at, CASE WHEN length(body) <= 2097152 THEN body ELSE NULL END FROM samples WHERE at >= ? AND at < ? ORDER BY at DESC LIMIT 121", now.Add(-7*24*time.Hour).UnixNano(), end.UnixNano())
		if err != nil {
			return err
		}
		defer rows.Close()
		count, used := 0, 0
		var previous time.Time
		for rows.Next() {
			var at int64
			var body []byte
			if err = rows.Scan(&at, &body); err != nil {
				return err
			}
			if count == 120 {
				page.NextBefore = previous.Format(time.RFC3339Nano)
				break
			}
			var sample map[string]map[string]uint64
			if len(body) == 0 || json.Unmarshal(body, &sample) != nil {
				return errors.New("invalid history record")
			}
			values, exists := sample[id]
			if exists {
				filtered, err := json.Marshal(map[string]map[string]uint64{id: values})
				if err != nil {
					return err
				}
				if used+len(filtered)+64 > 2<<20 {
					if count == 0 {
						return errors.New("history response budget exceeded")
					}
					page.NextBefore = previous.Format(time.RFC3339Nano)
					break
				}
				page.Samples = append(page.Samples, Entry{At: time.Unix(0, at).UTC(), Data: filtered})
				used += len(filtered) + 64
			}
			// Advance across samples where this UUID was absent too. Legacy
			// name-keyed samples are deliberately not guessed or reassigned.
			previous = time.Unix(0, at).UTC()
			count++
		}
		if err = rows.Err(); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return HistoryPage{}, err
	}
	slices.Reverse(page.Samples)
	return page, nil
}

func withHistoryDB(parent context.Context, path string, check func() error, read func(context.Context, *sql.DB) error) error {
	if err := check(); err != nil {
		return err
	}
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		stat, err := os.Lstat(path + suffix)
		if os.IsNotExist(err) {
			if suffix == "" {
				return nil
			}
			continue
		}
		if err != nil {
			return err
		}
		if !stat.Mode().IsRegular() {
			return errors.New("history files must be regular files")
		}
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	if _, err = db.ExecContext(ctx, "PRAGMA busy_timeout=2000"); err != nil {
		return err
	}
	var version, application int
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if err = db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&application); err != nil {
		return err
	}
	if version != 1 || application != 1096174920 {
		return errors.New("unsupported history schema")
	}
	if err = read(ctx, db); err != nil {
		return err
	}
	return check()
}
