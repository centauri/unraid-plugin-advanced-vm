// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"
)

type Inventory struct {
	Configured bool      `json:"configured"`
	Directory  string    `json:"directory"`
	VMID       string    `json:"vmId,omitempty"`
	ObservedAt time.Time `json:"observedAt"`
	Sets       []Summary `json:"sets"`
}

// ReadInventory never creates a repository, upgrades metadata, opens images or
// persists verification status. Set completion means its manifest was sealed;
// independent integrity and restore checks are separate operations.
func ReadInventory(ctx context.Context, path, id string) (Inventory, error) {
	out := Inventory{Configured: path != "", Directory: path, VMID: id, ObservedAt: time.Now().UTC(), Sets: []Summary{}}
	if id != "" && !vmID.MatchString(id) {
		return out, errors.New("invalid VM identity")
	}
	if path == "" {
		return out, nil
	}
	r, e := OpenRepository(path)
	if e != nil {
		return out, e
	}
	defer r.Close()
	out.Sets, e = r.List(ctx)
	if e != nil {
		return out, e
	}
	if id != "" {
		filtered := []Summary{}
		for _, s := range out.Sets {
			if strings.EqualFold(s.VMID, id) {
				filtered = append(filtered, s)
			}
		}
		out.Sets = filtered
	}
	return out, nil
}

// DescribeRetention reports policy membership only. Deletion still requires
// a newly verified replacement and the ownership checks in afterPublication.
func (i *Inventory) DescribeRetention(policy func(string) RetentionPolicy) {
	type group struct{ owner, vm, mode string }
	groups := map[group][]*Summary{}
	for n := range i.Sets {
		s := &i.Sets[n]
		s.Keep = 0
		p := policy(s.VMID)
		switch {
		case s.Status != "completed":
			s.Cleanup = "incomplete"
		case !s.RetentionManaged:
			s.Cleanup = "unmanaged"
		case s.hold != "":
			s.Cleanup = s.hold
		case p.Keep == 0:
			s.Cleanup = "disabled"
		case p.Owner == "":
			s.Cleanup = "unknown"
		case s.retentionOwner != p.Owner:
			s.Cleanup = "other_policy"
		case s.Created == nil:
			s.Cleanup = "unknown"
		default:
			s.Keep = p.Keep
			k := group{p.Owner, strings.ToLower(s.VMID), s.Mode}
			groups[k] = append(groups[k], s)
		}
	}
	for _, sets := range groups {
		sort.Slice(sets, func(a, b int) bool {
			if sets[a].Created.Equal(*sets[b].Created) {
				return sets[a].ID > sets[b].ID
			}
			return sets[a].Created.After(*sets[b].Created)
		})
		for n, s := range sets {
			if n < s.Keep {
				s.Cleanup = "kept"
			} else {
				s.Cleanup = "over_limit"
			}
		}
	}
}
