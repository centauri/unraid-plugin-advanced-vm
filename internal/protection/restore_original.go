// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

const originalIdentity = "original-identity"
const retiredSource = "source-start-disabled"

func checkRecoveryHandover(registered bool, confirmation string) error {
	if !registered && confirmation != retiredSource {
		return errors.New("Confirm that the source VM cannot start before registering its UUID on this host.")
	}
	if registered && confirmation != "" {
		return errors.New("The original UUID is now registered. Review its current registration.")
	}
	return nil
}

func recoveryID(ch model.Change, stage string) string {
	if ch.Mode == originalIdentity {
		return ch.VMID
	}
	return restoreUUID(stage)
}
func recoveryDefinition(mode, stage, raw, id, name, dir string, mapping map[string]string) (string, error) {
	if mode == originalIdentity {
		return virt.OriginalDefinition(raw, id, name, dir, mapping, restoreUUID(stage))
	}
	return virt.RestoreDefinition(raw, id, name, dir, mapping)
}

type previousRegistration struct {
	XML       string `json:"xml,omitempty"`
	Autostart bool   `json:"autostart"`
}

func (c *Coordinator) previousRegistration(ctx context.Context, r RestoreRecord) (previousRegistration, error) {
	var prior previousRegistration
	registered, err := c.registered(ctx, r.NewVM)
	if err != nil {
		return prior, err
	}
	if !registered {
		if err = c.Virt.RequireEmptyNativeCatalogue(r.Name); err != nil {
			return prior, err
		}
		return prior, c.available(ctx, r.NewVM, r.Name)
	}
	raw, err := c.Virt.StoppedSavedXML(ctx, r.NewVM)
	if err != nil {
		return prior, err
	}
	old, _, err := virt.Parse(raw)
	if err != nil || old.Name != r.Name {
		return prior, errors.New("original UUID exists under a different name")
	}
	if err = c.Virt.CheckMoveSource(ctx, r.NewVM, r.Name); err != nil {
		return prior, err
	}
	prior.XML = raw
	prior.Autostart, err = c.auto(ctx, r.NewVM)
	return prior, err
}

func (c *Coordinator) reviewReplacement(ctx context.Context, ch model.Change, prepared preparedRestore) (model.Plan, error) {
	r := prepared.record
	var p model.Plan
	if !validRegistrationName(r.Name) || r.SourceVM != r.NewVM || r.Name != prepared.manifest.VMName || prepared.manifest.Mode != "stopped-full" {
		return p, errors.New("original identity recovery requires a matching stopped full backup")
	}
	if err := c.startupFree(r.NewVM); err != nil {
		return p, errors.New("remove automatic startup dependencies before original identity recovery")
	}
	prior, err := c.previousRegistration(ctx, r)
	if err != nil {
		return p, err
	}
	if err = checkRecoveryHandover(prior.XML != "", ch.Extra); err != nil {
		return p, err
	}
	if _, err = os.Lstat(filepath.Join(r.Directory, "previous-registration.json")); !os.IsNotExist(err) {
		return p, errors.New("this recovery stage has already entered registration; inspect the earlier task")
	}
	_, wanted, err := virt.Parse(prepared.definition)
	if err != nil {
		return p, err
	}
	if len(wanted.NICs) > 0 {
		guests, err := c.Virt.List(ctx)
		if err != nil {
			return p, err
		}
		networks, err := c.Virt.Networks(ctx)
		if err != nil {
			return p, err
		}
		macs := map[string]bool{}
		for _, nic := range wanted.NICs {
			mac := strings.ToLower(nic.MAC)
			if mac == "" || macs[mac] {
				return p, errors.New("recovery interface has missing or duplicate MAC")
			}
			macs[mac] = true
			for _, host := range networks.Interfaces {
				if strings.EqualFold(host.MAC, mac) {
					return p, errors.New("recovery MAC conflicts with host interface")
				}
			}
		}
		for _, vm := range guests {
			if vm.Error != "" {
				return p, errors.New("cannot verify MAC ownership across all VMs")
			}
			if vm.UUID == r.NewVM {
				continue
			}
			for _, d := range []*model.Definition{&vm.Saved, vm.Active} {
				if d != nil {
					for _, nic := range d.NICs {
						if macs[strings.ToLower(nic.MAC)] {
							return p, errors.New("recovery MAC belongs to another VM")
						}
					}
				}
			}
		}
	}
	status := "absent"
	if prior.XML != "" {
		status = "stopped"
	}
	return model.Plan{ID: model.ID(), Change: ch, Expires: time.Now().UTC().Add(2 * time.Minute), Revision: model.Revision(prepared.seal, prior.XML, strconv.FormatBool(prior.Autostart), ch.Extra), Summary: "Register the verified disks under the original VM UUID and name. Retain previous storage and configuration. Leave the VM stopped with autostart off.", Resources: []string{"vm:" + r.NewVM, scope(c.BackupDirectory(), ch.VMID), "restore-set:" + r.Directory, "backup-set:" + c.BackupDirectory() + ":" + r.SourceSet}, Before: map[string]string{"repository": c.BackupDirectory(), "destination": c.RestoreDirectory(), "directory": r.Directory, "newVM": r.NewVM, "newName": r.Name, "priorState": status, "priorHash": model.Revision(prior.XML), "priorAutostart": strconv.FormatBool(prior.Autostart)}, BeforeScopes: map[string]model.ScopeValue{}}, nil
}

func (c *Coordinator) registerReplacement(ctx context.Context, p model.Plan, staged preparedRestore, root *os.Root, mark func(string) error, checkFiles func() error) (string, string, error) {
	r := staged.record
	prior, err := c.previousRegistration(ctx, r)
	if err != nil || model.Revision(prior.XML) != p.Before["priorHash"] || strconv.FormatBool(prior.Autostart) != p.Before["priorAutostart"] {
		return "", "", errors.New("original VM changed since review")
	}
	paths := []string{}
	for _, a := range staged.manifest.Artifacts {
		if a.Role != "config" {
			paths = append(paths, filepath.Join(r.Directory, stagedArtifact(a).Name))
		}
	}
	if err = c.Virt.UnreferencedBackupFiles(ctx, paths); err != nil {
		return "", "", err
	}
	if err = mark("restore_preserve_registration"); err != nil {
		return "", "", err
	}
	if err = writeDocument(root, "previous-registration.json", prior); err != nil {
		return "", "", err
	}
	if prior.Autostart {
		if err = mark("restore_disable_autostart"); err != nil {
			return "", "", err
		}
		if _, err = c.Virt.Call(ctx, "autostart", r.NewVM, "--disable"); err != nil {
			return "", "", err
		}
	}
	if err = c.syncMoveRegistration(r.Name, r.NewVM, prior.XML != ""); err != nil {
		return "", "", err
	}
	if err = mark("restore_replace_registration"); err != nil {
		return "", "", err
	}
	current, err := c.previousRegistration(ctx, r)
	if err != nil || current.XML != prior.XML || current.Autostart {
		return "", "", errors.New("original registration changed before definition")
	}
	if err = checkFiles(); err != nil {
		return "", "", err
	}
	runner, ok := c.Virt.Runner.(virt.InputRunner)
	if !ok {
		return "", "", errors.New("validated definition input unavailable")
	}
	if _, err = runner.RunInput(ctx, "virsh", []byte(staged.definition), "--connect", "qemu:///system", "--quiet", "define", "/dev/stdin", "--validate"); err != nil {
		return "", "", err
	}
	if err = mark("restore_verify_original_identity"); err != nil {
		return "", "", err
	}
	vm, err := c.Virt.VM(ctx, r.NewVM)
	if err != nil || vm.Active != nil || vm.State != "shut off" || !originalDefinitionMatches(staged.definition, vm) {
		return "", "", errors.New("restored definition differs from the reviewed original identity")
	}
	if err = c.syncMoveRegistration(r.Name, r.NewVM, true); err != nil {
		return "", "", err
	}
	if err = checkFiles(); err != nil {
		return "", "", err
	}
	return "RESTORE_DEFINED", "Original VM UUID and recovery disk mappings verified. The VM is stopped with autostart disabled. Previous VM storage is retained.", nil
}

// libvirt may normalize device XML. Compare the saved network backends,
// generation ID and firmware path in addition to disk and TPM mappings.
func originalDefinitionMatches(expected string, vm model.VM) bool {
	if !moveMatches(expected, vm) {
		return false
	}
	type backend struct {
		Kind                string `xml:"type,attr"`
		TrustGuestRxFilters string `xml:"trustGuestRxFilters,attr"`
		Source              struct {
			Bridge  string `xml:"bridge,attr"`
			Network string `xml:"network,attr"`
			Device  string `xml:"dev,attr"`
			Mode    string `xml:"mode,attr"`
		} `xml:"source"`
	}
	type identity struct {
		GenID      string    `xml:"genid"`
		Loader     string    `xml:"os>loader"`
		Interfaces []backend `xml:"devices>interface"`
	}
	var a, b identity
	return xml.Unmarshal([]byte(expected), &a) == nil && xml.Unmarshal([]byte(vm.SavedXML), &b) == nil && a.GenID == b.GenID && a.Loader == b.Loader && slices.Equal(a.Interfaces, b.Interfaces)
}

func (c *Coordinator) inspectReplacement(ctx context.Context, j model.Job, s preparedRestore) (map[string]any, error) {
	r := s.record
	has, err := c.registered(ctx, r.NewVM)
	if err != nil {
		return nil, err
	}
	state, detail := "absent", ""
	var auto bool
	if has {
		vm, err := c.Virt.VM(ctx, r.NewVM)
		if err != nil {
			return nil, err
		}
		secure, err := c.Virt.Call(ctx, "dumpxml", r.NewVM, "--inactive", "--security-info")
		if err != nil {
			return nil, err
		}
		auto, err = c.auto(ctx, r.NewVM)
		if err != nil {
			return nil, err
		}
		power := "stopped"
		if vm.State != "shut off" {
			power = vm.State
		}
		detail = model.Revision(string(secure), vm.Revision)
		switch {
		case originalDefinitionMatches(s.definition, vm):
			state = "restored_" + power
		case model.Revision(string(secure)) == j.Plan.Before["priorHash"]:
			state = "previous_" + power
		default:
			state = "changed"
		}
	} else if err = c.available(ctx, r.NewVM, r.Name); err != nil {
		return nil, err
	}
	return map[string]any{"revision": model.Revision(j.ID, s.seal, state, detail, strconv.FormatBool(auto)), "canResolve": state != "changed", "outcomes": map[string]string{"registration": state, "autostart": strconv.FormatBool(auto)}}, nil
}
