// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"encoding/json"
	"errors"
	"os"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

type chainDocument struct {
	Version int
	Points  virt.CheckpointChain
}

func loadChain(r *Repository, id string) (virt.CheckpointChain, string, error) {
	if e := r.check(); e != nil {
		return nil, "", e
	}
	var doc json.RawMessage
	raw, e := readDocument(r.root, checkpointFile(id), &doc)
	if os.IsNotExist(e) {
		return nil, "absent", nil
	}
	if e != nil {
		return nil, "", e
	}
	var header struct{ Version int }
	if e = json.Unmarshal(raw, &header); e != nil {
		return nil, "", e
	}
	var chain virt.CheckpointChain
	switch header.Version {
	case 1:
		var s virt.Checkpoint
		e = decodeDocument(raw, &s)
		chain = virt.CheckpointChain{s}
	case 2:
		var d chainDocument
		e = decodeDocument(raw, &d)
		chain = d.Points
	default:
		return nil, "", errors.New("unknown checkpoint ownership version")
	}
	if e != nil {
		return nil, "", e
	}
	if len(chain) == 0 {
		return nil, "", errors.New("empty checkpoint ownership record")
	}
	if e = chain.Validate(id); e != nil {
		return nil, "", e
	}
	for _, s := range chain {
		for _, d := range s.Disks {
			if d.OverlayID == "" {
				return nil, "", errors.New("unpinned snapshot overlay")
			}
		}
	}
	return chain, model.Revision(string(raw)), nil
}
func chainValue(chain virt.CheckpointChain) any {
	if len(chain) == 1 {
		return chain[0]
	} // preserve the existing single-point representation
	return chainDocument{2, chain}
}
func publishChain(r *Repository, id, expected string, chain virt.CheckpointChain) (string, error) {
	check := func() error {
		_, rev, e := loadChain(r, id)
		if e != nil {
			return e
		}
		if rev != expected {
			return errors.New("checkpoint ownership changed")
		}
		return nil
	}
	if e := check(); e != nil {
		return "", e
	}
	name := checkpointFile(id)
	if len(chain) == 0 {
		if e := r.root.Remove(name); e != nil {
			return "", e
		}
	} else {
		if e := chain.Validate(id); e != nil {
			return "", e
		}
		tmp := ".checkpoint-" + model.ID()
		if e := writeDocument(r.root, tmp, chainValue(chain)); e != nil {
			return "", e
		}
		defer r.root.Remove(tmp)
		if e := check(); e != nil {
			return "", e
		}
		if e := r.root.Rename(tmp, name); e != nil {
			return "", e
		}
	}
	if e := syncDirectory(r.root); e != nil {
		return "", e
	}
	_, rev, e := loadChain(r, id)
	return rev, e
}
