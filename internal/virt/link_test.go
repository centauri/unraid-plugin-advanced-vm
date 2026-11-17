// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/model"
)

type linkRunner struct {
	ids        []string
	xml        string
	commands   [][]string
	input      []byte
	failUpdate bool
}

func (r *linkRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.commands = append(r.commands, append([]string{name}, args...))
	if len(args) < 6 || args[3] != "--readonly" {
		return nil, errors.New("unguarded command")
	}
	switch args[4] {
	case "domid":
		if len(r.ids) == 0 {
			return nil, errors.New("unexpected identity read")
		}
		s := r.ids[0]
		r.ids = r.ids[1:]
		return []byte(s), nil
	case "domif-setlink":
		if args[len(args)-1] != "--print-xml" {
			return nil, errors.New("mutation instead of XML preview")
		}
		return []byte(r.xml), nil
	case "domif-getlink":
		return []byte("52:54:00:00:00:01 up"), nil
	}
	return nil, errors.New("unexpected command")
}
func (r *linkRunner) RunInput(_ context.Context, name string, input []byte, args ...string) ([]byte, error) {
	r.commands = append(r.commands, append([]string{name}, args...))
	r.input = append([]byte{}, input...)
	if r.failUpdate {
		return nil, errors.New("VM stopped before update")
	}
	return nil, nil
}
func TestLiveLinkNeverFallsBackToSavedConfiguration(t *testing.T) {
	change := model.Change{VMID: tuningID, Kind: "nic.link", Target: "52:54:00:00:00:01", Value: "down"}
	raw := `<interface type="bridge"><mac address="52:54:00:00:00:01"/><source bridge="br0"/><link state="down"/><custom:extra xmlns:custom="urn:keep" enabled="yes"/></interface>`
	for _, tc := range []struct {
		name            string
		ids             []string
		fail, submitted bool
	}{
		{"running", []string{"7", "7"}, false, true},
		{"stopped before", []string{"-"}, false, false},
		{"stopped during", []string{"7", "-"}, false, false},
		{"restarted", []string{"7", "8"}, false, false},
		{"stopped before update", []string{"7", "7"}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &linkRunner{ids: tc.ids, xml: raw, failUpdate: tc.fail}
			c := &Client{Runner: r}
			err := c.Apply(context.Background(), change, "live")
			if (err == nil) != (tc.name == "running") {
				t.Fatal(err)
			}
			if (len(r.input) > 0) != tc.submitted {
				t.Fatal("unexpected mutation", r.commands)
			}
			if tc.submitted {
				want := []string{"virsh", "--connect", "qemu:///system", "--quiet", "update-device", tuningID, "/dev/stdin", "--live"}
				if !reflect.DeepEqual(r.commands[len(r.commands)-1], want) || string(r.input) != raw {
					t.Fatal("scope or unrelated XML changed")
				}
			}
		})
	}
	for _, bad := range []string{strings.Replace(raw, "52:54:00:00:00:01", "52:54:00:00:00:02", 1), strings.Replace(raw, `state="down"`, `state="up"`, 1), raw + "<interface/>", "<!DOCTYPE interface>" + raw, "<domain/>", strings.Replace(raw, "<link", `<mac address="52:54:00:00:00:01"/><link`, 1)} {
		r := &linkRunner{ids: []string{"7", "7"}, xml: bad}
		if err := (&Client{Runner: r}).Apply(context.Background(), change, "live"); err == nil || len(r.input) > 0 {
			t.Fatal("invalid interface submitted")
		}
	}
}
func TestLiveLinkReadDoesNotReportSavedFallback(t *testing.T) {
	for _, ids := range [][]string{{"-"}, {"7", "-"}, {"7", "8"}, {"7", "7"}} {
		valid := len(ids) == 2 && ids[0] == ids[1]
		r := &linkRunner{ids: ids}
		out, err := (&Client{Runner: r}).ReadScope(context.Background(), model.Change{VMID: tuningID, Kind: "nic.link", Target: "52:54:00:00:00:01"}, "live")
		if (err == nil) != valid || valid && out.Value != "up" {
			t.Fatal(out, err)
		}
	}
}
func TestDeviceInputSizeBound(t *testing.T) {
	for _, input := range [][]byte{nil, make([]byte, 2<<20+1)} {
		if _, err := (ExecRunner{}).RunInput(context.Background(), "virsh", input); err == nil {
			t.Fatal("invalid input size accepted")
		}
	}
}
