// SPDX-License-Identifier: GPL-2.0-only
package scheduler

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func restoreSpec() Spec {
	s := spec()
	s.Capture = "restore-external"
	s.Destination = "source"
	s.MaxAgeDays = 7
	s.WindowMinutes = 30
	return s
}
func TestRestoreOverdueAcrossRestartAndRecovery(t *testing.T) {
	s := restoreSpec()
	r, path, _, _ := fixture(t)
	failure := true
	var key string
	var proof time.Time
	dispatch := func(_ context.Context, _ Spec, run Run) (string, error) {
		if failure {
			return "", errors.New("download failed")
		}
		key = run.Key
		return "test-job", nil
	}
	lookup := func(spec Spec, k string) (time.Time, error) {
		if k != key {
			return time.Time{}, sql.ErrNoRows
		}
		return proof, nil
	}
	r.RestoreOutcome = lookup
	r.Dispatch = dispatch
	tick := func(stamp string) {
		t.Helper()
		if err := r.Tick(context.Background(), []Spec{s}, instant(stamp), ""); err != nil {
			t.Fatal(err)
		}
	}
	noNotice := func() {
		t.Helper()
		if _, e := r.Store.NextRestoreNotice(); !errors.Is(e, sql.ErrNoRows) {
			t.Fatalf("unexpected notice: %v", e)
		}
	}
	tick("2026-10-24T18:00:00Z")
	tick("2026-10-25T00:30:02Z")
	tick("2026-10-25T00:59:59Z")
	noNotice()
	tick("2026-10-25T01:00:00Z")
	warn, e := r.Store.NextRestoreNotice()
	if e != nil || warn.Recovered {
		t.Fatal(warn, e)
	}
	if err := r.Store.Close(); err != nil {
		t.Fatal(err)
	}
	store, e := openDB(path, func() error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	r = &Runner{Store: store, Dispatch: dispatch, RestoreOutcome: lookup, Lookup: r.Lookup}
	tick("2026-10-25T01:30:04Z") // the repeated local slot must not submit a second test
	pending, e := store.NextRestoreNotice()
	if pending != warn || e != nil {
		t.Fatal(pending, e)
	}
	if e = store.AckRestoreNotice(warn.ID); e != nil {
		t.Fatal(e)
	}
	tick("2026-10-25T01:31:02Z")
	noNotice()
	runs, e := store.Runs(false)
	if e != nil || len(runs) != 1 || runs[0].State != "skipped" {
		t.Fatal(runs, e)
	}
	failure = false
	tick("2026-10-26T01:30:02Z")
	noNotice()
	tick("2026-10-26T02:01:02Z")
	noNotice()
	proof = instant("2026-10-26T02:02:03.123Z")
	tick("2026-10-26T02:02:05Z")
	recovered, e := store.NextRestoreNotice()
	if e != nil || !recovered.Recovered || recovered.ID == warn.ID {
		t.Fatal(recovered, e)
	}
	if e = store.AckRestoreNotice(recovered.ID); e != nil {
		t.Fatal(e)
	}
	tick("2026-10-26T02:03:05Z")
	noNotice()
	health, e := store.RestoreHealth()
	if e != nil || len(health) != 1 || health[0].OverdueSince != nil || health[0].Deadline != nil || !health[0].LastSuccess.Equal(proof) {
		t.Fatal(health, e)
	}
}
func TestMissedRestoreIsNotReplayedAndRemovalCancelsAlerts(t *testing.T) {
	s := restoreSpec()
	r, _, _, calls := fixture(t)
	r.RestoreOutcome = func(Spec, string) (time.Time, error) { return time.Time{}, sql.ErrNoRows }
	apply := func(ss []Spec, at string) {
		t.Helper()
		if err := r.Tick(context.Background(), ss, instant(at), ""); err != nil {
			t.Fatal(err)
		}
	}
	apply([]Spec{s}, "2026-11-14T00:00:00Z")
	apply([]Spec{s}, "2026-11-15T04:00:00Z")
	apply([]Spec{s}, "2026-11-15T04:01:00Z")
	if *calls != 0 {
		t.Fatal("missed test was replayed")
	}
	if _, e := r.Store.NextRestoreNotice(); e != nil {
		t.Fatal(e)
	}
	apply(nil, "2026-11-15T04:02:00Z")
	if _, e := r.Store.NextRestoreNotice(); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal(e)
	}
	apply([]Spec{s}, "2026-11-18T04:02:00Z")
	h, e := r.Store.RestoreHealth()
	if e != nil || len(h) != 0 {
		t.Fatal(h, e)
	}
}
func TestBusyRestoreWorkerAdmitsWithinWindow(t *testing.T) {
	s := restoreSpec()
	r, _, _, _ := fixture(t)
	r.RestoreOutcome = func(Spec, string) (time.Time, error) { return time.Time{}, sql.ErrNoRows }
	attempts := 0
	r.Dispatch = func(context.Context, Spec, Run) (string, error) {
		attempts++
		if attempts == 1 {
			return "", ErrBusy
		}
		return "ready", nil
	}
	for _, at := range []string{"2026-11-14T00:00:00Z", "2026-11-14T01:30:00Z", "2026-11-14T01:42:00Z"} {
		if err := r.Tick(context.Background(), []Spec{s}, instant(at), ""); err != nil {
			t.Fatal(err)
		}
	}
	runs, e := r.Store.Runs(false)
	if e != nil || len(runs) != 1 || runs[0].JobID != "ready" || attempts != 2 {
		t.Fatal(runs, e)
	}
}

func TestDisabledNotificationsKeepHealthWithoutAnObsoleteWarning(t *testing.T) {
	s := restoreSpec()
	r, _, _, _ := fixture(t)
	enabled := true
	r.NotifyEnabled = func() bool { return enabled }
	var proof time.Time
	r.RestoreOutcome = func(Spec, string) (time.Time, error) { return proof, nil }
	tick := func(stamp string) {
		t.Helper()
		if err := r.Tick(context.Background(), []Spec{s}, instant(stamp), ""); err != nil {
			t.Fatal(err)
		}
	}
	tick("2026-11-14T00:00:00Z")
	tick("2026-11-14T01:30:01Z")
	tick("2026-11-14T02:00:00Z")
	if _, err := r.Store.NextRestoreNotice(); err != nil {
		t.Fatal(err)
	}
	enabled = false
	proof = instant("2026-11-14T02:04:00Z")
	tick("2026-11-14T02:05:00Z")
	enabled = true
	tick("2026-11-14T02:06:00Z")
	if _, err := r.Store.NextRestoreNotice(); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("obsolete warning", err)
	}
	health, err := r.Store.RestoreHealth()
	if err != nil || len(health) != 1 || health[0].OverdueSince != nil || health[0].LastSuccess == nil || !health[0].LastSuccess.Equal(proof) {
		t.Fatal(health, err)
	}
}

func TestRestoreWarningIsScopedToTheVM(t *testing.T) {
	a := restoreSpec()
	b := a
	b.VMID = "bbbbbbbb-cccc-dddd-eeee-ffffffffffff"
	r, _, _, _ := fixture(t)
	r.RestoreOutcome = func(spec Spec, _ string) (time.Time, error) {
		if spec.VMID == b.VMID {
			return instant("2026-11-14T01:34:00Z"), nil
		}
		return time.Time{}, nil
	}
	for _, stamp := range []string{"2026-11-14T00:00:00Z", "2026-11-14T01:30:00Z", "2026-11-14T01:30:10Z", "2026-11-14T01:34:00Z", "2026-11-14T02:05:00Z"} {
		if err := r.Tick(context.Background(), []Spec{a, b}, instant(stamp), ""); err != nil {
			t.Fatal(err)
		}
	}
	notice, err := r.Store.NextRestoreNotice()
	if err != nil || notice.Slot != a.Slot() || notice.Recovered {
		t.Fatal(notice, err)
	}
	states, err := r.Store.RestoreHealth()
	if err != nil || len(states) != 2 {
		t.Fatal(states, err)
	}
	for _, s := range states {
		if (s.VMID == a.VMID) != (s.OverdueSince != nil) || (s.VMID == b.VMID) != (s.LastSuccess != nil) {
			t.Fatal(s)
		}
	}
}
