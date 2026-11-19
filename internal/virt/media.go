// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"

	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"unraid-advanced-vm/internal/model"
)

const mediaReason = "An existing read-only file-backed SATA, IDE or SCSI CD-ROM drive is required"

var opticalTarget = regexp.MustCompile("^(sd|hd)[a-z]{1,2}$")

func opticalChange(ch model.Change) bool { return ch.Kind == "media.mount" || ch.Kind == "media.eject" }

type graphicsDevice struct {
	Type      string `xml:"type,attr"`
	Port      string `xml:"port,attr"`
	WebSocket string `xml:"websocket,attr"`
}
type consoleEndpoint struct {
	Protocol string `json:"protocol"`
	Port     int    `json:"port"`
}

func consoleFor(graphics []graphicsDevice) (consoleEndpoint, bool) {
	if len(graphics) != 1 {
		return consoleEndpoint{}, false
	}
	g := graphics[0]
	display, err := strconv.Atoi(g.Port)
	if err != nil || display < 1 || display > 65535 {
		return consoleEndpoint{}, false
	}
	switch g.Type {
	case "vnc":
		port, err := strconv.Atoi(g.WebSocket)
		if err != nil || port < 1 || port > 65535 {
			return consoleEndpoint{}, false
		}
		return consoleEndpoint{g.Type, port}, true
	case "spice":
		return consoleEndpoint{g.Type, display}, true
	}
	return consoleEndpoint{}, false
}
func (c *Client) Console(ctx context.Context, id string) (consoleEndpoint, error) {
	d, _, err := c.deviceDefinition(ctx, id, "live")
	if err != nil {
		return consoleEndpoint{}, err
	}
	if d.ConsolePort > 0 {
		return consoleEndpoint{d.ConsoleProtocol, d.ConsolePort}, nil
	}
	return consoleEndpoint{}, errors.New("no native graphical console is available")
}

func medium(d model.Definition, target string) (model.OpticalDrive, error) {
	var found *model.OpticalDrive
	for i, drive := range d.Optical {
		if drive.Target == target {
			if found != nil || !drive.Supported {
				return model.OpticalDrive{}, errors.New(mediaReason)
			}
			found = &d.Optical[i]
		}
	}
	if found == nil {
		return model.OpticalDrive{}, errors.New(mediaReason)
	}
	return *found, nil
}
func mediaValue(d model.Definition, ch model.Change) (model.ScopeValue, error) {
	drive, err := medium(d, ch.Target)
	if err != nil {
		return model.ScopeValue{}, err
	}
	return model.ScopeValue{Value: drive.Source, Extra: drive.Identity}, nil
}

type isoStamp struct{ Identity, CTime string }

func mediaIdentity(path string) (isoStamp, error) {
	if !strings.EqualFold(filepath.Ext(path), ".iso") {
		return isoStamp{}, errors.New("select an ISO image on a direct pool path")
	}
	mountID, err := mediaFileIdentity(path)
	if err != nil {
		return isoStamp{}, err
	}
	// Refuse special files if a path is replaced between validation and open.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return isoStamp{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return isoStamp{}, errors.New("ISO image is unavailable")
	}
	volume, err := isoDescriptor(f)
	if err != nil {
		return isoStamp{}, err
	}
	now, err := os.Lstat(path)
	if err != nil || !os.SameFile(st, now) || st.Size() != now.Size() || st.ModTime() != now.ModTime() || backupCTime(st.Sys().(*syscall.Stat_t)) != backupCTime(now.Sys().(*syscall.Stat_t)) {
		return isoStamp{}, errors.New("ISO image changed during inspection")
	}
	after, err := mediaFileIdentity(path)
	if err != nil || after != mountID {
		return isoStamp{}, errors.New("ISO file or mount changed during inspection")
	}
	// QEMU can relabel a read-only image during insertion, changing ctime.
	return isoStamp{model.Revision(mountID, fmt.Sprint(st.Size()), fmt.Sprint(st.ModTime().UnixNano()), volume), backupCTime(st.Sys().(*syscall.Stat_t))}, nil
}
func isoDescriptor(f *os.File) (string, error) {
	// ISO 9660 permits a boot descriptor before the primary volume descriptor.
	var buf [2048]byte
	for sector := 16; sector < 80; sector++ {
		if _, err := f.ReadAt(buf[:], int64(sector)*2048); err != nil {
			break
		}
		if string(buf[1:6]) != "CD001" || buf[6] != 1 || buf[0] == 255 {
			break
		}
		if buf[0] == 1 {
			return string(buf[:]), nil
		}
	}
	return "", errors.New("ISO 9660 primary volume descriptor not found")
}
func (c *Client) checkMedium(ctx context.Context, p model.Plan, scope string, beforeApply bool) (model.ScopeValue, error) {
	ch := p.Change
	if !opticalChange(ch) || !opticalTarget.MatchString(ch.Target) || (scope != "config" && scope != "live") {
		return model.ScopeValue{}, errors.New("invalid optical media request")
	}
	if scope == "live" {
		instance, err := c.liveID(ctx, ch.VMID)
		if err != nil || instance != p.Before["liveInstance"] {
			return model.ScopeValue{}, errors.New("reviewed running instance changed")
		}
	}
	if ch.Kind == "media.mount" {
		identity, err := mediaIdentity(ch.Value)
		if err != nil {
			return model.ScopeValue{}, err
		}
		requireCTime := beforeApply && !(p.Change.Mode == "both" && scope == "config")
		if identity.Identity != p.Before["mediaIdentity"] || (requireCTime && identity.CTime != p.Before["mediaCTime"]) {
			return model.ScopeValue{}, errors.New("reviewed ISO image changed or is unavailable")
		}
	} else if ch.Value != "" {
		return model.ScopeValue{}, errors.New("unexpected eject source")
	}
	return c.ReadScope(ctx, ch, scope)
}
func (c *Client) applyMedium(ctx context.Context, p model.Plan, scope string) error {
	got, err := c.checkMedium(ctx, p, scope, true)
	if err != nil {
		return err
	}
	before, ok := p.BeforeScopes[scope]
	if !ok || got != before {
		return errors.New("CD-ROM drive changed after review")
	}
	if got.Value == p.Change.Value {
		return nil
	}
	args := []string{"change-media", p.Change.VMID, p.Change.Target}
	if p.Change.Kind == "media.eject" {
		args = append(args, "--eject")
	} else {
		action := "--update"
		if got.Value == "" {
			action = "--insert"
		}
		args = append(args, "--source", p.Change.Value, action)
	}
	_, err = c.Call(ctx, append(args, "--"+scope)...)
	return err
}
