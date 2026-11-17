// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/incremental"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

type interruptedIncrementalWriter struct {
	out  *os.File
	left int
}

func (w *interruptedIncrementalWriter) Write(b []byte) (int, error) {
	if len(b) > w.left {
		n, e := w.out.Write(b[:w.left])
		if e != nil {
			return n, e
		}
		w.left = 0
		return n, io.ErrShortWrite
	}
	n, e := w.out.Write(b)
	w.left -= n
	return n, e
}

// This test is allowed only INSIDE the disposable, networkless kernel lab.
// The system libvirt driver and the owner's VM inventory are never opened.
func TestNativeIncrementalDataPlane(t *testing.T) {
	if os.Getenv("AVM_INCREMENTAL_KERNEL_TEST") != "1" {
		t.Skip("isolated kernel fixture required")
	}
	cmdline, e := os.ReadFile("/proc/cmdline")
	if e != nil || !strings.Contains(string(cmdline), "avm_offline=1") {
		t.Fatal("isolated kernel guard")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	dir, e := os.MkdirTemp("/mnt/ssd-pool", "incremental-")
	if e != nil {
		t.Fatal(e)
	}
	b := newEmbedded(t)
	id := restoreUUID(model.ID())
	disks := ""
	for i := 0; i < 2; i++ {
		path := filepath.Join(dir, fmt.Sprintf("source-%d.qcow2", i))
		for _, args := range [][]string{{"qemu-img", "create", "-f", "qcow2", path, "16M"}, {"qemu-io", "-f", "qcow2", "-c", "write -P 61 0 262144", path}} {
			out, e := exec.Command(args[0], args[1:]...).CombinedOutput()
			if e != nil {
				t.Fatal(string(out), e)
			}
		}
		disks += fmt.Sprintf(`<disk type="file" device="disk"><driver name="qemu" type="qcow2"/><source file="%s"/><target dev="vd%c" bus="virtio"/></disk>`, path, 'a'+i)
	}
	domain := fmt.Sprintf(`<domain type="qemu"><name>avm-incremental-%s</name><uuid>%s</uuid><memory unit="MiB">64</memory><vcpu>1</vcpu><os><type arch="x86_64" machine="q35">hvm</type></os><devices>%s<video><model type="none"/></video></devices></domain>`, model.ID()[:8], id, disks)
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if e := os.WriteFile(p, []byte(content), 0600); e != nil {
			t.Fatal(e)
		}
		return p
	}
	if _, e = b.command("define", write("domain.xml", domain)); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { b.command("destroy", id); b.command("undefine", id, "--checkpoints-metadata") })
	if _, e = b.command("start", id); e != nil {
		t.Fatal(e)
	}
	client := &virt.Client{Runner: b}
	parentID := model.ID()
	parents := make([]*os.File, 2)
	parentHashes := make([]string, 2)
	file := func(name string) *os.File {
		f, e := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	hashFile := func(f *os.File) string {
		raw, e := os.ReadFile(f.Name())
		if e != nil {
			t.Fatal(e)
		}
		return fmt.Sprintf("%x", sha256.Sum256(raw))
	}
	for round := 0; round < 3; round++ {
		point := parentID
		if round > 0 {
			point = model.ID()
		}
		if round > 0 {
			var blocks struct {
				Return []struct {
					QDev     string `json:"qdev"`
					Inserted struct {
						Node string `json:"node-name"`
					} `json:"inserted"`
				} `json:"return"`
			}
			raw, e := b.command("qemu-monitor-command", id, `{"execute":"query-block"}`)
			if start := bytes.Index(raw, []byte(`{"return":`)); start >= 0 {
				raw = raw[start:]
			}
			if e != nil || json.Unmarshal(raw, &blocks) != nil || len(blocks.Return) != 2 {
				t.Fatal("block inventory", string(raw), e)
			}
			for _, block := range blocks.Return {
				for _, action := range []string{fmt.Sprintf("write -P %d 0 65536", 37+round), "write -z 65536 65536"} {
					out, e := b.command("qemu-monitor-command", id, "--hmp", fmt.Sprintf("qemu-io -d %s \"%s\"", block.QDev, action))
					if e != nil || len(bytes.TrimSpace(out)) != 0 {
						t.Fatal("guest IO simulation", string(out), e)
					}
				}
			}
		}
		capture, e := client.CaptureLive(ctx, id)
		if e != nil {
			t.Fatal(e)
		}
		socket := filepath.Join(b.dir, "backup.sock")
		boundary, e := virt.NewBoundary(capture, dir, socket, point)
		if e != nil {
			t.Fatal(e)
		}
		raw, e := xml.Marshal(boundary)
		if e != nil {
			t.Fatal(e)
		}
		backup := string(raw)
		if round > 0 {
			backup = strings.Replace(backup, "<server", "<incremental>avm-"+parentID+"</incremental><server", 1)
			backup = strings.ReplaceAll(backup, `backup="yes"`, `backup="yes" exportbitmap="avm-`+point+`"`)
		}
		checkpoint := `<domaincheckpoint><name>avm-` + point + `</name><disks><disk name="vda" checkpoint="bitmap"/><disk name="vdb" checkpoint="bitmap"/></disks></domaincheckpoint>`
		if _, e = b.command("backup-begin", id, write(fmt.Sprintf("backup-%d.xml", round), backup), write(fmt.Sprintf("checkpoint-%d.xml", round), checkpoint)); e != nil {
			t.Fatal("begin", e)
		}
		for i, disk := range capture.Disks {
			export := "avm-" + point + "-" + disk.Target
			if round == 0 {
				parents[i] = file(fmt.Sprintf("base-%d.raw", i))
				parents[i].Truncate(disk.Bytes)
				if e = virt.CopyExport(ctx, socket, export, parents[i]); e != nil {
					t.Fatal(e)
				}
				parentHashes[i] = hashFile(parents[i])
				continue
			}
			nbd, e := incremental.Open(ctx, socket, export, "avm-"+point, disk.Bytes)
			if e != nil {
				t.Fatal("NBD", e)
			}
			header := incremental.Header{Version: 2, Boundary: point, ParentSet: parentID, ParentManifest: fmt.Sprintf("%x", sha256.Sum256([]byte(parentID))), ParentDiskSHA256: parentHashes[i], Checkpoint: "avm-" + parentID, Target: disk.Target, VirtualSize: disk.Bytes}
			// Fail after the header and part of a changed block. No usable seal
			// may be returned; reading the same owned boundary again must work.
			partial := file(fmt.Sprintf("interrupted-%d-%d.avm", round, i))
			failed, err := incremental.Capture(ctx, nbd, &interruptedIncrementalWriter{partial, 1024}, header)
			if err == nil || failed.SHA256 != "" {
				t.Fatal("interrupted artifact was sealed")
			}
			delta := file(fmt.Sprintf("delta-%d-%d.avm", round, i))
			seal, e := incremental.Capture(ctx, nbd, delta, header)
			nbd.Close()
			if e != nil {
				t.Fatal("capture", e)
			}
			if seal.ChangedBytes != 131072 || seal.ZeroBytes != 65536 || seal.Bytes >= 131072 {
				t.Fatalf("unexpected incremental ranges %+v", seal)
			}
			if e = delta.Sync(); e != nil {
				t.Fatal(e)
			}
			// Simulate a fresh process: reopen the persisted delta and parent.
			stored, e := os.Open(delta.Name())
			if e != nil {
				t.Fatal(e)
			}
			parent, e := os.Open(parents[i].Name())
			if e != nil {
				t.Fatal(e)
			}
			result := file(fmt.Sprintf("restored-%d-%d.raw", round, i))
			got, e := incremental.Apply(ctx, parent, stored, result, header, seal)
			parent.Close()
			stored.Close()
			if e != nil {
				t.Fatal("restore", e)
			}
			full := file(fmt.Sprintf("oracle-%d-%d.raw", round, i))
			full.Truncate(disk.Bytes)
			if e = virt.CopyExport(ctx, socket, export, full); e != nil {
				t.Fatal("full oracle", e)
			}
			if got != hashFile(full) || got != hashFile(result) {
				t.Fatal("reconstructed disk differs from independent full boundary")
			}
			t.Logf("round=%d disk=%s changed=%d zero=%d stored=%d capacity=%d SHA256=%s", round, disk.Target, seal.ChangedBytes, seal.ZeroBytes, seal.Bytes, disk.Bytes, got)
			missing, e := incremental.Open(ctx, socket, export, "avm-"+model.ID(), disk.Bytes)
			if missing != nil {
				missing.Close()
			}
			if e == nil {
				t.Fatal("accepted missing bitmap")
			}
			parents[i] = result
			parentHashes[i] = got
		}
		if _, e = b.command("domjobabort", id); e != nil {
			t.Fatal(e)
		}
		for attempt := 0; attempt < 40; attempt++ {
			if client.IdleDomainJob(ctx, id) == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if e = client.IdleDomainJob(ctx, id); e != nil {
			t.Fatal(e)
		}
		parentID = point
		if round == 1 {
			// QEMU process termination and a new instance, without touching the
			// enclosing kernel or system driver. Persistent checkpoints survive.
			if _, e = b.command("destroy", id); e != nil {
				t.Fatal(e)
			}
			if _, e = b.command("start", id); e != nil {
				t.Fatal(e)
			}
		}
	}
	t.Log("INCREMENTAL_DATA_PLANE_PASS: two QCOW2 disks, full plus two dirty-bitmap deltas, explicit zeros, interrupted capture, QEMU restart and independent full-image equality")
}
