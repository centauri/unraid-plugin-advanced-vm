// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"unraid-advanced-vm/internal/model"
)

func TestMemoryReportingScopeAndCapability(t *testing.T) {
	ch := model.Change{VMID: tuningID, Kind: "memory.reporting", Mode: "live", Value: "10"}
	for _, tc := range []struct {
		device    string
		supported bool
		period    string
	}{
		{"", false, ""}, {"<memballoon model='none'/>", false, ""}, {"<memballoon model='xen'/>", false, ""},
		{"<memballoon model='virtio'/>", true, "0"},
		{"<memballoon model='virtio-non-transitional'><stats period='31'/></memballoon>", true, "31"},
	} {
		raw := tuningXML(2, tc.device)
		_, d, err := Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		active := model.VM{State: "running", Active: &d, Saved: d}
		if Capabilities(active)["memory.reporting"].Available != tc.supported {
			t.Fatal(tc)
		}
		active.State = "paused"
		if Capabilities(active)["memory.reporting"].Available {
			t.Fatal("paused VM accepted")
		}
		c := &Client{Runner: &tuningRunner{active: raw, state: "running"}}
		value, err := c.ReadScope(context.Background(), ch, "live")
		if tc.supported != (err == nil) || (tc.supported && (value.Value != tc.period || value.Extra != "7")) {
			t.Fatal(tc, value, err)
		}
		if _, err = c.ReadScope(context.Background(), ch, "config"); err == nil {
			t.Fatal("saved scope accepted")
		}
		if tc.supported {
			for _, invalid := range []model.Change{{Kind: ch.Kind, Mode: "both", Value: "10"}, {Kind: ch.Kind, Mode: "live", Value: "99"}, {Kind: ch.Kind, Mode: "live", Value: "0", Target: "another"}} {
				if validateDefinition(d, invalid) == nil {
					t.Fatal("accepted", invalid)
				}
			}
			c.Runner = &tuningRunner{active: strings.Replace(raw, tuningID, "ffffffff-bbbb-cccc-dddd-eeeeeeeeeeee", 1)}
			if _, err = c.ReadScope(context.Background(), ch, "live"); err == nil {
				t.Fatal("wrong domain accepted")
			}
		}
	}
}

type reportingRunner struct {
	tuningRunner
	writes [][]string
}

func (r *reportingRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if len(args) > 3 && args[3] == "dommemstat" {
		r.writes = append(r.writes, slices.Clone(args[3:]))
		r.active = tuningXML(2, "<memballoon model='virtio'><stats period='10'/></memballoon>")
		return nil, nil
	}
	return r.tuningRunner.Run(ctx, name, args...)
}

func TestMemoryReportingAppliesOnlyTheReviewedPeriodAndInstance(t *testing.T) {
	r := &reportingRunner{}
	r.active = tuningXML(2, "<memballoon model='virtio'/>")
	r.saved = r.active
	r.state = "running"
	boot := filepath.Join(t.TempDir(), "boot-id")
	if err := os.WriteFile(boot, []byte(tuningID), 0600); err != nil {
		t.Fatal(err)
	}
	c := &Client{Runner: r, bootIDPath: boot}
	ctx := context.Background()
	p, err := c.Preview(ctx, model.Change{VMID: tuningID, Kind: "memory.reporting", Mode: "live", Value: "10"})
	if err != nil {
		t.Fatal(err)
	}
	bad := p
	bad.Before = map[string]string{"liveInstance": "8", "hostBoot": tuningID}
	if c.ApplyPlan(ctx, bad, "live") == nil || len(r.writes) != 0 {
		t.Fatal("changed instance accepted")
	}
	if c.ApplyPlan(ctx, p, "config") == nil || len(r.writes) != 0 {
		t.Fatal("persistent scope accepted")
	}
	if err = c.ApplyPlan(ctx, p, "live"); err != nil {
		t.Fatal(err)
	}
	want := []string{"dommemstat", "7", "--period", "10", "--live"}
	if len(r.writes) != 1 || !slices.Equal(r.writes[0], want) {
		t.Fatal(r.writes)
	}
	if ok, err := c.VerifyPlan(ctx, p, "live"); err != nil || !ok {
		t.Fatal("verification", ok, err)
	}
	if c.ApplyPlan(ctx, p, "live") == nil || len(r.writes) != 1 {
		t.Fatal("replayed a completed change")
	}
	if ok, err := c.VerifyPlan(ctx, bad, "live"); ok || err == nil {
		t.Fatal("verified another instance")
	}
}
