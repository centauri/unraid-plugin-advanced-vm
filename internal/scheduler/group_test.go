// SPDX-License-Identifier: GPL-2.0-only
package scheduler

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func sharedBackupMembers() []Spec {
	a := spec()
	a.Group = "Weekend guests"
	b := a
	b.VMID = "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee"
	return []Spec{a, b}
}

func groupTick(t *testing.T, r *Runner, specs []Spec, stamp string, paused string) {
	t.Helper()
	if err := r.Tick(context.Background(), specs, instant(stamp), paused); err != nil {
		t.Fatal(err)
	}
}

func TestSharedBackupMembersRunSeriallyAfterOriginalMinute(t *testing.T) {
	r, _, _, _ := fixture(t)
	members := sharedBackupMembers()
	var dispatched []string
	busy := false
	r.Dispatch = func(_ context.Context, s Spec, run Run) (string, error) {
		if busy {
			return "", ErrBusy
		}
		if !run.Due.Equal(instant("2026-11-14T01:30:00Z")) {
			t.Fatal("lost original due time", run)
		}
		busy = true
		dispatched = append(dispatched, s.VMID)
		return "job-" + s.VMID, nil
	}
	groupTick(t, r, members, "2026-11-14T00:00:00Z", "")
	groupTick(t, r, members, "2026-11-14T01:30:09Z", "")
	groupTick(t, r, members, "2026-11-14T02:00:00Z", "")
	runs, err := r.Store.Runs(false)
	if err != nil || len(runs) != 2 {
		t.Fatal(runs, err)
	}
	for _, run := range runs {
		if run.VMID == members[1].VMID && (run.State != "waiting" || run.JobID != "") {
			t.Fatal(run)
		}
	}
	if len(dispatched) != 1 || dispatched[0] != members[0].VMID {
		t.Fatal(dispatched)
	}
	busy = false
	groupTick(t, r, members, "2026-11-14T03:00:00Z", "")
	groupTick(t, r, members, "2026-11-14T03:00:20Z", "")
	if len(dispatched) != 2 || dispatched[1] != members[1].VMID {
		t.Fatal(dispatched)
	}
	runs, err = r.Store.Runs(false)
	if err != nil || len(runs) != 2 {
		t.Fatal(runs, err)
	}
	for _, run := range runs {
		if run.JobID != "job-"+run.VMID || run.State != "submitted" {
			t.Fatal(run)
		}
	}
}

func TestWaitingSharedScheduleRechecksAuthorizationAndRecoversWithoutReplay(t *testing.T) {
	for _, scenario := range []string{"removed", "disabled", "retimed", "renamed", "paused", "expired", "restart", "failure"} {
		t.Run(scenario, func(t *testing.T) {
			r, _, _, _ := fixture(t)
			members := sharedBackupMembers()
			groupTick(t, r, members, "2026-11-14T00:00:00Z", "")
			r.Dispatch = func(context.Context, Spec, Run) (string, error) { return "", ErrBusy }
			groupTick(t, r, members, "2026-11-14T01:30:05Z", "")
			paused, at := "", "2026-11-14T01:36:00Z"
			want := "skipped"
			switch scenario {
			case "removed":
				members = nil
			case "disabled":
				for i := range members {
					members[i].Enabled = false
				}
			case "retimed":
				for i := range members {
					members[i].Time = "06:00"
				}
			case "renamed":
				for i := range members {
					members[i].Group = "Changed"
				}
			case "paused":
				paused = "Service is disabled."
			case "expired":
				at = "2026-11-15T02:30:00Z"
			case "restart":
				r = &Runner{Store: r.Store, Lookup: func(string) (string, error) { return "", sql.ErrNoRows }}
				want = "interrupted"
			}
			attempted := 0
			r.Dispatch = func(_ context.Context, s Spec, _ Run) (string, error) {
				attempted++
				if scenario != "failure" {
					t.Fatal("unexpected submission", s)
				}
				if s.VMID == vm {
					return "", errors.New("This VM cannot be backed up.")
				}
				return "second-job", nil
			}
			groupTick(t, r, members, at, paused)
			if scenario == "failure" && attempted != 2 {
				t.Fatal(attempted)
			}
			runs, err := r.Store.Runs(false)
			if err != nil {
				t.Fatal(err)
			}
			observed := 0
			for _, run := range runs {
				if !run.Due.Equal(instant("2026-11-14T01:30:00Z")) {
					continue
				}
				observed++
				if scenario == "failure" && run.VMID != vm {
					if run.State != "submitted" {
						t.Fatal(run)
					}
				} else if run.State != want {
					t.Fatal(run)
				}
			}
			if observed != 2 {
				t.Fatal(runs)
			}
		})
	}
}

func TestSharedScheduleValidation(t *testing.T) {
	for _, change := range []func(*Spec){
		func(s *Spec) { s.Time = "05:00" }, func(s *Spec) { s.Timezone = "UTC" }, func(s *Spec) { s.Enabled = false },
		func(s *Spec) { s.Group = "weekend guests" }, func(s *Spec) { s.Weekdays = []int{0} }, func(s *Spec) { s.Capture = "live-filesystem" },
		func(s *Spec) { s.Group = "bad\nname" }, func(s *Spec) { s.Group = "   " }, func(s *Spec) { s.Capture = "snapshot"; s.Keep = 3 },
	} {
		members := sharedBackupMembers()
		change(&members[1])
		if Validate(members) == nil {
			t.Fatalf("accepted inconsistent members: %+v", members)
		}
	}
	members := sharedBackupMembers()
	if Validate(members) != nil {
		t.Fatal(members)
	}
	if Validate(append(members, spec())) == nil {
		t.Fatal("duplicate individual schedule")
	}
	if members[0].revision() == spec().revision() {
		t.Fatal("group membership not versioned")
	}
}

func TestSharedScheduleIdentity(t *testing.T) {
	members := sharedBackupMembers()
	const id = "shared:0123456789abcdef0123456789abcdef"
	for _, key := range []string{id, "group:" + members[0].Group} {
		for i := range members {
			members[i].GroupID = key
		}
		if err := Validate(members); err != nil {
			t.Fatal(err)
		}
	}
	for _, change := range []func(*Spec){
		func(s *Spec) { s.GroupID = id },
		func(s *Spec) { s.GroupID = "group:" },
		func(s *Spec) { s.Group = "Another group" },
		func(s *Spec) { s.Group = "" },
	} {
		modified := append([]Spec(nil), members...)
		change(&modified[1])
		if Validate(modified) == nil {
			t.Fatal("accepted conflicting or invalid schedule identity", modified)
		}
	}
}

func TestInterruptedSharedSubmissionResolvedByExistingJob(t *testing.T) {
	r, _, lost, _ := fixture(t)
	specs := sharedBackupMembers()
	groupTick(t, r, specs, "2026-11-14T00:00:00Z", "")
	count := 0
	r.Dispatch = func(context.Context, Spec, Run) (string, error) { count++; *lost = true; return "job-a", nil }
	if err := r.Tick(context.Background(), specs, instant("2026-11-14T01:30:03Z"), ""); err == nil {
		t.Fatal("lost outcome unexpectedly saved")
	}
	*lost = false
	restarted := &Runner{Store: r.Store, Dispatch: r.Dispatch, Lookup: func(key string) (string, error) {
		if key == "schedule:"+vm+":2026-11-14" {
			return "job-a", nil
		}
		return "", sql.ErrNoRows
	}}
	groupTick(t, restarted, specs, "2026-11-14T01:31:00Z", "")
	runs, err := r.Store.Runs(false)
	if err != nil || len(runs) != 2 || count != 1 {
		t.Fatal(runs, err, count)
	}
	for _, run := range runs {
		if run.VMID == vm && run.JobID != "job-a" || run.VMID != vm && run.State != "interrupted" {
			t.Fatal(run)
		}
	}
}

func TestSharedAdmissionChecksUncertainTaskByKey(t *testing.T) {
	r, _, _, _ := fixture(t)
	specs := sharedBackupMembers()
	groupTick(t, r, specs, "2026-11-14T00:00:00Z", "")
	attempts := 0
	r.Dispatch = func(_ context.Context, spec Spec, run Run) (string, error) {
		attempts++
		if spec.VMID == vm {
			return "first-job", errors.New("journal acknowledgement lost")
		}
		return "second-job", nil
	}
	if err := r.Tick(context.Background(), specs, instant("2026-11-14T01:30:03Z"), ""); err == nil {
		t.Fatal("expected an uncertain outcome")
	}
	r.Lookup = func(key string) (string, error) {
		if key != "schedule:"+vm+":2026-11-14" {
			t.Fatal("unexpected lookup", key)
		}
		return "first-job", nil
	}
	groupTick(t, r, specs, "2026-11-14T01:31:00Z", "")
	runs, err := r.Store.Runs(false)
	if err != nil || len(runs) != 2 || attempts != 2 {
		t.Fatal(runs, err, attempts)
	}
	for _, run := range runs {
		if run.State != "submitted" || run.JobID == "" {
			t.Fatal(run)
		}
	}
}
