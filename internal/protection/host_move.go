// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"crypto/sha256"

	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unraid-advanced-vm/internal/fleet"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

func digestBytes(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func (c *Coordinator) peer(label string) (fleet.Peer, error) {
	if c.MovePeers != nil {
		for _, p := range c.MovePeers() {
			if p.Label == label {
				return p, nil
			}
		}
	}
	return fleet.Peer{}, errors.New("choose a configured destination host")
}
func (c *Coordinator) exchange(ctx context.Context, p fleet.Peer, q moveRequest, data io.Reader) (moveReply, error) {
	var reply moveReply
	reader, e := frameMove(q, data)
	if e != nil {
		return reply, e
	}
	var raw []byte
	if c.moveTransport != nil {
		raw, e = c.moveTransport(ctx, p, reader)
	} else {
		signer, err := fleet.MoveSigner(c.StateDirectory(), false)
		if err != nil {
			return reply, errors.New("create and pair the offline relocation key in Hosts & Connections")
		}
		raw, e = fleet.ExchangeMove(ctx, p, signer, reader)
	}
	if e != nil {
		return reply, e
	}
	if e = decodeDocument(raw, &reply); e != nil {
		return reply, e
	}
	if reply.Error != "" {
		return reply, fmt.Errorf("destination: %s", reply.Error)
	}
	if !digest.MatchString(reply.Host) || reply.Host == q.From || (q.To != "" && q.To != reply.Host) || !digest.MatchString(reply.Storage) || (q.Storage != "" && q.Storage != reply.Storage) {
		return reply, errors.New("destination identity or pool differs from review")
	}
	return reply, nil
}
func exportChange(id string) model.Change {
	return model.Change{VMID: id, Kind: "vm.export", Mode: "stopped-full"}
}
func (c *Coordinator) sourceForMove(ctx context.Context, id string) (virt.BackupCapture, error) {
	s, e := c.captureBackup(ctx, id)
	if e != nil {
		return s, e
	}
	if e = c.startupFree(id); e != nil {
		return s, e
	}
	secure, e := c.Virt.Call(ctx, "dumpxml", id, "--inactive", "--security-info")
	if e != nil || strings.TrimSpace(string(secure)) != strings.TrimSpace(s.XML) {
		return s, errors.New("offline move cannot capture redacted or unknown secret dependencies")
	}
	count := 0
	for _, f := range s.Files {
		if f.Role == "disk" {
			count++
		}
	}
	if count != len(s.Disks) {
		return s, errors.New("shared disks or backing chains require separate recovery planning")
	}
	return s, c.Virt.CheckMoveSource(ctx, id, s.Name)
}
func (c *Coordinator) reviewHostMove(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var plan model.Plan
	if ch.Kind != "vm.relocate" || ch.Mode != "offline" || ch.Extra != "" || ch.Format != "" || !virt.ValidUUID(ch.VMID) || !digest.MatchString(c.MoveHost) || (ch.Value != "" && !importBridge.MatchString(ch.Value)) {
		return plan, errors.New("invalid offline relocation request")
	}
	peer, e := c.peer(ch.Target)
	if e != nil {
		return plan, e
	}
	exp, e := c.reviewBackup(ctx, exportChange(ch.VMID))
	if e != nil {
		return plan, e
	}
	source, e := c.sourceForMove(ctx, ch.VMID)
	if e != nil || source.Revision != exp.Before["sourceRevision"] {
		if e != nil {
			return plan, e
		}
		return plan, errors.New("source changed during inspection")
	}
	autostart, e := c.auto(ctx, ch.VMID)
	if e != nil {
		return plan, e
	}
	proof := model.Revision(c.MoveHost, id, source.Revision, peer.Endpoint(), peer.HostKey, ch.Value)
	q := moveRequest{Op: "probe", ID: id, VM: ch.VMID, Name: source.Name, From: c.MoveHost, Proof: proof, Bridge: ch.Value, XML: source.XML, Artifacts: backupArtifacts(source)}
	if _, e = movedDefinition(q, "/review"); e != nil {
		return plan, e
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	dst, e := c.exchange(ctx, peer, q, nil)
	if e != nil {
		return plan, e
	}
	if dst.State != "available" {
		return plan, errors.New("destination is unavailable")
	}
	exp.ID = id
	exp.Change = ch
	exp.Before["exportRevision"] = exp.Revision
	exp.Before["sourceHost"] = c.MoveHost
	exp.Before["destinationHost"] = dst.Host
	exp.Before["destinationStorage"] = dst.Storage
	exp.Before["destinationDirectory"] = dst.Directory
	exp.Before["peerRevision"] = model.Revision(peer.Endpoint(), peer.HostKey)
	exp.Before["proof"] = proof
	exp.Before["name"] = source.Name
	for _, f := range source.Files {
		if f.Role == "nvram" || f.Role == "tpm" {
			exp.Before["keep-"+f.Role] = "true"
		}
	}
	exp.Before["sourceAutostart"] = strconv.FormatBool(autostart)
	exp.Revision = model.Revision(exp.Revision, proof, dst.Host, dst.Storage, dst.Directory, exp.Before["sourceAutostart"])
	exp.Resources = append(exp.Resources, "remote-vm:"+dst.Host+":"+ch.VMID)
	exp.Summary = "Verify a copy on the destination, disable source autostart, unregister the stopped source and register the destination with autostart off. Original files and the export are retained."
	return exp, nil
}
func (c *Coordinator) moveRequestFor(p model.Plan, op string) (fleet.Peer, moveRequest, error) {
	b := p.Before
	peer, e := c.peer(p.Change.Target)
	if e != nil || model.Revision(peer.Endpoint(), peer.HostKey) != b["peerRevision"] || c.MoveHost != b["sourceHost"] {
		return peer, moveRequest{}, errors.New("original peer pin, endpoint or source identity changed")
	}
	return peer, moveRequest{Op: op, ID: p.ID, VM: p.Change.VMID, Name: b["name"], From: c.MoveHost, To: b["destinationHost"], Proof: b["proof"], Bridge: p.Change.Value, Storage: b["destinationStorage"]}, nil
}
func (c *Coordinator) sendMoveFiles(ctx context.Context, p model.Plan) error {
	peer, q, e := c.moveRequestFor(p, "stage")
	if e != nil {
		return e
	}
	r, identity, _, e := c.destination(p.Before["repository"])
	if e != nil {
		return e
	}
	defer r.Close()
	if identity != p.Before["repositoryIdentity"] {
		return errors.New("source export directory changed")
	}
	set, _, e := r.reviewSet(ctx, p.ID)
	if e != nil {
		return e
	}
	m := set.Manifest
	if m.VMID != q.VM || m.VMName != q.Name {
		return errors.New("export identity changed")
	}
	root, e := r.openSet(p.ID)
	if e != nil {
		return e
	}
	defer root.Close()
	readers := []io.Reader{}
	var files []*os.File
	defer func() {
		for _, f := range files {
			f.Close()
		}
	}()
	for _, a := range m.Artifacts {
		f, e := regular(root, a.Name, a.Bytes)
		if e != nil {
			return e
		}
		files = append(files, f)
		if a.Role == "config" {
			raw, e := io.ReadAll(f)
			if e != nil {
				return e
			}
			q.XML = string(raw)
			if _, e = f.Seek(0, io.SeekStart); e != nil {
				return e
			}
		}
		readers = append(readers, f)
	}
	q.Artifacts = m.Artifacts
	q.Manifest = m
	reply, e := c.exchange(ctx, peer, q, io.MultiReader(readers...))
	if e != nil {
		return e
	}
	if reply.State != "staged" {
		return errors.New("destination did not confirm durable verified storage")
	}
	return r.checkSet(p.ID, root)
}
func (c *Coordinator) runHostMove(ctx context.Context, j model.Job, mark func(string) error) (string, string, error) {
	p := j.Plan
	exp := p
	exp.Change = exportChange(p.Change.VMID)
	exp.Revision = p.Before["exportRevision"]
	exportJob := j
	exportJob.Plan = exp
	if _, _, e := c.RunWorkflow(ctx, exportJob, mark); e != nil {
		return "", "", e
	}
	if e := mark("host_move_stage"); e != nil {
		return "", "", e
	}
	if e := c.sendMoveFiles(ctx, p); e != nil {
		return "", "", e
	}
	checkSource := func() error {
		s, e := c.sourceForMove(ctx, p.Change.VMID)
		if e != nil {
			return e
		}
		if s.Revision != p.Before["sourceRevision"] {
			return errors.New("source changed since the verified copy")
		}
		return nil
	}
	if e := checkSource(); e != nil {
		return "", "", e
	}
	on, e := c.auto(ctx, p.Change.VMID)
	if e != nil || strconv.FormatBool(on) != p.Before["sourceAutostart"] {
		return "", "", errors.New("source autostart changed")
	}
	if e = mark("host_move_disable_autostart"); e != nil {
		return "", "", e
	}
	if on {
		if _, e = c.Virt.Call(ctx, "autostart", p.Change.VMID, "--disable"); e != nil {
			return "", "", e
		}
	}
	if on, e = c.auto(ctx, p.Change.VMID); e != nil || on {
		return "", "", errors.New("source autostart is uncertain")
	}
	// Persist removal of the native autostart link while the source is
	// still registered. A cold boot may otherwise resurrect that link.
	if e = c.syncMoveRegistration(p.Before["name"], p.Change.VMID, true); e != nil {
		return "", "", e
	}
	if e = mark("host_move_unregister"); e != nil {
		return "", "", e
	}
	if e = checkSource(); e != nil {
		return "", "", e
	}
	args := []string{"undefine", p.Change.VMID}
	if p.Before["keep-nvram"] == "true" {
		args = append(args, "--keep-nvram")
	}
	if p.Before["keep-tpm"] == "true" {
		args = append(args, "--keep-tpm")
	}
	if _, e = c.Virt.Call(ctx, args...); e != nil {
		return "", "", e
	}
	if e = mark("host_move_activate"); e != nil {
		return "", "", e
	}
	if e = c.finishHostMove(ctx, p, false); e != nil {
		return "", "", e
	}
	return "VM_RELOCATED", "The source is unregistered and its files are retained. The destination VM is registered, stopped and has autostart disabled.", nil
}
func (c *Coordinator) finishHostMove(ctx context.Context, p model.Plan, reviewedRecovery bool) error {
	op := "activate"
	if reviewedRecovery {
		op = "resume"
	}
	peer, q, e := c.moveRequestFor(p, op)
	if e != nil {
		return e
	}
	if e = c.startupFree(q.VM); e != nil {
		return e
	}
	// A timeout or absent inactive XML is never evidence that the source is fenced.
	if e = c.Virt.RestoreIdentityAvailable(ctx, q.VM, q.Name); e != nil {
		return e
	}
	if e = c.syncMoveRegistration(q.Name, q.VM, false); e != nil {
		return e
	}
	reply, e := c.exchange(ctx, peer, q, nil)
	if e != nil {
		return e
	}
	if reply.State != "defined" {
		return errors.New("destination definition is uncertain")
	}
	return c.Virt.RestoreIdentityAvailable(ctx, q.VM, q.Name)
}
func (c *Coordinator) inspectHostMove(ctx context.Context, j model.Job) (map[string]any, error) {
	p := j.Plan
	peer, q, e := c.moveRequestFor(p, "inspect")
	if e != nil {
		return nil, e
	}
	src, e := c.registered(ctx, q.VM)
	if e != nil {
		return nil, e
	}
	state := "unregistered"
	if src {
		vm, e := c.Virt.VM(ctx, q.VM)
		if e != nil {
			return nil, e
		}
		auto, e := c.auto(ctx, q.VM)
		if e != nil {
			return nil, e
		}
		state = fmt.Sprintf("%s, autostart %t", vm.State, auto)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	dst, e := c.exchange(ctx, peer, q, nil)
	if e != nil {
		return nil, e
	}
	afterFence := j.Stage == "host_move_unregister" || j.Stage == "host_move_activate" || j.Stage == "repair_finish_handover"
	finish := !src && afterFence && (dst.State == "defined" || dst.State == "staged" || dst.State == "activation_unconfirmed")
	return map[string]any{"outcomes": map[string]string{"source": state, "destination": dst.State, "sourceExport": p.Before["repository"] + "/set-" + p.ID}, "canResolve": src && dst.State != "defined", "canFinishHandover": finish, "revision": model.Revision(p.Revision, j.Stage, state, dst.State)}, nil
}
func (c *Coordinator) FinishHostMove(ctx context.Context, p model.Plan) error {
	return c.finishHostMove(ctx, p, true)
}
