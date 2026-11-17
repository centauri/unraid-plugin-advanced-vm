// SPDX-License-Identifier: GPL-2.0-only
package scheduler

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Runner is serialized by the owning service. It has no timers or goroutines.
type Runner struct {
	OnSkip func(Spec, Run)

	Store    *Store
	Dispatch func(context.Context, Spec, Run) (string, error)
	Lookup   func(string) (string, error)
	started  bool
}

func (r *Runner) Tick(ctx context.Context, specs []Spec, now time.Time, paused string) error {
	if e := Validate(specs); e != nil {
		return e
	}
	{
		runs, e := r.Store.Runs(true)
		if e != nil {
			return e
		}
		for _, run := range runs {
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
		claimed, e := r.Store.Claim(current, next, run)
		if e != nil {
			return e
		}
		if !claimed {
			continue
		}
		reason := paused
		if !r.started || now.Sub(current.Next) >= time.Minute {
			reason = "Missed schedule; overdue occurrences are skipped without catch-up."
		}
		job := ""
		state := "skipped"
		if reason == "" {
			job, e = r.Dispatch(ctx, spec, run)
			if e != nil {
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
		if state == "skipped" && r.OnSkip != nil {
			r.OnSkip(spec, run)
		}
	}
	r.started = true
	return nil
}
