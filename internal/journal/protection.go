// SPDX-License-Identifier: GPL-2.0-only
package journal

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
)

// Version-one journals already contain the source VM, terminal code and finish
// time. Keep one proof per source VM and operation even after normal task expiry.
const latestProtectionJobs = `WITH observed AS (
 SELECT id,rowid AS seq,updated,
 lower(json_extract(CAST(body AS TEXT),'$.plan.change.vmId')) AS vm,
 json_extract(CAST(body AS TEXT),'$.plan.change.kind') AS kind,
 json_extract(CAST(body AS TEXT),'$.plan.change.mode') AS mode,
 json_extract(CAST(body AS TEXT),'$.code') AS code,
 json_extract(CAST(body AS TEXT),'$.updated') AS stamp
 FROM jobs WHERE state='succeeded'
), ranked AS (
 SELECT id, row_number() OVER (PARTITION BY vm,CASE WHEN kind='backup.copy' THEN 'copy' ELSE 'restore' END ORDER BY updated DESC,
 substr(rtrim(substr(stamp,21),'Z') || '000000000',1,9) DESC,seq DESC) AS position
 FROM observed WHERE vm IS NOT NULL AND vm<>'' AND
 ((kind='backup.copy' AND mode IN ('external','remote') AND code='BACKUP_COPIED')
 OR (kind='restore.boot-test' AND mode='isolated-validation' AND code='RESTORE_BOOT_TESTED') OR (kind='restore.external-test' AND mode='external' AND code='RESTORE_BOOT_TESTED'))
) SELECT id FROM ranked WHERE position=1`

type Proof struct {
	JobID string    `json:"jobId"`
	SetID string    `json:"setId"`
	At    time.Time `json:"at"`
}
type ProtectionEvidence struct {
	Copy    *Proof `json:"copy,omitempty"`
	Restore *Proof `json:"restore,omitempty"`
}

func (s *Store) ProtectionEvidence(ctx context.Context) (map[string]ProtectionEvidence, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT body FROM jobs WHERE id IN ("+latestProtectionJobs+")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ProtectionEvidence{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var job model.Job
		if err := json.Unmarshal(raw, &job); err != nil {
			return nil, err
		}
		vm := strings.ToLower(job.Plan.Change.VMID)
		entry := out[vm]
		proof := &Proof{JobID: job.ID, At: job.Updated, SetID: job.Plan.Change.Target}
		if job.Plan.Change.Kind == "backup.copy" {
			entry.Copy = proof
		} else {
			proof.SetID = job.Plan.Before["sourceSet"]
			entry.Restore = proof
		}
		out[vm] = entry
	}
	return out, rows.Err()
}
