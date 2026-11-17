// SPDX-License-Identifier: GPL-2.0-only
package server

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

// Only the array-started lifecycle hook creates the RAM marker. Installing
// the package or restarting the daemon while the array runs cannot start VMs.
func (a *API) arrayStartup(ctx context.Context, epoch string) (any, error) {
	s := a.Settings.Get()
	if !s.Enabled || !s.AllowChanges || len(s.StartupRules.Roots(true)) == 0 {
		return map[string]bool{"scheduled": false}, nil
	}
	if !a.Compatible || a.draining || !virt.ValidUUID(epoch) {
		return nil, errors.New("invalid array startup event")
	}
	raw, e := os.ReadFile("/run/unraid-advanced-vm/array-epoch")
	if e != nil || strings.TrimSpace(string(raw)) != epoch {
		return nil, errors.New("startup marker does not match this array cycle")
	}
	if e = a.ensure(); e != nil {
		return nil, e
	}
	key := model.Revision("array-start-v1", epoch)
	if j, e := a.engine.Store.ByKey(key); e == nil {
		return j, nil
	} else if e != sql.ErrNoRows {
		return nil, e
	}
	roots := s.StartupRules.Roots(true)
	p, e := a.engine.Preview(ctx, model.Change{Kind: "startup.start", Mode: "array-start", VMID: roots[0]})
	if e != nil {
		return nil, e
	}
	return a.engine.Submit(ctx, p.ID, key)
}
