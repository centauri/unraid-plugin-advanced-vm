// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
	"unraid-advanced-vm/internal/model"
)

type bootBaseline struct{ UUID, Seal string }

// Bind boot authorization to the normalized secure XML and every verified staged
// inode. Neither XML nor guest secrets are stored in the operation journal.
func (c *Coordinator) bootSeal(ctx context.Context, p preparedRestore, root *os.Root) (string, error) {
	r := p.record
	if r.NewVM == r.SourceVM || r.Mode == originalIdentity {
		return "", errors.New("Only a separate validation restore can run a boot test.")
	}
	valid, e := c.Virt.VerifyIsolatedRestore(ctx, p.definition)
	if e != nil || !valid {
		return "", errors.New("The isolated VM must be stopped, disconnected and have native autostart disabled.")
	}
	raw, e := c.Virt.StoppedSavedXML(ctx, r.NewVM)
	if e != nil {
		return "", e
	}
	fields := []string{r.ID, r.SourceSet, r.NewVM, raw}
	for _, spec := range p.manifest.Artifacts {
		a := stagedArtifact(spec)
		f, e := regular(root, a.Name, a.Bytes)
		if e != nil {
			return "", e
		}
		st, e := f.Stat()
		f.Close()
		if e != nil {
			return "", e
		}
		sys, ok := st.Sys().(*syscall.Stat_t)
		if !ok || sys.Nlink != 1 {
			return "", errors.New("Invalid restored artifact identity.")
		}
		fields = append(fields, fmt.Sprint(a.Name, "/", sys.Dev, "/", sys.Ino, "/", st.Size(), "/", artifactCTime(st)))
	}
	return model.Revision(fields...), nil
}
func (c *Coordinator) reviewBootTest(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var plan model.Plan
	if ch.Mode != "isolated-validation" {
		return plan, errors.New("A boot test requires an isolated restore.")
	}
	reg := ch
	reg.Kind = "restore.define"
	p, e := c.prepared(ctx, reg)
	if e != nil {
		return plan, e
	}
	repo, e := c.repository(c.RestoreDirectory())
	if e != nil {
		return plan, e
	}
	defer repo.Close()
	root, e := repo.root.OpenRoot("restore-" + ch.Target)
	if e != nil {
		return plan, e
	}
	defer root.Close()
	if e = checkRestoreRoot(repo, ch.Target, root); e != nil {
		return plan, e
	}
	var baseline bootBaseline
	if _, e = readDocument(root, "boot-baseline.json", &baseline); e != nil {
		return plan, errors.New("Stage and register a fresh isolated restore to enable its boot test.")
	}
	seal, e := c.bootSeal(ctx, p, root)
	if e != nil {
		return plan, e
	}
	if baseline.UUID != p.record.NewVM || baseline.Seal != seal {
		return plan, errors.New("The restored configuration or files changed after registration. Stage a fresh isolated restore.")
	}
	vm, e := c.Virt.VM(ctx, p.record.NewVM)
	if e != nil {
		return plan, e
	}
	if !vm.Saved.Hotplug.Agent {
		return plan, errors.New("Automatic boot verification requires a QEMU guest-agent channel.")
	}
	plan = model.Plan{ID: id, Change: ch, Revision: model.Revision(p.seal, seal), Resources: []string{"vm:" + p.record.NewVM, "restore-set:" + p.record.Directory, "backup-set:" + c.BackupDirectory() + ":" + p.record.SourceSet}, Expires: time.Now().UTC().Add(2 * time.Minute), Summary: "Start the isolated recovery VM and wait for the guest OS to respond. The recovery VM stays running for inspection.", Before: map[string]string{"newVM": p.record.NewVM, "newName": p.record.Name, "sourceSet": p.record.SourceSet, "repository": c.BackupDirectory(), "destination": c.RestoreDirectory()}}
	return plan, nil
}
func (c *Coordinator) runBootTest(ctx context.Context, p model.Plan, cp func(string) error) (string, string, error) {
	if e := cp("restore_test_start"); e != nil {
		return "", "", e
	}
	fresh, e := c.reviewBootTest(ctx, p.Change, p.ID)
	if e != nil || p.Revision != fresh.Revision {
		return "", "", errors.New("Restored VM changed after review.")
	}
	id := fresh.Before["newVM"]
	if _, e = c.Virt.Call(ctx, "start", id); e != nil {
		return "", "", e
	}
	instance, e := c.Virt.Call(ctx, "--readonly", "domid", id)
	if e != nil || strings.TrimSpace(string(instance)) == "-" {
		return "", "", errors.New("The recovery VM did not acquire a running identity.")
	}
	if e = cp("restore_test_guest"); e != nil {
		return "", "", e
	}
	wait, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	for {
		info, e := c.Virt.GuestDetails(wait, id)
		if e == nil && (info.OS != "" || info.Kernel != "") {
			now, e := c.Virt.Call(wait, "--readonly", "domid", id)
			if e != nil || string(now) != string(instance) {
				return "", "", errors.New("Recovery VM restarted during verification.")
			}
			vm, e := c.Virt.VM(wait, id)
			if e != nil || vm.Active == nil || len(vm.Active.NICs) != 0 || len(vm.Saved.NICs) != 0 {
				return "", "", errors.New("Recovery network isolation changed.")
			}
			return "RESTORE_BOOT_TESTED", "Isolated boot verified by the guest operating system. The validation VM is running.", nil
		}
		select {
		case <-wait.Done():
			return "", "", errors.New("The guest OS did not respond before the boot-test timeout.")
		case <-time.After(time.Second):
		}
	}
}
func (c *Coordinator) inspectBootTest(ctx context.Context, p model.Plan) (map[string]any, error) {
	vm, e := c.Virt.VM(ctx, p.Before["newVM"])
	if e != nil {
		return nil, e
	}
	return map[string]any{"outcomes": map[string]string{"recoveryVM": vm.UUID, "power": vm.State, "guestBoot": "unverified"}, "revision": model.Revision(p.Revision, vm.Revision), "canResolve": true}, nil
}
