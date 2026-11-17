// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

type moveRequest struct {
	Op, ID, VM, Name, From, To, Storage, Proof, Bridge string
	XML                                                string         `json:",omitempty"`
	Artifacts                                          []ArtifactSpec `json:",omitempty"`
	Manifest                                           *Manifest      `json:",omitempty"`
}
type moveReply struct{ Host, Storage, Directory, State, Error string }
type moveBinding struct{ From, To, ID, VM, Name, Storage, Proof, Bridge string }

func (q moveRequest) binding() moveBinding {
	return moveBinding{q.From, q.To, q.ID, q.VM, q.Name, q.Storage, q.Proof, q.Bridge}
}
func frameMove(q moveRequest, data io.Reader) (io.Reader, error) {
	raw, e := json.Marshal(q)
	if e != nil {
		return nil, e
	}
	if len(raw) > 4<<20 {
		return nil, errors.New("offline move header too large")
	}
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(raw)))
	if data == nil {
		data = bytes.NewReader(nil)
	}
	return io.MultiReader(bytes.NewReader(n[:]), bytes.NewReader(raw), data), nil
}
func (c *Coordinator) ServeMove(ctx context.Context, source string, in io.Reader, out io.Writer) error {
	var n [4]byte
	if _, e := io.ReadFull(in, n[:]); e != nil {
		return e
	}
	size := binary.BigEndian.Uint32(n[:])
	if size == 0 || size > 4<<20 {
		return errors.New("invalid offline move frame size")
	}
	raw := make([]byte, size)
	if _, e := io.ReadFull(in, raw); e != nil {
		return e
	}
	var q moveRequest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if e := dec.Decode(&q); e != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("invalid offline move header")
	}
	reply, e := c.receiveMove(ctx, source, q, in)
	if e != nil {
		reply.Error = e.Error()
		if len(reply.Error) > 768 {
			reply.Error = "destination could not validate the move"
		}
	}
	return json.NewEncoder(out).Encode(reply)
}
func (c *Coordinator) startupFree(id string) error {
	if c.StartupRules != nil {
		for key, rule := range c.StartupRules() {
			if key == id || slices.Contains(rule.After, id) {
				return errors.New("remove this VM from startup dependencies on both hosts before moving")
			}
		}
	}
	return nil
}
func (c *Coordinator) registered(ctx context.Context, id string) (bool, error) {
	raw, e := c.Virt.Call(ctx, "--readonly", "list", "--all", "--uuid")
	if e != nil {
		return false, e
	}
	found := false
	for _, s := range strings.Fields(string(raw)) {
		if !virt.ValidUUID(s) {
			return false, errors.New("unrecognized domain inventory")
		}
		if strings.EqualFold(s, id) {
			found = true
		}
	}
	return found, nil
}
func (c *Coordinator) auto(ctx context.Context, id string) (bool, error) {
	raw, e := c.Virt.Call(ctx, "--readonly", "list", "--all", "--autostart", "--uuid")
	if e != nil {
		return false, e
	}
	return slices.Contains(strings.Fields(strings.ToLower(string(raw))), strings.ToLower(id)), nil
}
func movedDefinition(q moveRequest, dir string) (string, error) {
	files := map[string]string{}
	configs := 0
	states := map[string]bool{}
	for i, a := range q.Artifacts {
		switch a.Role {
		case "config":
			if i != 0 || a.Name != "config.xml" || a.Bytes != int64(len(q.XML)) {
				return "", errors.New("invalid move configuration mapping")
			}
			configs++
		case "disk":
			if !diskName.MatchString(a.Target) || a.Name != fmt.Sprintf("disk-%02d.raw", i-1) || a.Format != "raw" || a.Bytes <= 0 || a.Bytes > 1<<50 || files[a.Target] != "" {
				return "", errors.New("invalid move disk mapping")
			}
			files[a.Target] = filepath.Join(dir, a.Name)
		case "firmware", "nvram", "tpm":
			if states[a.Role] || a.Name != a.Role+".bin" || a.Bytes <= 0 || a.Bytes > 128<<20 {
				return "", errors.New("invalid firmware or TPM state mapping")
			}
			states[a.Role] = true
		default:
			return "", errors.New("unsupported offline relocation artifact")
		}
	}
	if configs != 1 || len(files) == 0 || len(files) > 32 {
		return "", errors.New("invalid move artifacts")
	}
	_, loader, nvram, e := virt.BackupDefinition(q.XML)
	if e != nil {
		return "", e
	}
	tpm, e := virt.SoftwareTPM(q.XML)
	if e != nil {
		return "", e
	}
	if (tpm != nil) != states["tpm"] || (nvram != "") != states["nvram"] || (loader != "") != states["firmware"] {
		return "", errors.New("incomplete firmware or TPM recovery state")
	}
	return virt.MovedXML(q.XML, q.VM, q.Name, files, dir, q.Bridge)
}
func (c *Coordinator) moveTarget(ctx context.Context, q moveRequest, dir string) (string, error) {
	def, e := movedDefinition(q, dir)
	if e != nil {
		return "", e
	}
	_, v, e := virt.Parse(def)
	if e != nil {
		return "", e
	}
	if !machineName.MatchString(v.Machine) {
		return "", errors.New("unsupported destination machine type")
	}
	caps, e := c.Virt.Call(ctx, "--readonly", "capabilities")
	if e != nil {
		return "", e
	}
	if _, e = resolveMachine(caps, v.Machine); e != nil {
		return "", e
	}
	if e = c.Virt.RestoreIdentityAvailable(ctx, q.VM, q.Name); e != nil {
		return "", e
	}
	if e = c.Virt.CheckMovedHardware(ctx, def, v); e != nil {
		return "", e
	}
	if e = c.Virt.MoveNetworks(ctx, q.VM, v.NICs); e != nil {
		return "", e
	}
	return def, nil
}
func (c *Coordinator) receiveMove(ctx context.Context, source string, q moveRequest, in io.Reader) (moveReply, error) {
	var out moveReply
	if !digest.MatchString(source) || q.From != source || c.MoveHost == "" || source == c.MoveHost || !digest.MatchString(c.MoveHost) || (q.To != c.MoveHost && !(q.To == "" && q.Op == "probe")) {
		return out, errors.New("invalid offline move host identity")
	}
	if !virt.ValidUUID(q.VM) || !setID.MatchString(q.ID) || !provisionName.MatchString(q.Name) || (q.Bridge != "" && !importBridge.MatchString(q.Bridge)) || !digest.MatchString(q.Proof) {
		return out, errors.New("invalid offline move identity or network")
	}
	if e := c.startupFree(q.VM); e != nil {
		return out, e
	}
	path := c.InstanceDirectory()
	r, e := c.repository(path)
	if e != nil {
		return out, e
	}
	defer r.Close()
	lock, e := r.root.Open(".")
	if e != nil {
		return out, e
	}
	defer lock.Close()
	var fs syscall.Statfs_t
	if e = syscall.Fstatfs(int(lock.Fd()), &fs); e != nil {
		return out, e
	}
	stat, e := lock.Stat()
	if e != nil {
		return out, e
	}
	// Mount IDs can change on reboot. Pin the current mount on each call and
	// bind recovery to the same filesystem, directory inode and configured path.
	identity := model.Revision(path, fmt.Sprint(fs.Fsid), fmt.Sprint(stat.Sys().(*syscall.Stat_t).Ino))
	dir := filepath.Join(path, "set-"+q.ID)
	out = moveReply{Host: c.MoveHost, Storage: identity, Directory: dir}
	if (q.Storage != "" || q.Op != "probe") && q.Storage != identity {
		return out, errors.New("destination storage changed")
	}
	if q.Op != "inspect" && c.MoveWritable != nil {
		if e = c.MoveWritable(q.VM); e != nil {
			return out, e
		}
	}
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return out, errors.New("another incoming relocation is in progress")
	}
	switch q.Op {
	case "probe", "stage":
		if _, e = c.moveTarget(ctx, q, dir); e != nil {
			return out, e
		}
		var size uint64 = 1 << 20
		for _, a := range q.Artifacts {
			size += uint64(a.Bytes)
		}
		if e = r.space(size); e != nil {
			return out, e
		}
		if _, e = r.root.Lstat("set-" + q.ID); !os.IsNotExist(e) {
			return out, errors.New("destination move directory is occupied")
		}
		if q.Op == "probe" {
			out.State = "available"
			return out, nil
		}
		m := q.Manifest
		if m == nil || m.Validate() != nil || m.Mode != "stopped-full" || m.ID != q.ID || m.VMID != q.VM || m.VMName != q.Name || !slices.Equal(m.Artifacts, q.Artifacts) || m.Checksums["config.xml"] != digestBytes(q.XML) {
			return out, errors.New("inconsistent relocation manifest")
		}
		stage, e := r.Begin(m.Intent)
		if e != nil {
			return out, e
		}
		defer stage.Close()
		if e = writeMoveRecord(stage.root, "move-owner.json", q.binding()); e != nil {
			return out, e
		}
		for _, a := range m.Artifacts {
			if e = stage.WriteArtifact(ctx, a.Name, io.LimitReader(in, a.Bytes)); e != nil {
				return out, e
			}
		}
		var trailing [1]byte
		if n, e := io.ReadFull(in, trailing[:]); n != 0 || e != io.EOF {
			return out, errors.New("unexpected trailing transfer bytes")
		}
		if !maps.Equal(stage.sums, m.Checksums) {
			return out, errors.New("received content differs from source checksums")
		}
		for _, a := range m.Artifacts {
			if a.Role == "tpm" {
				if e = stage.root.Mkdir("swtpm", 0700); e != nil {
					return out, e
				}
				if e = copyRecoveryArtifactTo(ctx, stage.root, stage.root, a, filepath.Join("swtpm", virt.TPMPermanent), m.Checksums[a.Name], stage.check); e != nil {
					return out, e
				}
				tpmDir, e := stage.root.OpenRoot("swtpm")
				if e != nil {
					return out, e
				}
				e = syncDirectory(tpmDir)
				tpmDir.Close()
				if e != nil {
					return out, e
				}
			}
		}
		if _, e = stage.Publish(ctx); e != nil {
			return out, e
		}
		out.State = "staged"
		return out, nil
	case "inspect", "activate", "resume":
	default:
		return out, errors.New("unsupported offline move operation")
	}
	registered, e := c.registered(ctx, q.VM)
	if e != nil {
		return out, e
	}
	child, e := r.openSet(q.ID)
	if os.IsNotExist(e) && !registered && q.Op == "inspect" {
		out.State = "absent"
		return out, nil
	}
	if e != nil {
		return out, e
	}
	defer child.Close()
	var owner moveBinding
	_, e = readDocument(child, "move-owner.json", &owner)
	if os.IsNotExist(e) && q.Op == "inspect" && !registered {
		out.State = "unclaimed_partial"
		return out, nil
	}
	if e != nil || owner != q.binding() {
		return out, errors.New("destination stage ownership is uncertain")
	}
	s, e := r.Read(q.ID)
	if e != nil {
		return out, e
	}
	if s.Status != "completed" || s.Manifest == nil {
		if q.Op == "inspect" && !registered {
			out.State = "partial"
			return out, nil
		}
		return out, errors.New("destination transfer is incomplete")
	}
	m := s.Manifest
	f, e := regular(child, "config.xml", 2<<20)
	if e != nil {
		return out, e
	}
	raw, e := io.ReadAll(f)
	f.Close()
	if e != nil || digestBytes(string(raw)) != m.Checksums["config.xml"] {
		return out, errors.New("staged configuration checksum changed")
	}
	q.XML = string(raw)
	q.Artifacts = m.Artifacts
	def, e := movedDefinition(q, dir)
	if e != nil {
		return out, e
	}
	var authorization moveBinding
	_, intentErr := readDocument(child, "move-activate.json", &authorization)
	issued := intentErr == nil && authorization == owner
	if !issued && !os.IsNotExist(intentErr) {
		return out, errors.New("invalid destination activation record")
	}
	var savedRevision string
	_, receiptErr := readDocument(child, "move-defined.json", &savedRevision)
	if receiptErr != nil && !os.IsNotExist(receiptErr) {
		return out, errors.New("invalid destination completion receipt")
	}
	if registered {
		if !issued {
			return out, errors.New("destination UUID is already registered independently")
		}
		e = c.observeMovedVM(ctx, q, def, child, savedRevision)
		if e != nil {
			return out, e
		}
		out.State = "defined"
		return out, nil
	}
	if receiptErr == nil {
		if q.Op != "inspect" {
			return out, errors.New("a previously completed registration was removed; it cannot be recreated by this move")
		}
		out.State = "registration_removed"
		return out, nil
	}
	if issued && q.Op != "resume" {
		if q.Op != "inspect" {
			return out, errors.New("inspect the previous activation before resuming")
		}
		out.State = "activation_unconfirmed"
		return out, nil
	}
	if q.Op == "inspect" {
		out.State = "staged"
		return out, nil
	}
	if _, e = c.moveTarget(ctx, q, dir); e != nil {
		return out, e
	}
	verified, e := r.Verify(ctx, q.ID)
	if e != nil || verified.Status != "integrity_checked" {
		return out, errors.New("destination artifacts failed final integrity check")
	}
	for _, a := range m.Artifacts {
		if a.Role == "tpm" {
			tpmDir, e := child.OpenRoot("swtpm")
			if e != nil {
				return out, e
			}
			a.Name = virt.TPMPermanent
			sum, e := hashArtifact(ctx, tpmDir, a, r.check)
			tpmDir.Close()
			if e != nil || sum != m.Checksums["tpm.bin"] {
				return out, errors.New("staged TPM state failed verification")
			}
		}
	}
	if !issued {
		if e = writeMoveRecord(child, "move-activate.json", owner); e != nil {
			return out, e
		}
	}
	if e = r.checkSet(q.ID, child); e != nil {
		return out, e
	}
	if c.MoveWritable != nil {
		if e = c.MoveWritable(q.VM); e != nil {
			return out, e
		}
	}
	if e = c.Virt.RestoreIdentityAvailable(ctx, q.VM, q.Name); e != nil {
		return out, e
	}
	runner, ok := c.Virt.Runner.(virt.InputRunner)
	if !ok {
		return out, errors.New("validated definition input unavailable")
	}
	if _, e = runner.RunInput(ctx, "virsh", []byte(def), "--connect", "qemu:///system", "--quiet", "define", "/dev/stdin", "--validate"); e != nil {
		return out, e
	}
	if e = c.observeMovedVM(ctx, q, def, child, ""); e != nil {
		return out, e
	}
	out.State = "defined"
	return out, nil
}
func (c *Coordinator) observeMovedVM(ctx context.Context, q moveRequest, def string, child *os.Root, receipt string) error {
	vm, e := c.Virt.VM(ctx, q.VM)
	if e != nil || !moveMatches(def, vm) || vm.State != "shut off" {
		return errors.New("destination identity, configuration or stopped state differs from the reviewed move")
	}
	on, e := c.auto(ctx, q.VM)
	if e != nil || on {
		return errors.New("destination autostart verification failed")
	}
	observed := model.Revision(vm.SavedXML)
	if receipt != "" && receipt != observed {
		return errors.New("destination definition changed after registration")
	}
	if q.Op == "inspect" {
		return nil
	}
	if e = c.syncMoveRegistration(q.Name, q.VM, true); e != nil {
		return e
	}
	if receipt == "" {
		return writeMoveRecord(child, "move-defined.json", observed)
	}
	return nil
}
func moveMatches(def string, vm model.VM) bool {
	x, d, e := virt.Parse(def)
	if e != nil || vm.UUID != x.UUID || vm.Name != x.Name || d.NVRAM != vm.Saved.NVRAM || d.TPM != vm.Saved.TPM || d.Machine != vm.Saved.Machine || vm.Saved.VCPUs != d.VCPUs || vm.Saved.MemoryKiB != d.MemoryKiB || len(d.Disks) != len(vm.Saved.Disks) || len(d.NICs) != len(vm.Saved.NICs) {
		return false
	}
	expected, ee := virt.SoftwareTPM(def)
	observed, oe := virt.SoftwareTPM(vm.SavedXML)
	if ee != nil || oe != nil || (expected == nil) != (observed == nil) || expected != nil && *expected != *observed {
		return false
	}
	for i, a := range d.Disks {
		b := vm.Saved.Disks[i]
		if a.Source != b.Source || a.Bus != b.Bus || a.Target != b.Target || b.Format != "raw" || b.Backing {
			return false
		}
	}
	for i, a := range d.NICs {
		b := vm.Saved.NICs[i]
		if a.MAC != b.MAC || a.Bridge != b.Bridge || a.Model != b.Model {
			return false
		}
	}
	return true
}

// The instance directory lock serializes receiver processes. Publish a fully
// synced record in one rename so a crash cannot expose half a JSON document.
func writeMoveRecord(dir *os.Root, name string, v any) error {
	if _, e := dir.Lstat(name); !os.IsNotExist(e) {
		if e != nil {
			return e
		}
		return os.ErrExist
	}
	tmp := ".move-record-" + model.ID()
	if e := writeDocument(dir, tmp, v); e != nil {
		return e
	}
	if e := dir.Rename(tmp, name); e != nil {
		return e
	}
	return syncDirectory(dir)
}
