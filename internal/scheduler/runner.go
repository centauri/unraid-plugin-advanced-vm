// SPDX-License-Identifier: GPL-2.0-only
package scheduler

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ErrBusy is returned only before the dispatcher has attempted submission.
var ErrBusy = errors.New("Another task is active; this occurrence is skipped.")

var ErrCopyCurrent = errors.New("The destination already has the latest completed backup.")

const waitingReason = "Waiting for the backup worker."

type member struct {
	spec    Spec
	run     Run
	expires time.Time
}

// Runner is serialized by the owning service. It has no timers or goroutines.
type Runner struct {
	waiting []member
	OnSkip  func(Spec, Run)

	NotifyEnabled  func() bool
	RestoreOutcome func(Spec, string) (time.Time, error)
	Store          *Store
	Dispatch       func(context.Context, Spec, Run) (string, error)
	Lookup         func(string) (string, error)
	started        bool
}

func (r *Runner) Tick(ctx context.Context, specs []Spec, now time.Time, paused string) error {
	if e := Validate(specs); e != nil {
		return e
	}
	if err := r.checkRestoreWatches(specs, now); err != nil {
		return err
	}
	{
		runs, e := r.Store.Runs(true)
		if e != nil {
			return e
		}
		waiting := make(map[string]bool, len(r.waiting))
		for _, item := range r.waiting {
			waiting[item.run.Key] = true
		}
		for _, run := range runs {
			if waiting[run.Key] {
				continue
			}
			id, e := r.Lookup(run.Key)
			if e != nil && e != sql.ErrNoRows {
				return e
			}
			state, reason := "interrupted", "Schedule interrupted before a task could be confirmed; not replayed."
			if id != "" {
				state, reason = "submitted", "Recovered the existing task without submitting it again."
			}
			if e = r.Store.Finish(run.Key, state, reason, id); e != nil {
				return e
			}
		}
	}
	for _, spec := range specs {
		if e := ctx.Err(); e != nil {
			return e
		}
		current, e := r.Store.Get(spec.Slot())
		if e != nil && e != sql.ErrNoRows {
			return e
		}
		if e == sql.ErrNoRows || current.Revision != spec.revision() {
			current.Revision = spec.revision()
			current.Next = time.Time{}
			if spec.Enabled {
				current.Next, e = Next(spec, now, current.HighDay)
				if e != nil {
					return e
				}
			}
			if e = r.Store.Save(current); e != nil {
				return e
			}
			continue
		}
		if !spec.Enabled || current.Next.IsZero() || current.Next.After(now) {
			continue
		}
		run := Run{Key: "schedule:" + spec.Slot() + ":" + Day(spec, current.Next), VMID: spec.VMID, Due: current.Next, Recorded: now}
		next := current
		for _, day := range []string{Day(spec, current.Next), Day(spec, now)} {
			if day > next.HighDay {
				next.HighDay = day
			}
		}
		next.Next, e = Next(spec, now, next.HighDay)
		if e != nil {
			return e
		}
		onTime := r.started && now.Sub(current.Next) < time.Minute
		grouped := (spec.Group != "" || spec.IsRestoreTest()) && paused == "" && onTime
		if grouped {
			run.Reason = waitingReason
		}
		claimed, e := r.Store.Claim(current, next, run, spec)
		if e != nil {
			return e
		}
		if !claimed {
			continue
		}
		if grouped {
			expires := next.Next
			if spec.IsRestoreTest() {
				expires = run.Due.Add(time.Duration(spec.WindowMinutes) * time.Minute)
			}
			r.waiting = append(r.waiting, member{spec: spec, run: run, expires: expires})
			continue
		}
		reason := paused
		if !onTime {
			reason = "Missed schedule; overdue occurrences are skipped without catch-up."
		}
		job := ""
		state := "skipped"
		if reason == "" {
			job, e = r.Dispatch(ctx, spec, run)
			if e != nil && job != "" {
				// The journal may already have committed the task. Reconcile by key.
				return e
			}
			if errors.Is(e, ErrCopyCurrent) {
				state, reason = "up_to_date", e.Error()
			} else if e != nil {
				reason = e.Error()
			} else if job == "" {
				return errors.New("schedule dispatcher returned no task identity")
			} else {
				state = "submitted"
				reason = "Scheduled task submitted. Follow its task for the final outcome."
			}
		}
		if e = r.Store.Finish(run.Key, state, reason, job); e != nil {
			return e
		}
		if state == "skipped" && !spec.IsRestoreTest() && r.OnSkip != nil {
			r.OnSkip(spec, run)
		}
	}
	r.started = true
	return r.dispatchWaiting(ctx, specs, now, paused)
}

// Each waiting member has a durable occurrence claim, but only this service
// instance may start it. A restart reconciles claims through Lookup instead.
func (r *Runner) dispatchWaiting(ctx context.Context, specs []Spec, now time.Time, paused string) error {
	current := make(map[string]Spec, len(specs))
	for _, spec := range specs {
		current[spec.Slot()] = spec
	}
	workerAvailable := true
	for i := 0; i < len(r.waiting); {
		if err := ctx.Err(); err != nil {
			return err
		}
		item := r.waiting[i]
		spec, exists := current[item.spec.Slot()]
		reason := paused
		if !exists || spec.revision() != item.spec.revision() {
			reason = "The schedule was changed or removed."
		} else if !now.Before(item.expires) || now.Before(item.run.Due) {
			reason = "The scheduled start window expired."
		}
		job, state := "", "skipped"
		if reason == "" {
			if !workerAvailable {
				i++
				continue
			}
			var err error
			job, err = r.Dispatch(ctx, spec, item.run)
			if errors.Is(err, ErrBusy) {
				workerAvailable = false
				i++
				continue
			}
			if err != nil && job != "" {
				r.waiting = append(r.waiting[:i], r.waiting[i+1:]...)
				return err
			}
			if err != nil {
				reason = err.Error()
			} else if job != "" {
				state, reason = "submitted", "Scheduled task submitted. Follow its task for the final outcome."
			}
		}
		// From the first submission attempt onward, recovery checks the job key.
		// A failed outcome write must never cause another dispatch.
		r.waiting = append(r.waiting[:i], r.waiting[i+1:]...)
		if reason == "" {
			return errors.New("schedule dispatcher returned no task identity")
		}
		if err := r.Store.Finish(item.run.Key, state, reason, job); err != nil {
			return err
		}
		if state == "skipped" && !item.spec.IsRestoreTest() && r.OnSkip != nil {
			r.OnSkip(item.spec, item.run)
		}
		if state == "submitted" {
			workerAvailable = false
		}
	}
	return nil
}
