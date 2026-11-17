// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/json"
	"errors"

	"io"
	"os"
	"reflect"
	"strings"

	"unraid-advanced-vm/internal/model"

	"unraid-advanced-vm/internal/virt"
)

func checkpointAction(kind string) bool { return kind == "snapshot.create" || kind == "snapshot.prune" }
func checkpointFile(id string) string   { return "checkpoint-" + strings.ToLower(id) + ".json" }
func pendingFile(id string) string      { return "checkpoint-" + strings.ToLower(id) + "-intent.json" }

func requireAbsent(root *os.Root, name string) error {
	if _, e := root.Lstat(name); !os.IsNotExist(e) {
		return errors.New("an existing or inaccessible checkpoint record requires inspection")
	}
	return nil
}
func recorded(r *Repository, name string, want virt.Checkpoint) error {
	var actual virt.Checkpoint
	if e := r.check(); e != nil {
		return e
	}
	if _, e := readDocument(r.root, name, &actual); e != nil {
		return e
	}
	if !reflect.DeepEqual(actual, want) {
		return errors.New("checkpoint ownership record changed")
	}
	return nil
}
func removeRecord(r *Repository, name string, want virt.Checkpoint) error {
	if e := recorded(r, name, want); e != nil {
		return e
	}
	if e := r.root.Remove(name); e != nil {
		return e
	}
	return syncDirectory(r.root)
}

func requireAbsentAbsolute(path string) error {
	if _, e := os.Lstat(path); !os.IsNotExist(e) {
		return errors.New("overlay path already exists or is inaccessible")
	}
	return nil
}
func plannedCheckpoint(p model.Plan) (virt.Checkpoint, error) {
	var s virt.Checkpoint
	if e := json.Unmarshal([]byte(p.Before["checkpoint"]), &s); e != nil {
		return s, e
	}
	if s.UUID != p.Change.VMID || s.Name != p.Change.Target {
		return s, errors.New("checkpoint plan identity changed")
	}
	return s, s.Validate()
}

func (c *Coordinator) inspectLegacyCheckpoint(ctx context.Context, j model.Job) (map[string]any, error) {
	s, e := plannedCheckpoint(j.Plan)
	if e != nil {
		return nil, e
	}
	r, ident, _, e := c.destination(j.Plan.Before["stateDirectory"])
	if e != nil {
		return nil, e
	}
	defer r.Close()
	if ident != j.Plan.Before["stateIdentity"] {
		return nil, errors.New("state storage identity changed")
	}
	outcome := map[string]string{}
	rev, present, err := c.Virt.CatalogueState(s)
	outcome["catalogue"] = "absent"
	if err != nil {
		outcome["catalogue"] = "conflict"
	} else if present {
		outcome["catalogue"] = "registered"
	}
	allBase, allOverlay := true, true
	for _, d := range s.Disks {
		base := c.Virt.CheckDiskMap(ctx, s, d, false) == nil
		overlay := c.Virt.CheckDiskMap(ctx, s, d, true) == nil
		outcome[d.Target] = "mixed_or_unknown"
		if base {
			outcome[d.Target] = "original_base"
		} else if overlay {
			outcome[d.Target] = "reviewed_overlay"
		}
		gone := requireAbsentAbsolute(d.Overlay) == nil
		allBase = allBase && base && gone
		allOverlay = allOverlay && overlay && !gone
	}
	var ready virt.Checkpoint
	_, readErr := readDocument(r.root, checkpointFile(s.UUID), &ready)
	managed := readErr == nil && ready.Validate() == nil && ready.ID == s.ID && ready.UUID == s.UUID && ready.Name == s.Name
	if managed {
		for _, d := range ready.Disks {
			if d.OverlayID == "" || c.Virt.CheckDiskMap(ctx, ready, d, true) != nil {
				managed = false
				break
			}
		}
	}
	pending := requireAbsent(r.root, pendingFile(s.UUID)) != nil
	outcome["ownership"] = "absent"
	if !os.IsNotExist(readErr) {
		outcome["ownership"] = "present_or_unreadable"
	}
	if managed {
		outcome["ownership"] = "registered"
	}
	if pending {
		outcome["intent"] = "unresolved"
	}
	resolved := err == nil && !pending && ((allBase && !present && os.IsNotExist(readErr)) || (allOverlay && present && managed))
	raw, _ := json.Marshal(outcome)
	return map[string]any{"outcomes": outcome, "revision": model.Revision(string(raw), rev, j.Plan.Revision), "canResolve": resolved}, nil
}

// Display only records whose native entry still matches the plugin ownership record.
// The mutation preview separately proves both actual disk maps and exclusivity.
func ManagedCheckpoints(path, id string, c *virt.Client) ([]string, error) {
	if !vmID.MatchString(id) || path == "" {
		return nil, nil
	}
	r, e := OpenRepository(path)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	if e = requireAbsent(r.root, pendingFile(id)); e != nil {
		return nil, e
	}
	chain, _, e := loadChain(r, id)
	if e != nil || len(chain) == 0 {
		return nil, e
	}
	if _, e = c.ChainCatalogue(chain[0].VM, chain, ""); e != nil {
		return nil, e
	}
	names := make([]string, len(chain))
	for i, s := range chain {
		names[i] = s.Name
	}
	return names, nil
}

// Moving the state directory would strand the ownership record needed to retire a layer.
func HasCheckpointRecords(ctx context.Context, path string) (bool, error) {
	r, e := OpenRepository(path)
	if e != nil {
		return false, e
	}
	defer r.Close()
	dir, e := r.root.Open(".")
	if e != nil {
		return false, e
	}
	defer dir.Close()
	for {
		if e := ctx.Err(); e != nil {
			return false, e
		}
		names, e := dir.Readdirnames(64)
		for _, name := range names {
			if strings.HasPrefix(name, "checkpoint-") && strings.HasSuffix(name, ".json") {
				return true, nil
			}
		}
		if e == io.EOF {
			return false, r.check()
		}
		if e != nil {
			return false, e
		}
	}
}
