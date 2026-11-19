// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

func UnraidFirmwareFiles(firmware string) (code, vars string) {
	suffix := "-pure-efi"
	if firmware == "uefi-tpm" {
		suffix += "-tpm"
	}
	prefix := "/usr/share/qemu/ovmf-x64/OVMF_"
	return prefix + "CODE" + suffix + ".fd", prefix + "VARS" + suffix + ".fd"
}

type platformChoices struct {
	Supported string `xml:"supported,attr"`
	Enums     []struct {
		Name   string   `xml:"name,attr"`
		Values []string `xml:"value"`
	} `xml:"enum"`
}

func (p platformChoices) offers(name, value string) bool {
	if p.Supported != "yes" {
		return false
	}
	for _, e := range p.Enums {
		if e.Name == name && slices.Contains(e.Values, value) {
			return true
		}
	}
	return false
}
func preparedPlatformXML(raw, profile string, caps []byte) (string, error) {
	var c struct {
		OS      platformChoices `xml:"os"`
		TPM     platformChoices `xml:"devices>tpm"`
		Machine string          `xml:"machine"`
	}
	var v struct {
		UUID string `xml:"uuid"`
		OS   struct {
			Type struct {
				Arch    string `xml:"arch,attr"`
				Machine string `xml:"machine,attr"`
			} `xml:"type"`
			Firmware string                       `xml:"firmware,attr"`
			Elements []struct{ XMLName xml.Name } `xml:",any"`
		} `xml:"os"`
		TPM *struct{} `xml:"devices>tpm"`
	}
	if xml.Unmarshal([]byte(raw), &v) != nil || xml.Unmarshal(caps, &c) != nil || v.OS.Type.Arch != "x86_64" || c.Machine != v.OS.Type.Machine {
		return "", errors.New("The host could not validate this x86 machine profile.")
	}
	switch profile {
	case "uefi":
		if !c.OS.offers("firmware", "efi") || v.TPM != nil || v.OS.Firmware != "" && v.OS.Firmware != "bios" {
			return "", errors.New("UEFI preparation requires a BIOS VM without TPM state and host EFI support.")
		}
		for _, node := range v.OS.Elements {
			if !slices.Contains([]string{"type", "boot", "bootmenu"}, node.XMLName.Local) || node.XMLName.Space != "" {
				return "", errors.New("Existing boot or firmware state requires a dedicated conversion.")
			}
		}
		if !ValidUUID(v.UUID) {
			return "", errors.New("Invalid VM identity.")
		}
		code, vars := UnraidFirmwareFiles("uefi")
		out, e := setHardwareField(raw, hwField{path: "domain/os", attr: "firmware"}, "")
		if e != nil {
			return "", e
		}
		return insertHardwareChild(out, "domain/os", fmt.Sprintf(`<loader readonly="yes" type="pflash" format="raw">%s</loader><nvram template="%s" format="raw">%s</nvram>`, code, vars, newNVRAM(v.UUID)))
	case "tpm-crb", "tpm-tis":
		if v.TPM != nil || !c.TPM.offers("model", profile) || !c.TPM.offers("backendModel", "emulator") || !c.TPM.offers("backendVersion", "2.0") {
			return "", errors.New("Adding a software TPM requires a free TPM slot and host support for the selected TPM 2.0 emulator.")
		}
		return insertHardwareChild(raw, "domain/devices", `<tpm model="`+profile+`"><backend type="emulator" version="2.0"/></tpm>`)
	default:
		return "", errors.New("Select a supported firmware or TPM profile.")
	}
}
func newNVRAM(id string) string {
	return filepath.Join("/etc/libvirt/qemu/nvram", id+"_VARS-pure-efi.fd")
}
func firmwarePairRevision() (string, error) {
	code, vars := UnraidFirmwareFiles("uefi")
	h := sha256.New()
	for _, path := range []string{code, vars} {
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > 64<<20 {
			return "", errors.New("The selected Unraid OVMF firmware is unavailable.")
		}
		f, err := os.Open(path)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%d:", st.Size())
		_, err = io.CopyN(h, f, st.Size())
		f.Close()
		if err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
func platformStateDirectory(path string) (string, error) {
	real, e := filepath.EvalSymlinks(path)
	if e != nil || real != path {
		return "", errors.New("The native firmware or TPM storage directory is unavailable.")
	}
	st, e := os.Stat(real)
	if e != nil || !st.IsDir() {
		return "", errors.New("The native firmware or TPM storage directory is unavailable.")
	}
	mounts, e := storage.SystemMounts()
	if e != nil {
		return "", e
	}
	m, e := storage.Match(real, mounts)
	if e != nil {
		return "", e
	}
	boot, e := storage.Match("/boot", mounts)
	if e != nil || m.Device == boot.Device || (m.Path != "/etc/libvirt" && m.Path != "/etc/libvirt/qemu") || (m.FS != "btrfs" && m.FS != "xfs") {
		return "", errors.New("Firmware and TPM state require the mounted native libvirt data volume.")
	}
	return model.Revision(m.ID, m.Device, m.Root, m.Path, m.Options), nil
}
func (c *Client) platformXML(ctx context.Context, v model.VM, ch model.Change) (string, string, error) {
	if v.State != "shut off" || ch.Target != "" || ch.Extra != "" || ch.Mode != "config" {
		return "", "", errors.New("Fully stop the VM before preparing firmware or a TPM.")
	}
	snapshots, e := c.Snapshots(ctx, v.UUID)
	if e != nil || !snapshots.Complete || len(snapshots.Entries) > 0 {
		return "", "", errors.New("Firmware preparation requires a complete, empty snapshot inventory.")
	}
	stamp := ""
	if ch.Value == "tpm-tis" || ch.Value == "tpm-crb" {
		state, err := (TPMEmulator{}).directory(v.UUID)
		if err != nil {
			return "", "", errors.New("The native firmware or TPM storage directory is unavailable.")
		}
		stamp, err = platformStateDirectory(filepath.Dir(filepath.Dir(state)))
		if err != nil {
			return "", "", err
		}
		for _, root := range []string{"/var/lib/libvirt/swtpm", "/etc/libvirt/qemu/swtpm/tpm-states"} {
			_, err := os.Lstat(filepath.Join(root, v.UUID))
			if !os.IsNotExist(err) {
				return "", "", errors.New("Existing or unreadable TPM state prevents creating a fresh TPM.")
			}
		}
	}
	caps, e := c.Call(ctx, "domcapabilities", "--virttype", "kvm", "--arch", "x86_64", "--machine", v.Saved.Machine)
	if e != nil {
		return "", "", e
	}
	if ch.Value == "uefi" {
		stamp, e = firmwarePairRevision()
		if e != nil {
			return "", "", e
		}
		path := newNVRAM(v.UUID)
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return "", "", errors.New("Existing or unreadable UEFI variables prevent allocating fresh firmware state.")
		}
		storageRevision, err := platformStateDirectory(filepath.Dir(path))
		if err != nil {
			return "", "", err
		}
		stamp = model.Revision(stamp, storageRevision)
	}
	raw, e := preparedPlatformXML(v.SavedXML, ch.Value, caps)
	return raw, stamp, e
}
