// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unraid-advanced-vm/internal/virt"
)

var machineName = regexp.MustCompile("^(q35|pc|pc-q35|pc-i440fx)(-[0-9]+(\\.[0-9]+){1,2})?$")
var importBridge = regexp.MustCompile("^[A-Za-z0-9_.-]{1,15}$")
var diskName = regexp.MustCompile("^(vd|sd|hd)[a-z]{1,2}$")

type firmwareState struct {
	EFI, Secure, SMM bool
	TPM              *virt.TPMEmulator
}

func readAppliance(raw string, m Manifest) (appliance, firmwareState, error) {
	a := appliance{}
	fw := firmwareState{}
	if _, e := recoveryConfig(m, raw); e != nil {
		return a, fw, e
	}
	mapping, e := restoreMapping(m)
	if e != nil {
		return a, fw, e
	}
	x, d, e := virt.Parse(raw)
	if e != nil {
		return a, fw, e
	}
	var extra struct {
		OS struct {
			Type struct {
				Arch string `xml:"arch,attr"`
			} `xml:"type"`
			Loader struct {
				Secure string `xml:"secure,attr"`
			} `xml:"loader"`
		} `xml:"os"`
		SMM struct {
			State string `xml:"state,attr"`
		} `xml:"features>smm"`
	}
	if xml.Unmarshal([]byte(raw), &extra) != nil || extra.OS.Type.Arch != "" && extra.OS.Type.Arch != "x86_64" {
		return a, fw, errors.New("only x86-64 portable guests are supported")
	}
	a.Machine = d.Machine
	a.CPUs = d.VCPUs
	a.Memory = d.MemoryKiB / 1024
	a.Networks = len(d.NICs)
	if !machineName.MatchString(a.Machine) || d.MemoryKiB%1024 != 0 {
		return a, fw, errors.New("unsupported machine or memory topology")
	}
	fw.EFI = d.NVRAM != ""
	fw.Secure = extra.OS.Loader.Secure == "yes"
	fw.SMM = extra.SMM.State == "on" || fw.Secure
	fw.TPM, e = virt.SoftwareTPM(raw)
	if e != nil {
		return a, fw, e
	}
	for _, v := range x.Devices.Disks {
		if v.Device != "disk" {
			continue
		}
		name := mapping[v.Target.Dev]
		if name == "" || !diskName.MatchString(v.Target.Dev) || (v.Target.Bus != "virtio" && v.Target.Bus != "sata" && v.Target.Bus != "scsi" && v.Target.Bus != "ide") {
			return a, fw, errors.New("unsupported portable disk bus or mapping")
		}
		a.Disks = append(a.Disks, importDisk{Source: name, Format: "raw", Target: v.Target.Dev, Bus: v.Target.Bus})
	}
	if len(mapping) != len(a.Disks) {
		return a, fw, errors.New("portable disk mapping mismatch")
	}
	a.Notes = []string{"Original XML is archived. Host-specific CPU tuning, devices and metadata are omitted from the new definition."}
	return a, fw, nil
}
func xmlText(v string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(v))
	return b.String()
}

// Only typed hardware fields enter this definition. Incoming XML and OVF are
// descriptive input and can never install a host path, hook or command line.
func importDefinition(a appliance, fw firmwareState, id, name, dir, bridge string) (string, error) {
	return portableDefinition(a, fw, id, name, dir, bridge, false)
}

func portableDefinition(a appliance, fw firmwareState, id, name, dir, bridge string, bootTest bool) (string, error) {
	if !virt.ValidUUID(id) || !provisionName.MatchString(name) || !machineName.MatchString(a.Machine) || a.Memory < 32 || a.Memory > 1<<20 || a.CPUs < 1 || a.CPUs > 256 || a.Networks < 0 || a.Networks > 8 || len(a.Disks) == 0 || len(a.Disks) > 32 {
		return "", errors.New("unsupported imported VM configuration")
	}
	if bridge != "" && (!importBridge.MatchString(bridge) || a.Networks == 0 || fw.EFI) {
		return "", errors.New("bridge mapping requires a supported BIOS guest with network adapters")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<domain type='kvm'><name>%s</name><uuid>%s</uuid><memory unit='MiB'>%d</memory><vcpu>%d</vcpu><os><type arch='x86_64' machine='%s'>hvm</type>", xmlText(name), id, a.Memory, a.CPUs, a.Machine)
	path := func(n string) string { return xmlText(filepath.Join(dir, n)) }
	if fw.EFI {
		secure := ""
		if fw.Secure {
			secure = " secure='yes'"
		}
		fmt.Fprintf(&b, "<loader readonly='yes' type='pflash'%s>%s</loader><nvram>%s</nvram>", secure, path("firmware.bin"), path("nvram.bin"))
	}
	b.WriteString("<boot dev='hd'/></os><features><acpi/><apic/>")
	if fw.SMM {
		b.WriteString("<smm state='on'/>")
	}
	b.WriteString("</features>")
	if bootTest {
		b.WriteString("<cpu mode='host-passthrough'/>")
	}
	b.WriteString("<devices>")
	if bootTest {
		b.WriteString("<controller type='virtio-serial'/><channel type='unix'><target type='virtio' name='org.qemu.guest_agent.0'/></channel>")
	}
	for _, d := range a.Disks {
		if !diskName.MatchString(d.Target) {
			return "", errors.New("invalid disk target")
		}
		fmt.Fprintf(&b, "<disk type='file' device='disk'><driver name='qemu' type='raw'/><source file='%s'/><target dev='%s' bus='%s'/></disk>", path(d.Target+".raw"), d.Target, xmlText(d.Bus))
	}
	if fw.TPM != nil {
		t := fw.TPM
		fmt.Fprintf(&b, "<tpm model='%s'><backend type='emulator' version='2.0'", xmlText(t.Model))
		if t.Persistent != "" {
			fmt.Fprintf(&b, " persistent_state='%s'", xmlText(t.Persistent))
		}
		fmt.Fprintf(&b, "><source type='dir' path='%s'/>", path("swtpm"))
		if t.Banks != "" {
			b.WriteString("<active_pcr_banks>")
			for _, bank := range strings.Fields(t.Banks) {
				fmt.Fprintf(&b, "<%s/>", bank)
			}
			b.WriteString("</active_pcr_banks>")
		}
		b.WriteString("</backend></tpm>")
	}
	if bridge != "" {
		for i := 0; i < a.Networks; i++ {
			h := sha256.Sum256([]byte(fmt.Sprintf("%s/%d", id, i)))
			fmt.Fprintf(&b, "<interface type='bridge'><mac address='02:%02x:%02x:%02x:%02x:%02x'/><source bridge='%s'/><model type='virtio'/><link state='down'/></interface>", h[0], h[1], h[2], h[3], h[4], bridge)
		}
	}
	b.WriteString("<serial type='pty'><target port='0'/></serial><graphics type='vnc' autoport='yes' listen='127.0.0.1'/></devices></domain>")
	return b.String(), nil
}

// Domain capabilities may require a privileged libvirt connection. The host
// capabilities inventory exposes the canonical names on a read-only connection.
func resolveMachine(raw []byte, requested string) (string, error) {
	type machine struct {
		Name      string `xml:",chardata"`
		Canonical string `xml:"canonical,attr"`
	}
	var caps struct {
		Guests []struct {
			OS   string `xml:"os_type"`
			Arch struct {
				Name     string    `xml:"name,attr"`
				Machines []machine `xml:"machine"`
				Domains  []struct {
					Type     string    `xml:"type,attr"`
					Machines []machine `xml:"machine"`
				} `xml:"domain"`
			} `xml:"arch"`
		} `xml:"guest"`
	}
	if xml.Unmarshal(raw, &caps) != nil {
		return "", errors.New("invalid host machine inventory")
	}
	for _, g := range caps.Guests {
		if g.OS != "hvm" || g.Arch.Name != "x86_64" {
			continue
		}
		for _, d := range g.Arch.Domains {
			if d.Type != "kvm" {
				continue
			}
			machines := d.Machines
			if len(machines) == 0 {
				machines = g.Arch.Machines
			}
			for _, m := range machines {
				if strings.TrimSpace(m.Name) != requested {
					continue
				}
				name := requested
				if m.Canonical != "" {
					name = m.Canonical
				}
				if machineName.MatchString(name) {
					return name, nil
				}
			}
		}
	}
	return "", errors.New("requested x86-64 KVM machine is unavailable on this host")
}
