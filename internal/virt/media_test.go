// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"unraid-advanced-vm/internal/model"
)

const opticalXML = `<disk type="file" device="cdrom"><driver name="qemu" type="raw"/><source file="/mnt/pool/old.iso"/><target dev="sda" bus="sata"/><readonly/><address type="drive" unit="0"/></disk>`

type mediaFixture struct {
	active, saved, instance string
	submitted               []string
	refuse                  bool
}

func (f *mediaFixture) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	if name != "virsh" || len(args) < 4 {
		return nil, errors.New("unexpected command")
	}
	a := args[3:]
	if a[0] == "--readonly" {
		a = a[1:]
	}
	switch a[0] {
	case "domid":
		return []byte(f.instance), nil
	case "domstate":
		return []byte("running"), nil
	case "dumpxml":
		xml := f.active
		if slices.Contains(a, "--inactive") {
			xml = f.saved
		}
		return []byte(netDomain(tuningID, "pc", xml)), nil
	case "change-media":
		f.submitted = append([]string(nil), a...)
		if f.refuse {
			return nil, errors.New("guest has locked tray")
		}
		if !slices.Contains(a, "--eject") {
			return nil, errors.New("unexpected update")
		}
		selected := &f.active
		if slices.Contains(a, "--config") {
			selected = &f.saved
		}
		*selected = strings.ReplaceAll(*selected, `<source file="/mnt/pool/old.iso"/>`, "")
		return nil, nil
	}
	return nil, errors.New("unexpected command")
}
func TestOpticalEjectExplicitScopeVerified(t *testing.T) {
	for _, scope := range []string{"live", "config"} {
		f := &mediaFixture{active: opticalXML, saved: opticalXML, instance: "27"}
		c := &Client{Runner: f}
		ctx := context.Background()
		p, err := c.Preview(ctx, model.Change{Kind: "media.eject", VMID: tuningID, Target: "sda", Mode: "both"})
		if err != nil {
			t.Fatal(err)
		}
		if err = c.ApplyPlan(ctx, p, scope); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(f.submitted, []string{"change-media", tuningID, "sda", "--eject", "--" + scope}) {
			t.Fatal(f.submitted)
		}
		ok, err := c.VerifyPlan(ctx, p, scope)
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		other := "config"
		if scope == "config" {
			other = "live"
		}
		if ok, err = c.VerifyPlan(ctx, p, other); err != nil || ok {
			t.Fatal("other scope changed", err)
		}
	}
}
func TestOpticalRefusalDriftAndUnsupported(t *testing.T) {
	ctx := context.Background()
	for _, item := range []string{"refusal", "VM restarted", "drive replaced", "not optical", "writable", "remote source", "ambiguous", "different controllers"} {
		t.Run(item, func(t *testing.T) {
			f := &mediaFixture{active: opticalXML, saved: opticalXML, instance: "28"}
			c := &Client{Runner: f}
			ch := model.Change{Kind: "media.eject", VMID: tuningID, Target: "sda", Mode: "both"}
			switch item {
			case "not optical":
				f.active = strings.Replace(opticalXML, "cdrom", "disk", 1)
			case "writable":
				f.active = strings.Replace(opticalXML, "<readonly/>", "", 1)
			case "remote source":
				f.active = strings.Replace(opticalXML, "<source file=", `<source protocol="http" file=`, 1)
			case "ambiguous":
				f.active += opticalXML
			case "different controllers":
				f.saved = strings.Replace(opticalXML, `unit="0"`, `unit="1"`, 1)
			}
			p, err := c.Preview(ctx, ch)
			switch item {
			case "VM restarted", "drive replaced", "refusal":
				if err != nil {
					t.Fatal(err)
				}
				if item == "VM restarted" {
					f.instance = "29"
				}
				if item == "drive replaced" {
					f.active = strings.Replace(opticalXML, "old.iso", "other.iso", 1)
				}
				f.refuse = item == "refusal"
				if err = c.ApplyPlan(ctx, p, "live"); err == nil {
					t.Fatal("unexpected success")
				}
				if f.refuse != (f.submitted != nil) {
					t.Fatal(f.submitted)
				}
				if ok, _ := c.VerifyPlan(ctx, p, "live"); ok {
					t.Fatal("unverified eject accepted")
				}
			default:
				if err == nil {
					t.Fatal("unsupported drive accepted")
				}
			}
		})
	}
}
func TestConsoleRequiresLiveGraphicsAndProxyPort(t *testing.T) {
	f := &mediaFixture{active: `<graphics type="vnc" port="5901" websocket="5701" passwd="secret"/>`, instance: "7"}
	c := &Client{Runner: f}
	ctx := context.Background()
	ep, err := c.Console(ctx, tuningID)
	if err != nil || ep.Protocol != "vnc" || ep.Port != 5701 {
		t.Fatal(ep, err)
	}
	f.active = `<graphics type="spice" port="6100"/>`
	ep, err = c.Console(ctx, tuningID)
	if err != nil || ep.Protocol != "spice" || ep.Port != 6100 {
		t.Fatal(ep, err)
	}
	for _, raw := range []string{f.active + f.active, `<graphics type="vnc" port="5901"/>`, `<graphics type="spice" port="70000"/>`, ""} {
		f.active = raw
		if _, err := c.Console(ctx, tuningID); err == nil {
			t.Fatal(raw)
		}
	}
	f.instance = "-"
	f.active = `<graphics type="spice" port="6100"/>`
	if _, err := c.Console(ctx, tuningID); err == nil {
		t.Fatal("stopped guest got a console")
	}
}
func TestISO9660VolumeDescriptor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "with spaces.iso")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = isoDescriptor(f); err == nil {
		t.Fatal("empty file accepted")
	}
	if err = f.Truncate(19 * 2048); err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteAt([]byte("\x00CD001\x01"), 16*2048); err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteAt([]byte("\x01CD001\x01"), 17*2048); err != nil {
		t.Fatal(err)
	}
	if _, err = isoDescriptor(f); err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteAt([]byte("\xffCD001\x01"), 16*2048); err != nil {
		t.Fatal(err)
	}
	if _, err = isoDescriptor(f); err == nil {
		t.Fatal("terminator before PVD accepted")
	}
}
