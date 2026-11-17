// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unraid-advanced-vm/internal/model"
)

type MoveState struct {
	Live, Saved, Mirror, LiveFormat, SavedFormat, Instance, SavedRevision string
	Ready                                                                 bool
}

func (c *Client) MoveState(ctx context.Context, id, target string) (MoveState, error) {
	var s MoveState
	v, e := c.VM(ctx, id)
	if e != nil {
		return s, e
	}
	saved, e := findDisk(v.Saved, target)
	if e != nil {
		return s, e
	}
	s.Saved = saved.Source
	s.SavedFormat = saved.Format
	s.SavedRevision = model.Revision(v.SavedXML)
	if v.Active == nil {
		if v.State != "shut off" {
			return s, errors.New("VM state is uncertain")
		}
		return s, nil
	}
	live, e := findDisk(*v.Active, target)
	if e != nil {
		return s, e
	}
	s.Live = live.Source
	s.LiveFormat = live.Format
	s.Instance, e = c.liveID(ctx, id)
	if e != nil {
		return s, e
	}
	var x struct {
		Disks []struct {
			Target struct {
				Dev string `xml:"dev,attr"`
			} `xml:"target"`
			Mirror *struct {
				Job    string `xml:"job,attr"`
				Ready  string `xml:"ready,attr"`
				Source struct {
					File string `xml:"file,attr"`
				} `xml:"source"`
			} `xml:"mirror"`
		} `xml:"devices>disk"`
	}
	if e = xml.Unmarshal([]byte(v.ActiveXML), &x); e != nil {
		return s, e
	}
	for _, d := range x.Disks {
		if d.Target.Dev == target && d.Mirror != nil {
			if d.Mirror.Job != "copy" || d.Mirror.Source.File == "" {
				return s, errors.New("unrecognized competing block job")
			}
			s.Mirror = d.Mirror.Source.File
			s.Ready = d.Mirror.Ready == "yes"
		}
	}
	return s, nil
}
func ImageIdentity(path string) (string, error) { return imageFileIdentity(path) }
func (c *Client) MoveSource(ctx context.Context, id, target string) (model.VM, model.Disk, string, error) {
	var empty model.Disk
	v, e := c.VM(ctx, id)
	if e != nil {
		return v, empty, "", e
	}
	if v.Active == nil || v.State != "running" {
		return v, empty, "", errors.New("live relocation requires a running persistent VM")
	}
	a, e := findDisk(*v.Active, target)
	if e != nil {
		return v, empty, "", e
	}
	s, e := findDisk(v.Saved, target)
	if e != nil || s.Source != a.Source || s.Bus != a.Bus || s.Format != a.Format || s.Backing || a.Backing || !a.ChainKnown || a.ReadOnly || s.ReadOnly || !a.Simple || !s.Simple || a.Capacity <= 0 || a.Capacity > 1<<50 || (a.Format != "raw" && a.Format != "qcow2") {
		return v, a, "", errors.New("select an independent writable disk with matching saved and active mappings")
	}
	identity, _, e := MoveSourceIdentity(a.Source)
	if e != nil {
		return v, a, "", e
	}
	if e = c.IdleDomainJob(ctx, id); e != nil {
		return v, a, "", e
	}
	jobs, e := c.Call(ctx, "--readonly", "blockjob", id, target, "--info", "--raw")
	if e != nil || len(strings.TrimSpace(string(jobs))) != 0 {
		return v, a, "", errors.New("another block job is active or its status is unknown")
	}
	if e = c.moveSnapshotCheck(ctx, id, v.Name); e != nil {
		return v, a, "", e
	}
	st, e := os.Stat(a.Source)
	if e != nil {
		return v, a, "", e
	}
	e = c.checkGraph(ctx, model.Change{Value: a.Source}, map[string]os.FileInfo{a.Source: st}, 0, func(ref imageReference) bool {
		return ref.Owner == id && ref.Target == target && ref.Path == a.Source && ref.Format == a.Format && len(ref.Layers) == 0
	})
	if e != nil {
		return v, a, "", e
	}
	if a.Format == "qcow2" {
		if e := checkMoveQCOW(a.Source, a.Capacity); e != nil {
			return v, a, "", e
		}
	}
	return v, a, identity, nil
}
func (c *Client) moveSnapshotCheck(ctx context.Context, id, name string) error {
	checkpoints, e := c.Call(ctx, "--readonly", "checkpoint-list", id, "--name")
	if e != nil || strings.TrimSpace(string(checkpoints)) != "" {
		return errors.New("incremental checkpoints or unknown checkpoint status prevent relocation")
	}
	names, e := c.Call(ctx, "--readonly", "snapshot-list", id, "--name")
	if e != nil || strings.TrimSpace(string(names)) != "" {
		return errors.New("libvirt snapshots or unknown snapshot status prevent relocation")
	}
	return c.RequireEmptyNativeCatalogue(name)
}
func (c *Client) RequireEmptyNativeCatalogue(name string) error {
	raw, e := readVMCatalogue(c.referenceEnvironment().catalogue, name)
	if e != nil {
		return e
	}
	rows, e := nativeSnapshotRows(raw)
	if e != nil || len(rows) > 0 {
		return errors.New("native snapshots or an unknown catalogue prevent changing the domain mapping")
	}
	return nil
}
func (c *Client) MovePivot(ctx context.Context, p model.Plan, guard func() error) error {
	if e := c.moveSnapshotCheck(ctx, p.Change.VMID, p.Before["vm"]); e != nil {
		return e
	}
	s, e := c.MoveState(ctx, p.Change.VMID, p.Change.Target)
	if e != nil {
		return e
	}
	if s.Instance != p.Before["instance"] || s.SavedRevision != p.Before["savedRevision"] || s.Live != p.Before["source"] || s.Mirror != p.Before["destination"] || !s.Ready {
		return errors.New("ready mirror or saved mapping changed before pivot")
	}
	if p.Before["format"] == "qcow2" {
		size, e := strconv.ParseInt(p.Before["bytes"], 10, 64)
		if e != nil {
			return e
		}
		if e = checkMoveQCOW(p.Before["source"], size); e != nil {
			return e
		}
	}
	if e = guard(); e != nil {
		return e
	}
	_, e = c.Call(ctx, "blockjob", p.Change.VMID, p.Change.Target, "--pivot")
	return e
}

var startAttribute = regexp.MustCompile(`[[:space:]]+([^[:space:]=/>]+)[[:space:]]*=[[:space:]]*("[^"]*"|'[^']*')`)

// Replace one unqualified attribute, preserving child nodes, namespace prefixes,
// other attributes and their original quoting, even when values contain XML syntax.
func replaceDiskAttribute(raw, key, value string) (string, error) {
	dec := xml.NewDecoder(strings.NewReader(raw))
	token, e := dec.Token()
	if e != nil {
		return "", e
	}
	n, ok := token.(xml.StartElement)
	if !ok || n.Name.Space != "" {
		return "", errors.New("unsupported disk element")
	}
	var escaped bytes.Buffer
	if e = xml.EscapeText(&escaped, []byte(value)); e != nil {
		return "", e
	}
	start, end := -1, -1
	for _, pos := range startAttribute.FindAllStringSubmatchIndex(raw[:dec.InputOffset()], -1) {
		if raw[pos[2]:pos[3]] == key {
			if start >= 0 {
				return "", errors.New("ambiguous disk attribute")
			}
			start, end = pos[4]+1, pos[5]-1
		}
	}
	if start < 0 {
		return "", errors.New("reviewed disk attribute missing")
	}
	return raw[:start] + escaped.String() + raw[end:], nil
}

// SaveMove updates only the reviewed disk in the still-current definition.
func (c *Client) SaveMove(ctx context.Context, p model.Plan) error {
	s, e := c.MoveState(ctx, p.Change.VMID, p.Change.Target)
	if e != nil {
		return e
	}
	if s.Live != p.Before["destination"] || s.LiveFormat != "raw" || s.Mirror != "" || s.Instance != p.Before["instance"] {
		return errors.New("live pivot is unverified")
	}
	if s.Saved == s.Live && s.SavedFormat == "raw" {
		return nil
	}
	if s.Saved != p.Before["source"] || s.SavedRevision != p.Before["savedRevision"] {
		return errors.New("saved disk changed outside the relocation")
	}
	v, e := c.VM(ctx, p.Change.VMID)
	if e != nil {
		return e
	}
	changed := 0
	raw, e := editElements(v.SavedXML, map[string]elementChange{"domain/devices/disk": func(d string, _ xml.StartElement) (string, error) {
		var k struct {
			Target struct {
				Dev string `xml:"dev,attr"`
			} `xml:"target"`
		}
		if e := xml.Unmarshal([]byte(d), &k); e != nil {
			return "", e
		}
		if k.Target.Dev != p.Change.Target {
			return d, nil
		}
		changed++
		return editElements(d, map[string]elementChange{"disk/source": func(s string, _ xml.StartElement) (string, error) {
			return replaceDiskAttribute(s, "file", p.Before["destination"])
		}, "disk/driver": func(s string, _ xml.StartElement) (string, error) {
			return replaceDiskAttribute(s, "type", "raw")
		}})
	}})
	if e != nil || changed != 1 {
		return errors.New("ambiguous persistent disk mapping")
	}
	return c.defineReviewed(ctx, v.UUID, p.Before["savedRevision"], raw, false)
}
func (c *Client) MoveInstance(ctx context.Context, id string) (string, error) {
	return c.liveID(ctx, id)
}
