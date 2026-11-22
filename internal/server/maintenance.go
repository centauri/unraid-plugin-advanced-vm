// SPDX-License-Identifier: GPL-2.0-only
package server

import (
	"context"
	"time"
	"unraid-advanced-vm/internal/journal"
)

func (a *API) maintenance(ctx context.Context) (any, error) {
	s := a.Settings.Get()
	rules := s.StartupRules
	order, err := rules.Order(rules.Roots(false))
	if err != nil {
		return nil, err
	}
	var holds journal.MaintenanceFacts
	var blocked string
	switch {
	case !a.Compatible:
		blocked = "This host is unsupported."
	case !s.Enabled:
		blocked = "Enable the service in General settings."
	case s.StateDirectory == "":
		blocked = "Select an operation state directory in Storage settings."
	default:
		if err := a.ensure(); err != nil {
			return nil, err
		}
		read, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		holds, err = a.engine.Store.Maintenance(read)
		if err != nil {
			return nil, err
		}
		if !s.AllowChanges {
			blocked = "Enable experimental VM changes in Settings."
		}
	}
	return map[string]any{"rules": rules, "order": order, "locks": holds.Locks, "memory": holds.Memory, "blocked": blocked}, nil
}
