// SPDX-License-Identifier: GPL-2.0-only
package journal

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"unraid-advanced-vm/internal/model"
)

const historyPageSize = 50

type HistoryPage struct {
	Jobs       []model.Job `json:"jobs"`
	NextBefore string      `json:"nextBefore,omitempty"`
}

// Membership includes guests in a dependency startup job's recorded execution order.
// Cast the stored JSON bytes to text for compatibility with existing version 1 journals.
const vmMembership = `(json_extract(CAST(body AS TEXT),'$.plan.change.vmId') = ? COLLATE NOCASE
	OR (json_extract(CAST(body AS TEXT),'$.plan.change.kind') IN ('startup.start','maintenance.run')
	AND instr(',' || lower(json_extract(CAST(body AS TEXT),'$.plan.before.order')) || ',', ',' || ? || ',') > 0))`

func (s *Store) Recent(ctx context.Context, vmID string) ([]model.Job, error) {
	page, err := s.taskPage(ctx, vmID, "", 0, false)
	return page.Jobs, err
}

func (s *Store) History(ctx context.Context, vmID, taskID string, before int64) (HistoryPage, error) {
	return s.taskPage(ctx, vmID, taskID, before, true)
}

func (s *Store) taskPage(ctx context.Context, vmID, taskID string, before int64, history bool) (HistoryPage, error) {
	page := HistoryPage{Jobs: []model.Job{}}
	if err := s.check(); err != nil {
		return page, err
	}
	query := "SELECT rowid, body FROM jobs WHERE 1=1"
	var args []any
	if taskID != "" {
		query += " AND id=?"
		args = append(args, taskID)
	}
	if before > 0 {
		query += " AND rowid < ?"
		args = append(args, before)
	}
	if vmID != "" {
		query += " AND " + vmMembership
		args = append(args, vmID, strings.ToLower(vmID))
	}
	// Insertion order stays fixed when jobs progress or newer jobs arrive.
	if history {
		query += " ORDER BY rowid DESC LIMIT ?"
		args = append(args, historyPageSize+1)
	} else {
		query += " ORDER BY (state IN ('partial','recovery_required')) DESC, updated DESC, rowid DESC LIMIT 500"
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	var last int64
	for rows.Next() {
		if history && len(page.Jobs) == historyPageSize {
			page.NextBefore = strconv.FormatInt(last, 10)
			break
		}
		var data []byte
		var job model.Job
		if err = rows.Scan(&last, &data); err != nil {
			return page, err
		}
		if err = json.Unmarshal(data, &job); err != nil {
			return page, err
		}
		page.Jobs = append(page.Jobs, job)
	}
	return page, rows.Err()
}
