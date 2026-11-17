// SPDX-License-Identifier: GPL-2.0-only
package server

import (
	"context"
	"time"

	"unraid-advanced-vm/internal/config"
	"unraid-advanced-vm/internal/storage"
)

// Inspect only saved paths. This does not initialize a pool, database or engine.
func (a *API) settingsStorage(ctx context.Context) map[string]any {
	s := a.Settings.Get()
	failures := map[string]string{}
	for key, path := range map[string]string{"stateDirectory": s.StateDirectory, "historyDirectory": s.HistoryDirectory, "backupDirectory": s.BackupDirectory, "restoreDirectory": s.RestoreDirectory, "transferDirectory": s.TransferDirectory, "templateDirectory": s.TemplateDirectory, "instanceDirectory": s.InstanceDirectory} {
		if path != "" {
			if _, e := storage.Open(path); e != nil {
				failures[key] = e.Error()
			}
		}
	}

	result := map[string]any{"revision": config.Revision(s), "failures": failures, "historyPools": storage.HistoryPools()}
	if s.StateDirectory != "" {
		message := ""
		if failures["stateDirectory"] != "" {
			message = "state_unavailable"
		} else {
			readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			blocked, err := a.stateHasUnresolved(readCtx, s.StateDirectory)
			if err != nil {
				message = "recovery_unavailable"
			} else if blocked {
				message = "recovery_pending"
			}
		}
		if message != "" {
			result["stateChangeBlocked"] = message
		}
	}
	return result
}
