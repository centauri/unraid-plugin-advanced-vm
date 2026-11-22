// SPDX-License-Identifier: GPL-2.0-only
package model

import "time"

// Snapshot observations are metadata, never a promise of recoverability.
type SnapshotFile struct {
	Path           string   `json:"path"`
	Target         string   `json:"target,omitempty"`
	Role           string   `json:"role"`
	Format         string   `json:"format,omitempty"`
	Available      bool     `json:"available"`
	FileBytes      *int64   `json:"fileBytes,omitempty"`
	AllocatedBytes *int64   `json:"allocatedBytes,omitempty"`
	UsedByVM       []string `json:"usedByVM"`
}
type Snapshot struct {
	ID          string         `json:"id"`
	ManagedID   string         `json:"managedId,omitempty"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parent      string         `json:"parent,omitempty"`
	Source      string         `json:"source"`
	Identity    string         `json:"identity"`
	Created     *time.Time     `json:"created,omitempty"`
	State       string         `json:"state"`
	Capture     string         `json:"capture"`
	Recognized  bool           `json:"recognized"`
	Warnings    []string       `json:"warnings"`
	Files       []SnapshotFile `json:"files"`
}
type SnapshotInventory struct {
	VMMissing    bool       `json:"vmMissing,omitempty"`
	Writable     bool       `json:"writable"`
	ManagedNames []string   `json:"managedNames,omitempty"`
	OwnedName    string     `json:"ownedName,omitempty"`
	VMID         string     `json:"vmId"`
	VMRevision   string     `json:"vmRevision"`
	Revision     string     `json:"revision"`
	ObservedAt   time.Time  `json:"observedAt"`
	Complete     bool       `json:"complete"`
	Warnings     []string   `json:"warnings"`
	Entries      []Snapshot `json:"entries"`
}

// Keep one slot for creation before retention. Libvirt chain inspection accepts 63 backing layers.
const MaxSnapshotKeep = 62
