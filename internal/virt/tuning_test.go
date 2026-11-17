// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/model"
)

const tuningID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

func TestObservedTuningUsesReadOnlyCommandsAndRejectsMissingValues(t *testing.T) {
	tests := []struct{ kind, target, extra, raw, want, other string }{
		{"cpu.pin", "1", "", " 1 0,1,2,3\n", "0-3", ""},
		{"cpu.emulatorpin", "", "", "0-11\n", "0-11", ""},
		{"cpu.emulatorpin", "", "", "emulator: CPU Affinity\n*: 0,1\n", "0-1", ""},
		{"cpu.iothreadpin", "7", "", "7 3,5\n", "3,5", ""},
		{"cpu.quota", "", "", "Scheduler : posix\nvcpu_quota : -1\nvcpu_period : 100000\n", "-1", "100000"},
		{"disk.throttle", "vda", "total_iops_sec", "total_iops_sec: 500\ntotal_bytes_sec: 0\ngroup_name: \n", "500", ""},
		{"nic.bandwidth", "52:54:00:00:00:01", "inbound", "inbound.average: 100\ninbound.peak: 0\ninbound.burst: 0\ninbound.floor: 0\n", "100", ""},
		{"nic.link", "52:54:00:00:00:01", "", "52:54:00:00:00:01 up\n", "up", ""},
	}
	for _, tt := range tests {
		t.Run(tt.kind+tt.raw, func(t *testing.T) {
			r := &capture{output: tt.raw}
			c := &Client{Runner: r}
			ch := model.Change{VMID: tuningID, Kind: tt.kind, Target: tt.target, Extra: tt.extra}
			v, err := c.ReadScope(context.Background(), ch, "config")
			if err != nil || v.Value != tt.want || v.Extra != tt.other {
				t.Fatal(v, err)
			}
			if len(r.args) < 6 || r.args[4] != "--readonly" {
				t.Fatal("read used writable connection", r.args)
			}
			r.output = ""
			if _, err = c.ReadScope(context.Background(), ch, "config"); err == nil {
				t.Fatal("missing output became a value")
			}
		})
	}
	for _, raw := range []string{"0-1-2", "-1", "1-65536", "2-1", "a", ""} {
		if sameCPUSet(raw, raw) {
			t.Fatal("malformed set compared equal", raw)
		}
	}
}
func TestReadRefusesAdvancedLimitSideEffects(t *testing.T) {
	for _, tt := range []struct{ kind, extra, raw string }{
		{"nic.bandwidth", "inbound", "inbound.average: 10\ninbound.peak: 20\ninbound.burst: 4\ninbound.floor: 0"},
		{"nic.bandwidth", "inbound", "inbound.average: 10"},
		{"disk.throttle", "total_bytes_sec", "total_bytes_sec: 10\ngroup_name: shared"},
		{"disk.throttle", "total_bytes_sec", "total_bytes_sec: 10\nread_iops_sec: 50"},
		{"cpu.quota", "", "vcpu_quota: 1\nvcpu_quota: 2\nvcpu_period: 100000"},
	} {
		r := &capture{output: tt.raw}
		if _, err := (&Client{Runner: r}).ReadScope(context.Background(), model.Change{VMID: tuningID, Kind: tt.kind, Extra: tt.extra}, "config"); err == nil {
			t.Fatal("unsafe or ambiguous read accepted", tt)
		}
	}
}

type tuningRunner struct {
	saved, active, state string
	commands             []string
	drift                bool
	xmlReads             int
}

func (r *tuningRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	if name != "virsh" {
		return nil, errors.New("unexpected executable")
	}
	a := args[3:]
	readOnly := false
	if a[0] == "--readonly" {
		readOnly = true
		a = a[1:]
	}
	r.commands = append(r.commands, a[0])
	switch a[0] {
	case "dumpxml":
		r.xmlReads++
		text := r.active
		if a[len(a)-1] == "--inactive" {
			text = r.saved
		}
		if r.drift && r.xmlReads > 2 {
			text = strings.Replace(text, "<name>Fixture</name>", "<name>Changed</name>", 1)
		}
		return []byte(text), nil
	case "domstate":
		return []byte(r.state), nil
	case "domid":
		return []byte("7"), nil
	case "domblkinfo":
		return []byte("Capacity: 8589934592"), nil
	case "nodecpumap":
		return []byte("CPUs present: 4\nCPU map: yyyy"), nil
	case "vcpupin":
		if !readOnly {
			return nil, errors.New("unexpected mutation")
		}
		return []byte(a[2] + " 0-3"), nil
	case "emulatorpin":
		if !readOnly {
			return nil, errors.New("unexpected mutation")
		}
		return []byte("0-3"), nil
	case "schedinfo":
		if !readOnly {
			return nil, errors.New("unexpected mutation")
		}
		return []byte("vcpu_quota: 0\nvcpu_period: 0"), nil
	case "domif-getlink":
		return []byte(a[2] + " up"), nil
	case "domiftune":
		return []byte("inbound.average: 0\ninbound.peak: 0\ninbound.burst: 0\ninbound.floor: 0"), nil
	case "blkdeviotune":
		return []byte("total_bytes_sec: 0\ntotal_iops_sec: 0"), nil
	case "dommemstat":
		return []byte("actual 524288"), nil
	}
	return nil, fmt.Errorf("unexpected operation %s", a[0])
}
func tuningXML(vcpus int, devices string) string {
	return fmt.Sprintf(`<domain><name>Fixture</name><uuid>%s</uuid><vcpu>%d</vcpu><memory unit="MiB">2048</memory><currentMemory unit="MiB">1024</currentMemory><devices>%s</devices></domain>`, tuningID, vcpus, devices)
}
func TestPreviewChecksBothTargetsAndCapturesObservedScopes(t *testing.T) {
	r := &tuningRunner{saved: tuningXML(2, ""), active: tuningXML(4, ""), state: "running"}
	c := &Client{Runner: r}
	ch := model.Change{VMID: tuningID, Kind: "cpu.pin", Target: "3", Value: "0-1", Mode: "both"}
	if _, err := c.Preview(context.Background(), ch); err == nil {
		t.Fatal("target missing in saved definition accepted")
	}
	ch.Target = "1"
	p, err := c.Preview(context.Background(), ch)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.BeforeScopes) != 2 || p.BeforeScopes["config"].Value != "0-3" || p.BeforeScopes["live"].Value != "0-3" {
		t.Fatal(p.BeforeScopes)
	}
	r.drift = true
	r.xmlReads = 0
	if _, err = c.Preview(context.Background(), ch); err == nil {
		t.Fatal("VM drift during review accepted")
	}
}
func TestPreviewRefusesDifferentDiskSourcesAndAdvancedLimits(t *testing.T) {
	disk := `<disk type="file" device="disk"><driver type="raw"/><source file="/mnt/test/FILE"/><target dev="vda"/><iotune><total_bytes_sec>100</total_bytes_sec>LIMIT</iotune></disk>`
	r := &tuningRunner{saved: tuningXML(2, strings.ReplaceAll(disk, "FILE", "saved")), active: tuningXML(2, strings.ReplaceAll(disk, "FILE", "active")), state: "running"}
	c := &Client{Runner: r}
	ch := model.Change{VMID: tuningID, Kind: "disk.throttle", Target: "vda", Value: "200", Extra: "total_bytes_sec", Mode: "both"}
	if _, err := c.Preview(context.Background(), ch); err == nil {
		t.Fatal("same target on different disks accepted")
	}
	ch.Mode = "config"
	r.saved = strings.ReplaceAll(r.saved, "LIMIT", "<group_name>shared</group_name>")
	if _, err := c.Preview(context.Background(), ch); err == nil {
		t.Fatal("shared throttle group accepted")
	}
}
func TestMemoryReadSeparatesDefinitionFromObservedGuestMemory(t *testing.T) {
	r := &tuningRunner{saved: tuningXML(2, "<memballoon model='virtio'/>"), active: tuningXML(2, "<memballoon model='virtio'/>"), state: "running"}
	c := &Client{Runner: r}
	ch := model.Change{VMID: tuningID, Kind: "memory.balloon", Mode: "live", Value: "1048576"}
	p, err := c.Preview(context.Background(), ch)
	if err != nil {
		t.Fatal(err)
	}
	if p.BeforeScopes["live"].Value != "1048576" || p.BeforeScopes["live"].Observed != "524288" {
		t.Fatal(p.BeforeScopes)
	}
	if ok, err := c.Verify(context.Background(), ch, "live"); err != nil || ok {
		t.Fatal("definition was mistaken for observed balloon memory", ok, err)
	}
}
func TestTuningXMLKeepsAbsentDistinctFromZero(t *testing.T) {
	raw := strings.Replace(tuningXML(2, `<interface type="bridge"><bandwidth><inbound average="100" peak="200" burst="40"/></bandwidth></interface>`), "<devices>", "<cputune><quota>-1</quota><period>100000</period></cputune><devices>", 1)
	_, d, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if d.CPUQuota == nil || *d.CPUQuota != -1 || d.CPUPeriod == nil || *d.CPUPeriod != 100000 || d.NICs[0].Inbound.Peak != 200 || d.NICs[0].Outbound != nil {
		t.Fatal("tuning XML lost", d)
	}
	_, d, err = Parse(tuningXML(2, ""))
	if err != nil || d.CPUQuota != nil || d.CPUPeriod != nil {
		t.Fatal("absent CPU limits became zero")
	}
}
