// SPDX-License-Identifier: GPL-2.0-only
package server

import (
	"context"
	"net/http"
	"time"
	"unraid-advanced-vm/internal/backupcopy"
	"unraid-advanced-vm/internal/protection"
	"unraid-advanced-vm/internal/virt"
)

func (a *API) externalBackups(w http.ResponseWriter, r *http.Request) {
	select {
	case a.readSlots <- struct{}{}:
		defer func() { <-a.readSlots }()
	default:
		respond(w, 429, map[string]string{"error": "Another backup read is in progress."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	settings := a.Settings.Get()
	if r.URL.Query().Get("resource") == "backup-targets" {
		out := []map[string]any{}
		for _, t := range settings.BackupTargets {
			row := map[string]any{"id": t.ID, "revision": backupcopy.Revision(t), "credentialsConfigured": false}
			if t.Kind == "s3" {
				_, e := backupcopy.ReadCredentials(settings.StateDirectory, t)
				row["credentialsConfigured"] = e == nil
			} else {
				s, e := backupcopy.OpenNAS(t)
				if e != nil {
					row["blocked"] = e.Error()
				} else {
					s.Close()
				}
			}
			out = append(out, row)
		}
		respond(w, 200, out)
		return
	}
	q := r.URL.Query()
	id, vm, after := q.Get("targetId"), q.Get("vmId"), q.Get("after")
	if !backupcopy.ID.MatchString(id) || after != "" && !backupcopy.ID.MatchString(after) || vm != "" && !virt.ValidUUID(vm) {
		respond(w, 400, map[string]string{"error": "Invalid external backup selection."})
		return
	}
	c := protection.Coordinator{CopyTargets: func() []backupcopy.Target { return settings.BackupTargets }, StateDirectory: func() string { return settings.StateDirectory }}
	value, e := c.ExternalInventory(ctx, id, vm, after)
	if e != nil {
		respond(w, 409, map[string]string{"error": e.Error()})
		return
	}
	respond(w, 200, value)
}
