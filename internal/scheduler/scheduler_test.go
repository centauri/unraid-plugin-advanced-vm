package scheduler

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

const vm = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

func instant(s string) time.Time {
	v, e := time.Parse(time.RFC3339, s)
	if e != nil {
		panic(e)
	}
	return v
}
func spec() Spec {
	return Spec{VMID: vm, Enabled: true, Time: "02:30", Timezone: "Europe/Amsterdam", Weekdays: []int{0, 1, 2, 3, 4, 5, 6}}
}
func TestCivilSchedulesAcrossClockChanges(t *testing.T) {
	for _, tc := range []struct{ name, zone, clock, after, want string }{
		{"spring gap", "Europe/Amsterdam", "02:30", "2026-03-28T12:00:00Z", "2026-03-30T00:30:00Z"},
		{"fall first", "Europe/Amsterdam", "02:30", "2026-10-24T12:00:00Z", "2026-10-25T00:30:00Z"},
		{"fall second never chosen", "Europe/Amsterdam", "02:30", "2026-10-25T00:45:00Z", "2026-10-26T01:30:00Z"},
		{"half hour gap", "Australia/Lord_Howe", "02:15", "2026-10-03T12:00:00Z", "2026-10-04T15:15:00Z"},
		{"fractional zone", "Asia/Kathmandu", "02:30", "2026-11-14T00:00:00Z", "2026-11-14T20:45:00Z"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := spec()
			s.Timezone = tc.zone
			s.Time = tc.clock
			got, e := Next(s, instant(tc.after), "")
			if e != nil || !got.Equal(instant(tc.want)) {
				t.Fatal(got, e, tc.want)
			}
		})
	}
	s := spec()
	s.Weekdays = []int{1}
	got, e := Next(s, instant("2026-11-13T00:00:00Z"), "")
	if e != nil || got.Weekday() != time.Monday {
		t.Fatal(got, e)
	}
	got, e = Next(s, instant("2026-11-13T00:00:00Z"), "2026-12-01")
	if e != nil || !got.After(instant("2026-12-01T00:00:00Z")) {
		t.Fatal("clock rollback replayed", got, e)
	}
}
func TestValidationRejectsAmbiguousOrUnboundedSchedules(t *testing.T) {
	for _, mutate := range []func(*Spec){func(s *Spec) { s.Time = "24:00" }, func(s *Spec) { s.Time = "2:30" }, func(s *Spec) { s.Timezone = "Local" }, func(s *Spec) { s.Timezone = "../etc/passwd" }, func(s *Spec) { s.Weekdays = []int{1, 1} }, func(s *Spec) { s.Weekdays = nil }, func(s *Spec) { s.VMID = "command" }} {
		s := spec()
		mutate(&s)
		if Validate([]Spec{s}) == nil {
			t.Fatal(s)
		}
	}
	if Validate([]Spec{spec(), spec()}) == nil {
		t.Fatal("duplicate VM accepted")
	}
}
func fixture(t *testing.T) (*Runner, string, *bool, *int) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "schedules.sqlite")
	lost := false
	store, e := openDB(path, func() error {
		if lost {
			return errors.New("pool missing")
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { store.Close() })
	calls := 0
	r := &Runner{Store: store, Dispatch: func(context.Context, Spec, Run) (string, error) { calls++; return "job-1", nil }, Lookup: func(string) (string, error) { return "", sql.ErrNoRows }}
	return r, path, &lost, &calls
}
func tick(t *testing.T, r *Runner, at string, paused string) {
	t.Helper()
	if e := r.Tick(context.Background(), []Spec{spec()}, instant(at), paused); e != nil {
		t.Fatal(e)
	}
}
func TestNoIdleWritesAndOncePerDayAfterRestart(t *testing.T) {
	r, path, _, calls := fixture(t)
	tick(t, r, "2026-11-14T00:00:00Z", "")
	before, _ := os.Stat(path)
	bytes, _ := os.ReadFile(path)
	for i := 0; i < 30; i++ {
		tick(t, r, "2026-11-14T00:01:00Z", "")
	}
	after, _ := os.Stat(path)
	again, _ := os.ReadFile(path)
	if !before.ModTime().Equal(after.ModTime()) || string(bytes) != string(again) {
		t.Fatal("idle scheduler rewrote database")
	}
	tick(t, r, "2026-11-14T01:30:02Z", "")
	tick(t, r, "2026-11-14T01:30:15Z", "")
	if *calls != 1 {
		t.Fatal("duplicate dispatch", *calls)
	}
	r.started = false
	tick(t, r, "2026-11-14T01:30:25Z", "")
	if *calls != 1 {
		t.Fatal("restart repeated task")
	}
	runs, e := r.Store.Runs(false)
	if e != nil || len(runs) != 1 || runs[0].State != "submitted" || runs[0].JobID != "job-1" {
		t.Fatal(runs, e)
	}
}
func TestRestartMissedPausedAndChangedSchedulesDoNotCatchUp(t *testing.T) {
	for _, mode := range []string{"restart", "late", "paused", "edited", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			r, _, _, calls := fixture(t)
			tick(t, r, "2026-11-14T00:00:00Z", "")
			at := "2026-11-14T01:30:05Z"
			paused := ""
			s := spec()
			switch mode {
			case "restart":
				r.started = false
			case "late":
				at = "2026-11-16T10:00:00Z"
			case "paused":
				paused = "VM changes disabled"
			case "edited":
				s.Time = "02:31"
			case "disabled":
				s.Enabled = false
			}
			if e := r.Tick(context.Background(), []Spec{s}, instant(at), paused); e != nil {
				t.Fatal(e)
			}
			if *calls != 0 {
				t.Fatal("unexpected dispatch")
			}
			runs, e := r.Store.Runs(false)
			if e != nil {
				t.Fatal(e)
			}
			if mode == "edited" || mode == "disabled" {
				if len(runs) != 0 {
					t.Fatal(runs)
				}
			} else if len(runs) != 1 || runs[0].State != "skipped" {
				t.Fatal(runs)
			}
		})
	}
}
func TestPoolLossAndFailedDispatchAreRecordedWithoutReplay(t *testing.T) {
	r, _, lost, calls := fixture(t)
	tick(t, r, "2026-11-14T00:00:00Z", "")
	*lost = true
	if e := r.Tick(context.Background(), []Spec{spec()}, instant("2026-11-14T01:30:02Z"), ""); e == nil || *calls != 0 {
		t.Fatal("lost pool dispatched", e)
	}
	*lost = false
	r.Dispatch = func(context.Context, Spec, Run) (string, error) {
		*calls++
		return "", errors.New("VM must already be stopped")
	}
	tick(t, r, "2026-11-14T01:30:10Z", "")
	tick(t, r, "2026-11-14T01:30:20Z", "")
	runs, _ := r.Store.Runs(false)
	if *calls != 1 || len(runs) != 1 || runs[0].State != "skipped" || !strings.Contains(runs[0].Reason, "stopped") {
		t.Fatal(runs, *calls)
	}
}
func TestClaimCrashReconciliationNeverDispatchesAgain(t *testing.T) {
	for _, submitted := range []bool{false, true} {
		t.Run(map[bool]string{false: "before submit", true: "after submit"}[submitted], func(t *testing.T) {
			r, _, _, calls := fixture(t)
			tick(t, r, "2026-11-14T00:00:00Z", "")
			old, _ := r.Store.Get(vm)
			next := old
			next.HighDay = "2026-11-14"
			next.Next = instant("2026-11-15T01:30:00Z")
			key := "schedule:" + vm + ":2026-11-14"
			ok, e := r.Store.Claim(old, next, Run{Key: key, VMID: vm, Due: old.Next, Recorded: old.Next}, spec())
			if e != nil || !ok {
				t.Fatal(e)
			}
			r.started = false
			r.Lookup = func(k string) (string, error) {
				if k != key {
					t.Fatal(k)
				}
				if submitted {
					return "existing-job", nil
				}
				return "", sql.ErrNoRows
			}
			tick(t, r, "2026-11-14T01:30:05Z", "")
			if *calls != 0 {
				t.Fatal("claim replayed")
			}
			runs, _ := r.Store.Runs(false)
			want := "interrupted"
			if submitted {
				want = "submitted"
			}
			if len(runs) != 1 || runs[0].State != want {
				t.Fatal(runs)
			}
		})
	}
}
func TestFailedOutcomeWriteIsReconciledWithoutSecondSubmission(t *testing.T) {
	r, _, lost, calls := fixture(t)
	tick(t, r, "2026-11-14T00:00:00Z", "")
	r.Dispatch = func(context.Context, Spec, Run) (string, error) { *calls++; *lost = true; return "existing-job", nil }
	if e := r.Tick(context.Background(), []Spec{spec()}, instant("2026-11-14T01:30:01Z"), ""); e == nil {
		t.Fatal("pool loss ignored")
	}
	*lost = false
	r.Lookup = func(string) (string, error) { return "existing-job", nil }
	tick(t, r, "2026-11-14T01:30:20Z", "")
	runs, _ := r.Store.Runs(false)
	if *calls != 1 || len(runs) != 1 || runs[0].State != "submitted" {
		t.Fatal(runs, *calls)
	}
}
func TestForeignSchemaAndSymlinkRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schedules.sqlite")
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec("PRAGMA user_version=99")
	if e != nil {
		t.Fatal(e)
	}
	db.Close()
	before, _ := os.ReadFile(path)
	if s, e := openDB(path, func() error { return nil }); e == nil {
		s.Close()
		t.Fatal("newer schema accepted")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("unknown schema changed")
	}
	alias := path + "-alias"
	if e = os.Symlink(path, alias); e != nil {
		t.Fatal(e)
	}
	if s, e := openDB(alias, func() error { return nil }); e == nil {
		s.Close()
		t.Fatal("symlink accepted")
	}
}

func TestCaptureModes(t *testing.T) {
	for capture, value := range map[string]string{"": "", "live-crash": "crash", "live-filesystem": "filesystem"} {
		s := spec()
		s.Capture = capture
		c, e := s.Change()
		if e != nil || c.Value != value || c.VMID != s.VMID || value == "" && c.Kind != "backup.complete" || value != "" && c.Kind != "backup.live" {
			t.Fatal(c, e)
		}
	}
	s := spec()
	s.Capture = "auto"
	if Validate([]Spec{s}) == nil {
		t.Fatal("silently accepted an ambiguous capture policy")
	}
}

func TestBackupAndSnapshotHaveIndependentOccurrencesForSameVM(t *testing.T) {
	backup := spec()
	snapshot := backup
	snapshot.Capture, snapshot.Keep = "snapshot", 3
	if e := Validate([]Spec{backup, snapshot}); e != nil {
		t.Fatal(e)
	}
	r, _, _, calls := fixture(t)
	for _, at := range []string{"2026-11-14T00:00:00Z", "2026-11-14T01:30:01Z", "2026-11-14T01:30:15Z"} {
		if e := r.Tick(context.Background(), []Spec{backup, snapshot}, instant(at), ""); e != nil {
			t.Fatal(e)
		}
	}
	runs, e := r.Store.Runs(false)
	if e != nil || *calls != 2 || len(runs) != 2 || runs[0].Key == runs[1].Key {
		t.Fatal(runs, *calls, e)
	}
	for _, s := range []Spec{snapshot, backup} {
		w, e := r.Store.Get(s.Slot())
		if e != nil || w.HighDay != "2026-11-14" {
			t.Fatal(w, e)
		}
	}
	ch, e := snapshot.Occurrence(runs[0].Due)
	if e != nil || ch.Target != "Auto-20261114T0130Z" || ch.Kind != "snapshot.create" {
		t.Fatal(ch, e)
	}
}

func TestDurabilityAfterConnectionReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schedules #1.sqlite")
	s, err := openDB(path, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	// Discard the original connection so a connection-local setup cannot
	// accidentally make the durability check pass.
	s.db.SetMaxIdleConns(0)
	var mode string
	var syncLevel int
	if err := s.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("PRAGMA synchronous").Scan(&syncLevel); err != nil {
		t.Fatal(err)
	}
	if mode != "delete" || syncLevel != 3 {
		t.Fatalf("durability after reconnect: journal %q, synchronous %d", mode, syncLevel)
	}
}

func TestIncrementalSchedulesNeverSelectShutdownCapture(t *testing.T) {
	for _, capture := range []string{"incremental-crash", "incremental-filesystem"} {
		s := spec()
		s.Capture = capture
		if e := Validate([]Spec{s}); e != nil {
			t.Fatal(e)
		}
		change, e := s.Occurrence(time.Now())
		if e != nil || change.Kind != "backup.incremental" || change.Mode != "auto" || change.Target != "" || change.Value != strings.TrimPrefix(capture, "incremental-") {
			t.Fatal(change, e)
		}
	}
}

func TestCopyScheduleIndependentOfCapture(t *testing.T) {
	capture := spec()
	copy := capture
	copy.Capture = "copy-external"
	copy.Destination = strings.Repeat("a", 32)
	if err := Validate([]Spec{capture, copy}); err != nil || capture.Slot() == copy.Slot() {
		t.Fatal(err)
	}
	ch, err := copy.Occurrence(time.Now())
	if err != nil || ch.Kind != "backup.copy" || ch.Mode != "external" || ch.Value != copy.Destination || ch.Target != "" {
		t.Fatal(ch, err)
	}
	old := copy.revision()
	copy.Destination = strings.Repeat("b", 32)
	if old == copy.revision() {
		t.Fatal("destination change lost")
	}
	copy.Destination = ""
	if Validate([]Spec{copy}) == nil {
		t.Fatal("missing target accepted")
	}
}

func TestCompletedScheduledCopyDoesNotWarnOrRepeat(t *testing.T) {
	r, _, _, calls := fixture(t)
	copy := spec()
	copy.Capture = "copy-external"
	copy.Destination = strings.Repeat("a", 32)
	r.Dispatch = func(context.Context, Spec, Run) (string, error) { *calls++; return "", ErrCopyCurrent }
	r.OnSkip = func(Spec, Run) { t.Fatal("current copy generated a skip warning") }
	for _, when := range []string{"2026-11-14T00:00:00Z", "2026-11-14T01:30:02Z", "2026-11-14T01:30:12Z"} {
		if err := r.Tick(context.Background(), []Spec{copy}, instant(when), ""); err != nil {
			t.Fatal(err)
		}
	}
	runs, err := r.Store.Runs(false)
	if err != nil || len(runs) != 1 || runs[0].State != "up_to_date" || *calls != 1 {
		t.Fatal(runs, err)
	}
}
