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
 json_extract(CAST(body AS TEXT),'$.copyVerifiedAt') AS verified,
 coalesce(json_extract(CAST(body AS TEXT),'$.copyVerifiedAt'), json_extract(CAST(body AS TEXT),'$.updated')) AS stamp
 FROM jobs WHERE state='succeeded' OR json_type(CAST(body AS TEXT),'$.copyVerifiedAt')='text'
), ranked AS (
 SELECT id, row_number() OVER (PARTITION BY vm,CASE WHEN kind IN ('backup.copy','backup.copy-chain') THEN 'copy' ELSE 'restore' END ORDER BY coalesce(unixepoch(substr(verified,1,19)), updated) DESC,
 substr(rtrim(substr(stamp,21),'Z') || '000000000',1,9) DESC,seq DESC) AS position
 FROM observed WHERE vm IS NOT NULL AND vm<>'' AND
 ((kind='backup.copy' AND mode IN ('external','remote') AND (code='BACKUP_COPIED' OR verified IS NOT NULL))
 OR (kind='backup.copy-chain' AND mode='external' AND code='EXTERNAL_CHAIN_VERIFIED')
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
		if job.Plan.Change.Kind == "backup.copy" || job.Plan.Change.Kind == "backup.copy-chain" {
			if job.CopyVerifiedAt != nil {
				proof.At = *job.CopyVerifiedAt
			}
			entry.Copy = proof
		} else {
			proof.SetID = job.Plan.Before["sourceSet"]
			entry.Restore = proof
		}
		out[vm] = entry
	}
	return out, rows.Err()
}
