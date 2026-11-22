// SPDX-License-Identifier: GPL-2.0-only
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"
	"unraid-advanced-vm/internal/backupcopy"
	"unraid-advanced-vm/internal/config"
	"unraid-advanced-vm/internal/fleet"
	"unraid-advanced-vm/internal/host"
	"unraid-advanced-vm/internal/journal"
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
	deadline := 25 * time.Second
	if r.URL.Query().Get("resource") == "cloud-retention" {
		deadline = 170 * time.Second
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(deadline + 5*time.Second))
	}
	ctx, cancel := context.WithTimeout(r.Context(), deadline)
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
	if q.Get("resource") == "cloud-retention" {
		var proposed *int
		if q.Has("keep") {
			k, e := strconv.Atoi(q.Get("keep"))
			if e != nil || k < 0 || k > 100 {
				respond(w, 400, map[string]string{"error": "Invalid retention limit."})
				return
			}
			proposed = &k
		}
		c.MoveHost = host.ID()
		c.BackupDirectory = func() string { return settings.BackupDirectory }
		c.CheckIdle = func(ctx context.Context, _ string) error {
			busy, e := journal.UnresolvedInDirectory(ctx, settings.StateDirectory)
			if busy {
				return errors.New("An operation requires attention.")
			}
			return e
		}
		report, e := c.CloudRetention(ctx, id, vm, proposed)
		if e != nil {
			respond(w, 409, map[string]string{"error": e.Error()})
			return
		}
		respond(w, 200, report)
		return
	}
	var value *protection.ExternalInventory
	var e error
	if q.Has("setId") {
		if !backupcopy.ID.MatchString(q.Get("setId")) || after != "" || vm == "" {
			respond(w, 400, map[string]string{"error": "Invalid external backup selection."})
			return
		}
		value, e = c.ExternalSet(ctx, id, vm, q.Get("setId"), q.Get("resource") == "external-chains")
	} else if q.Get("resource") == "external-chains" {
		value, e = c.ExternalChains(ctx, id, vm, after)
	} else {
		value, e = c.ExternalInventory(ctx, id, vm, after)
	}
	if e != nil {
		respond(w, 409, map[string]string{"error": e.Error()})
		return
	}
	respond(w, 200, value)
}

func (a *API) testBackupTarget(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind     string `json:"kind"`
		Target   string `json:"target"`
		Revision string `json:"revision"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		respond(w, 400, map[string]string{"error": "Invalid destination test."})
		return
	}
	s := a.Settings.Get()
	if config.Revision(s) != req.Revision {
		respond(w, 409, map[string]string{"error": "Destination settings changed. Reload before testing."})
		return
	}
	select {
	case a.readSlots <- struct{}{}:
		defer func() { <-a.readSlots }()
	default:
		respond(w, 429, map[string]string{"error": "Another backup read is in progress."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	c := protection.Coordinator{CopyTargets: func() []backupcopy.Target { return s.BackupTargets }, MovePeers: func() []fleet.Peer { return s.Hosts }, MoveHost: host.ID(), StateDirectory: func() string { return s.StateDirectory }}
	if err := c.TestCopyDestination(ctx, req.Kind, req.Target); err != nil {
		respond(w, 409, map[string]string{"error": err.Error()})
		return
	}
	if config.Revision(a.Settings.Get()) != req.Revision {
		respond(w, 409, map[string]string{"error": "Destination settings changed. Reload before testing."})
		return
	}
	respond(w, 200, map[string]bool{"verified": true})
}
