// SPDX-License-Identifier: GPL-2.0-only
package journal

import (
	"context"
	"time"
)

type MaintenanceLock struct {
	Job   string `json:"job"`
	State string `json:"state"`
}

type MemoryAssignment struct {
	Updated string `json:"updated"`
	Value   string `json:"value"`
}

type MaintenanceFacts struct {
	Locks  map[string]MaintenanceLock  `json:"locks"`
	Memory map[string]MemoryAssignment `json:"memory"`
}

// Read the lock table directly. An old recovery lock can outlive the recent task list.
func (s *Store) Maintenance(ctx context.Context) (MaintenanceFacts, error) {
	facts := MaintenanceFacts{map[string]MaintenanceLock{}, map[string]MemoryAssignment{}}
	if err := s.check(); err != nil {
		return facts, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT substr(r.name,4), r.job, coalesce(j.state,'unknown')
		FROM resources r LEFT JOIN jobs j ON r.job=j.id WHERE r.name LIKE 'vm:%'`)
	if err != nil {
		return facts, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var lock MaintenanceLock
		if err := rows.Scan(&id, &lock.Job, &lock.State); err != nil {
			return facts, err
		}
		facts.Locks[id] = lock
	}
	if err := rows.Err(); err != nil {
		return facts, err
	}
	// The balloon's measured size is volatile. Only a verified saved assignment
	// from this boot can identify a pending change to its target.
	mem, err := s.db.QueryContext(ctx, `SELECT json_extract(CAST(body AS TEXT),'$.plan.change.vmId'),
		json_extract(CAST(body AS TEXT),'$.updated'),json_extract(CAST(body AS TEXT),'$.plan.change.value')
		FROM jobs WHERE json_extract(CAST(body AS TEXT),'$.plan.change.kind')='memory.assign'
		AND json_extract(CAST(body AS TEXT),'$.savedVerified')=1 ORDER BY updated DESC,rowid DESC`)
	if err != nil {
		return facts, err
	}
	defer mem.Close()
	for mem.Next() {
		var id string
		var a MemoryAssignment
		if err := mem.Scan(&id, &a.Updated, &a.Value); err != nil {
			return facts, err
		}
		old, ok := facts.Memory[id]
		if ok {
			older, _ := time.Parse(time.RFC3339Nano, old.Updated)
			update, _ := time.Parse(time.RFC3339Nano, a.Updated)
			if !update.After(older) {
				continue
			}
		}
		facts.Memory[id] = a
	}
	return facts, mem.Err()
}
