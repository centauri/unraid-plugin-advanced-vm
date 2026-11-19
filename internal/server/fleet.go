// SPDX-License-Identifier: GPL-2.0-only
package server

import (
	"context"
	"net/http"
	"sync"
	"time"
	"unraid-advanced-vm/internal/fleet"
	"unraid-advanced-vm/internal/host"
)

type hostRow struct {
	Label     string          `json:"label"`
	Endpoint  string          `json:"endpoint,omitempty"`
	Status    string          `json:"status"`
	Inventory *fleet.Snapshot `json:"inventory,omitempty"`
}

// Remote I/O runs outside the API mutex. A disconnected peer cannot stall
// task admission, settings or remote task execution.
func (a *API) hostOverview(w http.ResponseWriter, r *http.Request) {
	s := a.Settings.Get()
	if !s.Enabled {
		respond(w, 409, map[string]string{"error": "Service is disabled"})
		return
	}
	select {
	case a.overviewSlot <- struct{}{}:
		defer func() { <-a.overviewSlot }()
	default:
		respond(w, 429, map[string]string{"error": "A host refresh is already in progress"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	rows := make([]hostRow, len(s.Hosts)+1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		rows[0] = hostRow{Label: "Local host", Status: "unavailable"}
		local, e := fleet.Collect(ctx, a.Virt, host.ID(), a.OSVersion, BuildVersion)
		if e == nil {
			rows[0].Status = "online"
			rows[0].Inventory = &local
		}
	}()
	if len(s.Hosts) > 0 {
		signer, _ := fleet.Signer(s.StateDirectory, false)
		for i, p := range s.Hosts {
			wg.Add(1)
			go func() {
				defer wg.Done()
				snap, status := fleet.Fetch(ctx, p, signer)
				row := hostRow{Label: p.Label, Endpoint: p.Endpoint(), Status: status}
				if status == "online" {
					row.Inventory = &snap
				}
				rows[i+1] = row
			}()
		}
	}
	wg.Wait()
	seen := map[string]bool{}
	for i, row := range rows {
		if row.Inventory == nil {
			continue
		}
		id := row.Inventory.HostID
		if seen[id] {
			rows[i].Status = "duplicate_host"
			rows[i].Inventory = nil
		}
		seen[id] = true
	}
	respond(w, 200, rows)
}
