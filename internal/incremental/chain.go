// SPDX-License-Identifier: GPL-2.0-only
package incremental

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"time"
)

var uuid = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

// Point is deliberately separate from the v1 full-backup catalogue. Its checksum
// includes all disks at the same boundary. A publisher must durably verify every
// artifact and reconstructed image before publishing a completion marker.
type Point struct {
	Version        int         `json:"version"`
	ID             string      `json:"id"`
	VMID           string      `json:"vmId"`
	Created        time.Time   `json:"created"`
	Consistency    string      `json:"consistency"`
	Parent         string      `json:"parent,omitempty"`
	ParentManifest string      `json:"parentManifest,omitempty"`
	Disks          []PointDisk `json:"disks"`
}
type PointDisk struct {
	Target      string         `json:"target"`
	Bytes       int64          `json:"bytes"`
	ImageSHA256 string         `json:"imageSHA256"`
	FullSHA256  string         `json:"fullSHA256,omitempty"`
	Delta       *DeltaArtifact `json:"delta,omitempty"`
}
type DeltaArtifact struct {
	Header Header `json:"header"`
	Seal   Seal   `json:"seal"`
}

func (p Point) Digest() (string, error) {
	if e := p.Validate(); e != nil {
		return "", e
	}
	b, e := json.Marshal(p)
	if e != nil {
		return "", e
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
func (p Point) Validate() error {
	if p.Version != 2 || !hexID.MatchString(p.ID) || !uuid.MatchString(p.VMID) || p.Created.IsZero() || (p.Consistency != "crash" && p.Consistency != "filesystem") || len(p.Disks) < 1 || len(p.Disks) > 32 {
		return errors.New("invalid incremental point")
	}
	if p.Parent == "" {
		if p.ParentManifest != "" {
			return errors.New("base cannot have a parent manifest")
		}
	} else if !hexID.MatchString(p.Parent) || p.Parent == p.ID || !hexHash.MatchString(p.ParentManifest) {
		return errors.New("invalid parent identity")
	}
	previous := ""
	total := int64(0)
	for _, d := range p.Disks {
		if !diskTarget.MatchString(d.Target) || d.Target <= previous || d.Bytes <= 0 || d.Bytes > 1<<50 || d.Bytes%512 != 0 || !hexHash.MatchString(d.ImageSHA256) {
			return errors.New("invalid or unordered disk inventory")
		}
		previous = d.Target
		total += d.Bytes
		if total > 1<<52 {
			return errors.New("point exceeds supported total capacity")
		}
		if p.Parent == "" {
			if d.Delta != nil || d.FullSHA256 != d.ImageSHA256 {
				return errors.New("base requires independently verified full RAW images")
			}
			continue
		}
		if d.Delta == nil || d.FullSHA256 != "" {
			return errors.New("incremental point requires every disk delta")
		}
		h := d.Delta.Header
		s := d.Delta.Seal
		if e := h.Validate(); e != nil {
			return e
		}
		if h.Boundary != p.ID || h.ParentSet != p.Parent || h.ParentManifest != p.ParentManifest || h.Target != d.Target || h.VirtualSize != d.Bytes {
			return errors.New("disk belongs to a different boundary or parent")
		}
		if !hexHash.MatchString(s.SHA256) || s.Bytes < 26 || s.Bytes > d.Bytes+d.Bytes/512*13+4108 || s.Records < 0 || s.Records > d.Bytes/512 || s.ZeroBytes < 0 || s.ZeroBytes > s.ChangedBytes || s.ChangedBytes > d.Bytes {
			return errors.New("invalid dependent artifact seal")
		}
	}
	return nil
}

// ValidateChain accepts a COMPLETE base-to-target chain only. Its returned set
// IDs are the transitive retention/copy dependencies, never deletion candidates.
// The chain is bounded; consolidation must create and verify a new full base.
func ValidateChain(points []Point) ([]string, error) {
	if len(points) == 0 || len(points) > 64 {
		return nil, errors.New("incomplete or excessive backup chain")
	}
	seen := map[string]bool{}
	ids := make([]string, 0, len(points))
	for i, p := range points {
		if e := p.Validate(); e != nil {
			return nil, e
		}
		if seen[p.ID] {
			return nil, errors.New("cyclic backup chain")
		}
		seen[p.ID] = true
		ids = append(ids, p.ID)
		if i == 0 {
			if p.Parent != "" {
				return nil, errors.New("full base is missing")
			}
			continue
		}
		parent := points[i-1]
		digest, e := parent.Digest()
		if e != nil {
			return nil, e
		}
		if p.Parent != parent.ID || p.ParentManifest != digest || p.VMID != parent.VMID || !p.Created.After(parent.Created) || len(p.Disks) != len(parent.Disks) {
			return nil, errors.New("backup ancestor is missing, changed or incompatible")
		}
		for n, d := range p.Disks {
			prev := parent.Disks[n]
			if d.Target != prev.Target || d.Bytes != prev.Bytes || d.Delta.Header.ParentDiskSHA256 != prev.ImageSHA256 {
				return nil, errors.New("disk mapping or parent image changed; create a new full base")
			}
		}
	}
	return ids, nil
}
