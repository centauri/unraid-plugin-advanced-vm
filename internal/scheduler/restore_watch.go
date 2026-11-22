// SPDX-License-Identifier: GPL-2.0-only
package scheduler

import (
	"database/sql"
	"errors"
	"time"
	"unraid-advanced-vm/internal/model"
)

type RestoreHealth struct {
	VMID              string     `json:"vmId"`
	Deadline          *time.Time `json:"deadline,omitempty"`
	OverdueSince      *time.Time `json:"overdueSince,omitempty"`
	LastSuccess       *time.Time `json:"lastSuccess,omitempty"`
	scope, occurrence string
}
type RestoreNotice struct {
	ID, Slot  string
	Recovered bool
}

func (s Spec) restoreScope() string { return model.Revision(s.VMID, s.Destination, s.Check) }
func unixTimePointer(n int64) *time.Time {
	if n == 0 {
		return nil
	}
	t := time.Unix(n, 0).UTC()
	return &t
}
func (s *Store) RestoreHealth() ([]RestoreHealth, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query("SELECT substr(slot,9),scope,occurrence,deadline,incident,success FROM restore_watch ORDER BY slot")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RestoreHealth{}
	for rows.Next() {
		var w RestoreHealth
		var due, late, success int64
		if err = rows.Scan(&w.VMID, &w.scope, &w.occurrence, &due, &late, &success); err != nil {
			return nil, err
		}
		w.Deadline, w.OverdueSince = unixTimePointer(due), unixTimePointer(late)
		if success != 0 {
			stamp := time.Unix(0, success).UTC()
			w.LastSuccess = &stamp
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// Compare only the job submitted for this policy occurrence. A backup, an unrelated
// manual test or an earlier scheduled job cannot close this incident.
func (r *Runner) checkRestoreWatches(specs []Spec, now time.Time) error {
	active := map[string]Spec{}
	for _, spec := range specs {
		if spec.IsRestoreTest() && spec.Enabled {
			active[spec.Slot()] = spec
		}
	}
	rows, err := r.Store.RestoreHealth()
	if err != nil {
		return err
	}
	var proofErr error
	for _, w := range rows {
		slot := "restore:" + w.VMID
		spec, ok := active[slot]
		if !ok || w.scope != spec.restoreScope() {
			if err := r.Store.forgetWatch(slot); err != nil {
				return err
			}
			continue
		}
		if w.occurrence == "" {
			continue
		}
		if r.RestoreOutcome == nil {
			return errors.New("Scheduled restore outcome reader is unavailable.")
		}
		success, err := r.RestoreOutcome(spec, w.occurrence)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			// An unreadable job journal cannot prove recovery or postpone the deadline.
			proofErr = err
			success = time.Time{}
		}
		if success.IsZero() && (w.OverdueSince != nil || now.Before(*w.Deadline)) {
			continue
		}
		if err := r.Store.advanceWatch(w, success, r.NotifyEnabled == nil || r.NotifyEnabled()); err != nil {
			return err
		}
	}
	// A removed policy may never have reached its first occurrence. Discard its
	// next time too, so re-enabling it cannot warn about time spent disabled.
	stale, err := r.Store.db.Query("SELECT vm FROM schedules WHERE vm LIKE 'restore:%'")
	if err != nil {
		return err
	}
	var removed []string
	present := map[string]bool{}
	for _, s := range specs {
		present[s.Slot()] = true
	}
	for stale.Next() {
		var id string
		if err = stale.Scan(&id); err != nil {
			stale.Close()
			return err
		}
		if !present[id] {
			removed = append(removed, id)
		}
	}
	err = stale.Err()
	stale.Close()
	if err != nil {
		return err
	}
	for _, id := range removed {
		if err = r.Store.beforeWrite(); err != nil {
			return err
		}
		if _, err = r.Store.db.Exec("DELETE FROM schedules WHERE vm=?", id); err != nil {
			return err
		}
	}
	return proofErr
}

func (s *Store) forgetWatch(slot string) error {
	if err := s.beforeWrite(); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM restore_watch WHERE slot=?", slot); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM restore_notice WHERE slot=?", slot); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) advanceWatch(w RestoreHealth, success time.Time, notify bool) error {
	if err := s.beforeWrite(); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	slot := "restore:" + w.VMID
	if success.IsZero() {
		_, err = tx.Exec("UPDATE restore_watch SET incident=deadline WHERE slot=? AND occurrence=?", slot, w.occurrence)
	} else {
		_, err = tx.Exec("UPDATE restore_watch SET success=?,incident=0,deadline=0,occurrence='' WHERE slot=? AND occurrence=?", success.UnixNano(), slot, w.occurrence)
	}
	if err != nil {
		return err
	}
	if success.IsZero() || w.OverdueSince != nil {
		// Keep the latest undelivered state for each VM if notification delivery is down.
		if _, err = tx.Exec("DELETE FROM restore_notice WHERE slot=?", slot); err != nil {
			return err
		}
		if !notify {
			return tx.Commit()
		}
		id := model.Revision(slot, w.occurrence, success.UTC().String())[:32]
		if _, err = tx.Exec("INSERT INTO restore_notice VALUES(?,?,?)", id, slot, !success.IsZero()); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (s *Store) NextRestoreNotice() (RestoreNotice, error) {
	var n RestoreNotice
	if err := s.check(); err != nil {
		return n, err
	}
	err := s.db.QueryRow("SELECT id,slot,recovered FROM restore_notice ORDER BY rowid LIMIT 1").Scan(&n.ID, &n.Slot, &n.Recovered)
	return n, err
}
func (s *Store) AckRestoreNotice(id string) error {
	if err := s.beforeWrite(); err != nil {
		return err
	}
	_, err := s.db.Exec("DELETE FROM restore_notice WHERE id=?", id)
	return err
}
