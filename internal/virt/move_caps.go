// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/xml"
	"errors"
	"slices"
	"strings"
	"unraid-advanced-vm/internal/model"
)

func (c *Client) CheckMovedHardware(ctx context.Context, def string, guest model.Definition) error {
	if _, e := (ExecRunner{}).RunInput(ctx, "xmllint", []byte(def), "--nonet", "--noout", "--relaxng", "/usr/share/libvirt/schemas/domain.rng", "-"); e != nil {
		return errors.New("destination libvirt schema could not validate the mapped hardware")
	}
	raw, e := c.Call(ctx, "domcapabilities", "--virttype", "kvm", "--arch", "x86_64", "--machine", guest.Machine)
	if e != nil {
		return e
	}
	var caps struct {
		VCPU struct {
			Max int `xml:"max,attr"`
		} `xml:"vcpu"`
		Modes []struct {
			Name      string `xml:"name,attr"`
			Supported string `xml:"supported,attr"`
		} `xml:"cpu>mode"`
		TPM struct {
			Supported string `xml:"supported,attr"`
			Enums     []struct {
				Name   string   `xml:"name,attr"`
				Values []string `xml:"value"`
			} `xml:"enum"`
		} `xml:"devices>tpm"`
	}
	if xml.Unmarshal(raw, &caps) != nil || caps.VCPU.Max < guest.MaxVCPUs || caps.VCPU.Max < guest.VCPUs {
		return errors.New("destination KVM cannot provide the requested vCPU capacity")
	}
	var spec struct {
		CPU struct {
			Mode  string `xml:"mode,attr"`
			Model string `xml:"model"`
		} `xml:"cpu"`
	}
	if xml.Unmarshal([]byte(def), &spec) != nil {
		return errors.New("invalid guest CPU")
	}
	mode := spec.CPU.Mode
	if mode == "" && spec.CPU.Model != "" {
		mode = "custom"
	}
	if mode != "" {
		supported := false
		for _, m := range caps.Modes {
			if m.Name == mode && m.Supported == "yes" {
				supported = true
			}
		}
		if !supported {
			return errors.New("requested CPU mode is unavailable on the destination")
		}
	}
	if mode == "custom" && strings.TrimSpace(spec.CPU.Model) != "" {
		runner, ok := c.Runner.(InputRunner)
		if !ok {
			return errors.New("destination CPU comparison unavailable")
		}
		_, e = runner.RunInput(ctx, "virsh", []byte(def), "--connect", "qemu:///system", "--quiet", "hypervisor-cpu-compare", "/dev/stdin", "--virttype", "kvm", "--arch", "x86_64", "--machine", guest.Machine, "--error")
		if e != nil {
			return errors.New("destination hypervisor cannot supply the requested CPU model and features")
		}
	}
	if guest.TPM {
		t, e := SoftwareTPM(def)
		if e != nil || t == nil {
			return errors.New("invalid TPM configuration")
		}
		want := map[string]string{"model": t.Model, "backendModel": "emulator", "backendVersion": "2.0"}
		for _, item := range caps.TPM.Enums {
			if slices.Contains(item.Values, want[item.Name]) {
				delete(want, item.Name)
			}
		}
		if caps.TPM.Supported != "yes" || len(want) != 0 {
			return errors.New("destination does not support the required software TPM")
		}
	}
	return nil
}
