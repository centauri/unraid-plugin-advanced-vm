// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

type installOptions struct {
	Guest    string `json:"guest"`
	CPUs     int    `json:"cpus"`
	Memory   int64  `json:"memoryMiB"`
	Firmware string `json:"firmware"`
	Bridge   string `json:"bridge"`
	Boot     string `json:"boot"`
}

func installerFiles(firmware string) (code, vars string) {
	suffix := "-pure-efi"
	if firmware == "uefi-tpm" {
		suffix += "-tpm"
	}
	prefix := "/usr/share/qemu/ovmf-x64/OVMF_"
	return prefix + "CODE" + suffix + ".fd", prefix + "VARS" + suffix + ".fd"
}
func newGuestXML(p model.Plan, o installOptions) string {
	b := p.Before
	dir := b["directory"]
	osfw, tpm, nic := "", "", ""
	guestName, icon, osID, clock, networkModel := "Linux", "linux.png", "linux", "utc", "virtio"
	switch o.Guest {
	case "windows10":
		guestName, icon, osID, clock, networkModel = "Windows 10", "windows.png", "windows10", "localtime", "e1000e"
	case "windows11":
		guestName, icon, osID, clock, networkModel = "Windows 11", "windows11.png", "windowstpm", "localtime", "e1000e"
	}
	profile := fmt.Sprintf("<metadata><vmtemplate xmlns='http://unraid' name='%s' icon='%s' os='%s'/></metadata><clock offset='%s'/>", guestName, icon, osID, clock)
	if o.Firmware != "bios" {
		code, _ := installerFiles(o.Firmware)
		osfw = "<loader readonly='yes' type='pflash'>" + code + "</loader><nvram>" + xmlText(filepath.Join(dir, "nvram.fd")) + "</nvram>"
		if o.Firmware == "uefi-tpm" {
			tpm = "<tpm model='tpm-crb'><backend type='emulator' version='2.0'><source type='dir' path='" + xmlText(filepath.Join(dir, "swtpm")) + "'/></backend></tpm>"
		}
	}
	if o.Bridge != "" {
		nic = "<interface type='bridge'><source bridge='" + xmlText(o.Bridge) + "'/><model type='" + networkModel + "'/></interface>"
	}
	diskOrder, isoOrder := 2, 1
	if o.Boot == "disk" {
		diskOrder, isoOrder = 1, 2
	}
	return fmt.Sprintf("<domain type='kvm'><name>%s</name><uuid>%s</uuid><memory unit='MiB'>%d</memory><vcpu>%d</vcpu>%s<os><type arch='x86_64' machine='%s'>hvm</type>%s</os><features><acpi/><apic/></features><devices><disk type='file' device='disk'><driver name='qemu' type='%s'/><source file='%s'/><target dev='sda' bus='sata'/><boot order='%d'/></disk><disk type='file' device='cdrom'><driver name='qemu' type='raw'/><source file='%s'/><target dev='sdb' bus='sata'/><readonly/><boot order='%d'/></disk>%s%s<channel type='unix'><target type='virtio' name='org.qemu.guest_agent.0'/></channel><graphics type='vnc' autoport='yes' websocket='-1' listen='127.0.0.1'/><video><model type='vga'/></video></devices></domain>", xmlText(p.Change.Value), b["newVM"], o.Memory, o.CPUs, profile, xmlText(b["machine"]), osfw, p.Change.Format, xmlText(b["systemDisk"]), diskOrder, xmlText(p.Change.Target), isoOrder, nic, tpm)
}
func (c *Coordinator) reviewCreate(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	var o installOptions
	dec := json.NewDecoder(strings.NewReader(ch.Extra))
	dec.DisallowUnknownFields()
	if !setID.MatchString(id) || ch.VMID != "" || ch.Mode != "install" || !provisionName.MatchString(ch.Value) || strings.TrimSpace(ch.Value) != ch.Value || (ch.Format != "raw" && ch.Format != "qcow2") || ch.CapacityMiB < 32 || ch.CapacityMiB > 16*1024*1024 || len(ch.Extra) > 2048 || dec.Decode(&o) != nil || dec.Decode(new(any)) != io.EOF {
		return p, errors.New("Invalid VM installation settings.")
	}
	if o.Guest != "" && o.Guest != "linux" && o.Guest != "windows10" && o.Guest != "windows11" {
		return p, errors.New("Choose a supported guest type.")
	}
	if o.CPUs < 1 || o.CPUs > runtime.NumCPU() || o.Memory < 128 || o.Memory > virt.HostMemoryMiB() || (o.Firmware != "bios" && o.Firmware != "uefi" && o.Firmware != "uefi-tpm") || (o.Boot != "disk" && o.Boot != "iso") {
		return p, errors.New("Select supported CPU, memory, firmware and boot settings.")
	}
	caps, e := c.Virt.Call(ctx, "--readonly", "capabilities")
	if e != nil {
		return p, e
	}
	machine, e := resolveMachine(caps, "q35")
	if e != nil {
		return p, errors.New("This host does not advertise x86 Q35 virtualization.")
	}
	iso, e := virt.InstallISOIdentity(ch.Target)
	if e != nil {
		return p, e
	}
	firmwareStamp := ""
	if o.Firmware != "bios" {
		code, vars := installerFiles(o.Firmware)
		for _, file := range []string{code, vars} {
			st, e := os.Stat(file)
			if e != nil || !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > 64<<20 {
				return p, errors.New("The selected Unraid OVMF firmware is unavailable.")
			}
			firmwareStamp += fmt.Sprint(st.Size(), st.ModTime())
		}
	}
	if o.Firmware == "uefi-tpm" {
		if _, e := exec.LookPath("swtpm"); e != nil {
			return p, errors.New("Software TPM support is unavailable.")
		}
	}
	bridge := ""
	if o.Bridge != "" {
		net, e := c.Virt.Networks(ctx)
		if e != nil {
			return p, e
		}
		for _, n := range net.Interfaces {
			if n.Bridge && n.Name == o.Bridge {
				bridge = model.Revision(n.Name, n.MAC, fmt.Sprint(n.Index))
			}
		}
		if bridge == "" {
			return p, errors.New("The installation bridge is unavailable.")
		}
	}
	if c.InstanceDirectory == nil || c.InstanceDirectory() == "" {
		return p, errors.New("Choose a provisioned VM directory in Settings.")
	}
	dest := c.InstanceDirectory()
	r, identity, pool, e := c.destination(dest)
	if e != nil {
		return p, e
	}
	defer r.Close()
	if e = r.space(uint64(ch.CapacityMiB+32) << 20); e != nil {
		return p, e
	}
	folder := "instance-" + id
	dir := filepath.Join(dest, folder)
	uuid := restoreUUID(id)
	if e = requireAbsent(r.root, folder); e != nil {
		return p, e
	}
	if e = c.available(ctx, uuid, ch.Value); e != nil {
		return p, e
	}
	p = model.Plan{ID: id, Change: ch, Expires: time.Now().UTC().Add(2 * time.Minute), Summary: "Create a stopped VM with a new system disk and the selected installer.", Resources: []string{"vm:" + uuid, "instance-name:" + ch.Value, "storage-pool:" + pool}, Before: map[string]string{"machine": machine, "destination": dest, "identity": identity, "directory": dir, "newVM": uuid, "systemDisk": filepath.Join(dir, "system."+ch.Format), "iso": iso}}
	p.Revision = model.Revision(id, identity, newGuestXML(p, o), iso, firmwareStamp, bridge, fmt.Sprint(ch.CapacityMiB))
	return p, nil
}
func (c *Coordinator) runCreate(ctx context.Context, p model.Plan, cp func(string) error) (string, string, error) {
	fresh, e := c.reviewCreate(ctx, p.Change, p.ID)
	if e != nil || fresh.Revision != p.Revision {
		return "", "", errors.New("VM installation review changed.")
	}
	b := p.Before
	r, identity, _, e := c.destination(b["destination"])
	if e != nil {
		return "", "", e
	}
	defer r.Close()
	if identity != b["identity"] {
		return "", "", errors.New("VM storage changed.")
	}
	if e = cp("install_create_storage"); e != nil {
		return "", "", e
	}
	folder := filepath.Base(b["directory"])
	if e = r.root.Mkdir(folder, 0700); e != nil {
		return "", "", e
	}
	if e = syncDirectory(r.root); e != nil {
		return "", "", e
	}
	root, e := r.root.OpenRoot(folder)
	if e != nil {
		return "", "", e
	}
	defer root.Close()
	initial, e := root.Stat(".")
	if e != nil {
		return "", "", e
	}
	check := func() error {
		if e := r.check(); e != nil {
			return e
		}
		st, e := r.root.Lstat(folder)
		if e != nil || !privateDirectory(st) || !os.SameFile(st, initial) {
			return errors.New("VM storage changed.")
		}
		return nil
	}
	if e = check(); e != nil {
		return "", "", e
	}
	f, e := virt.CreateSystemDisk(ctx, b["systemDisk"], p.Change.Format, p.Change.CapacityMiB)
	if e != nil {
		return "", "", e
	}
	var o installOptions
	if e = json.Unmarshal([]byte(p.Change.Extra), &o); e != nil {
		return "", "", e
	}
	if o.Firmware != "bios" {
		_, vars := installerFiles(o.Firmware)
		data, e := os.ReadFile(vars)
		if e != nil || len(data) == 0 || len(data) > 64<<20 {
			return "", "", errors.New("Could not load fresh firmware variables.")
		}
		out, e := root.OpenFile("nvram.fd", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return "", "", e
		}
		if _, e = out.Write(data); e == nil {
			e = out.Sync()
		}
		ce := out.Close()
		if e != nil {
			return "", "", e
		}
		if ce != nil {
			return "", "", ce
		}
		if o.Firmware == "uefi-tpm" {
			if e = root.Mkdir("swtpm", 0700); e != nil {
				return "", "", e
			}
		}
	}
	if e = syncDirectory(root); e != nil {
		return "", "", e
	}
	if e = cp("install_define"); e != nil {
		return "", "", e
	}
	if e = check(); e != nil {
		return "", "", e
	}
	st, e := root.Lstat(filepath.Base(b["systemDisk"]))
	if e != nil || !os.SameFile(f, st) || artifactCTime(f) != artifactCTime(st) {
		return "", "", errors.New("The new system disk changed before registration.")
	}
	iso, e := virt.InstallISOIdentity(p.Change.Target)
	if e != nil || iso != b["iso"] {
		return "", "", errors.New("Installer changed before registration.")
	}
	raw := newGuestXML(p, o)
	if e = c.Virt.DefineNewGuest(ctx, raw, b["newVM"], p.Change.Value); e != nil {
		return "", "", e
	}
	ok, e := c.Virt.VerifyNewGuest(ctx, raw)
	if e != nil || !ok {
		return "", "", errors.New("New VM configuration could not be verified.")
	}
	return "INSTANCE_DEFINED", "Installer, system disk and stopped VM registration verified.", nil
}
func (c *Coordinator) inspectCreate(ctx context.Context, p model.Plan) (map[string]any, error) {
	r, identity, _, e := c.destination(p.Before["destination"])
	if e != nil {
		return nil, e
	}
	defer r.Close()
	if identity != p.Before["identity"] {
		return nil, errors.New("VM storage changed.")
	}
	var o installOptions
	if e = json.Unmarshal([]byte(p.Change.Extra), &o); e != nil {
		return nil, e
	}
	status := "unverified"
	can := false
	if c.available(ctx, p.Before["newVM"], p.Change.Value) == nil {
		status = "not_defined"
		can = true
	} else if ok, _ := c.Virt.VerifyNewGuest(ctx, newGuestXML(p, o)); ok {
		status = "defined_stopped"
		can = true
	}
	return map[string]any{"outcomes": map[string]string{"registration": status, "retainedDirectory": p.Before["directory"]}, "revision": model.Revision(p.Revision, status), "canResolve": can}, nil
}
