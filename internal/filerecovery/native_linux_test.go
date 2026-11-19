// SPDX-License-Identifier: GPL-2.0-only
package filerecovery

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNativeHelper(t *testing.T) {
	if os.Getenv("AVM_FILE_KERNEL_TEST") != "1" {
		t.Skip("isolated kernel only")
	}
	if _, e := os.Stat("/lab/native-guard"); e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	run := func(name string, args ...string) {
		t.Helper()
		b, e := exec.CommandContext(ctx, name, args...).CombinedOutput()
		if e != nil {
			t.Fatalf("%s %v: %s", name, e, b)
		}
	}
	content := bytes.Repeat([]byte("recover original content — Nederlands\n"), 40000)
	input := filepath.Join(dir, "input")
	if e := os.WriteFile(input, content, 0600); e != nil {
		t.Fatal(e)
	}
	create := func(p string, n int64) {
		f, e := os.Create(p)
		if e != nil {
			t.Fatal(e)
		}
		if e = f.Truncate(n); e != nil {
			t.Fatal(e)
		}
		f.Close()
	}
	ext := filepath.Join(dir, "ext4.raw")
	create(ext, 64<<20)
	run("/sbin/mkfs.ext4", "-q", "-F", ext)
	run("/sbin/debugfs", "-w", "-R", "write "+input+" /bewijs.txt", ext)
	run("/sbin/debugfs", "-w", "-R", "symlink /unsafe /etc/shadow", ext)
	run("/sbin/debugfs", "-w", "-R", "mkdir /documents", ext)
	run("/sbin/debugfs", "-w", "-R", "mkdir /documents/nested", ext)
	run("/sbin/debugfs", "-w", "-R", "write "+input+" /documents/nested/bewijs-ë", ext)
	t.Run("recursive-archive", func(t *testing.T) {
		f, err := os.Open(ext)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		var got bytes.Buffer
		reply, err := Run(ctx, f, "raw", Request{Version, "archive", "vda", "documents"}, &got)
		if err != nil || reply.File == nil || reply.File.Name != "documents.tar" || int64(got.Len()) != reply.File.Bytes {
			t.Fatal(reply, err)
		}
		reader := tar.NewReader(&got)
		for _, name := range []string{"documents/", "documents/nested/", "documents/nested/bewijs-ë"} {
			h, err := reader.Next()
			if err != nil || h.Name != name {
				t.Fatal(h, err)
			}
		}
		data, err := io.ReadAll(reader)
		if err != nil || !bytes.Equal(data, content) {
			t.Fatal("recovered content differs", err)
		}
		if _, err = reader.Next(); err != io.EOF {
			t.Fatal(err)
		}
	})
	ntfs := filepath.Join(dir, "ntfs.raw")
	create(ntfs, 64<<20)
	run("/sbin/mkntfs", "-F", "-Q", ntfs)
	run("/sbin/ntfscp", ntfs, input, "/bewijs.txt")
	disk := filepath.Join(dir, "partitioned.raw")
	create(disk, 65<<20)
	f, e := os.OpenFile(disk, os.O_RDWR, 0)
	if e != nil {
		t.Fatal(e)
	}
	mbr := make([]byte, 512)
	mbr[450] = 7
	binary.LittleEndian.PutUint32(mbr[454:], 2048)
	binary.LittleEndian.PutUint32(mbr[458:], 64<<20/512)
	mbr[510] = 0x55
	mbr[511] = 0xaa
	f.Write(mbr)
	f.Seek(1<<20, 0)
	part, _ := os.Open(ntfs)
	io.Copy(f, part)
	part.Close()
	f.Close()
	qcow := filepath.Join(dir, "ntfs.qcow2")
	run("/usr/bin/qemu-img", "convert", "-f", "raw", "-O", "qcow2", disk, qcow)
	for _, tt := range []struct{ path, format, volume, fs string }{{ext, "raw", "vda", "ext4"}, {qcow, "qcow2", "vda1", "ntfs3"}} {
		t.Run(tt.fs, func(t *testing.T) {
			raw, _ := os.ReadFile(tt.path)
			before := sha256.Sum256(raw)
			file, e := os.Open(tt.path)
			if e != nil {
				t.Fatal(e)
			}
			defer file.Close()
			invoke := func(q Request, w io.Writer) Reply {
				t.Helper()
				r, e := Run(ctx, file, tt.format, q, w)
				if e != nil {
					t.Fatal(e)
				}
				return r
			}
			r := invoke(Request{Version: 1, Operation: "volumes"}, nil)
			found := false
			for _, v := range r.Volumes {
				if v.Name == tt.volume && v.Filesystem == tt.fs && v.Blocked == "" {
					found = true
				}
			}
			if !found {
				t.Fatalf("volumes %+v", r)
			}
			r = invoke(Request{1, "list", tt.volume, "."}, nil)
			t.Logf("%s listing %+v", tt.fs, r.Entries)
			var output bytes.Buffer
			r = invoke(Request{1, "export", tt.volume, "bewijs.txt"}, &output)
			if !bytes.Equal(output.Bytes(), content) {
				t.Fatal("content mismatch")
			}
			t.Log("verified SHA256", r.SHA256)
			if tt.fs == "ext4" {
				if _, e := Run(ctx, file, tt.format, Request{1, "export", tt.volume, "unsafe"}, io.Discard); e == nil {
					t.Fatal("symlink allowed")
				}
			}
			interrupt, stop := context.WithCancel(ctx)
			_, e = Run(interrupt, file, tt.format, Request{1, "export", tt.volume, "bewijs.txt"}, cancelWriter{stop})
			stop()
			if e == nil {
				t.Fatal("interruption succeeded")
			}
			after, _ := os.ReadFile(tt.path)
			if sha256.Sum256(after) != before {
				t.Fatal("backup changed")
			}
		})
	}
	checkParentDeath(t, ctx, ext)
	encrypted := filepath.Join(dir, "encrypted.raw")
	b := make([]byte, 2<<20)
	copy(b[3:], "-FVE-FS-")
	os.WriteFile(encrypted, b, 0600)
	ef, _ := os.Open(encrypted)
	defer ef.Close()
	r, e := Run(ctx, ef, "raw", Request{Version: 1, Operation: "volumes"}, nil)
	if e != nil || len(r.Volumes) != 1 || r.Volumes[0].Blocked == "" {
		t.Fatalf("BitLocker %v %+v", e, r)
	}
}

type cancelWriter struct{ cancel context.CancelFunc }

func (c cancelWriter) Write(p []byte) (int, error) {
	c.cancel()
	return 0, fmt.Errorf("injected interruption")
}

func TestCrashChild(t *testing.T) {
	p := os.Getenv("AVM_FILE_CRASH_SOURCE")
	if p == "" {
		t.Skip("child only")
	}
	if os.Getenv("AVM_FILE_KERNEL_TEST") != "1" {
		t.Fatal("isolated kernel required")
	}
	if _, e := os.Stat("/lab/native-guard"); e != nil {
		t.Fatal(e)
	}
	f, e := os.Open(p)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	_, e = Run(context.Background(), f, "raw", Request{1, "export", "vda", "bewijs.txt"}, crashGate{p + ".ready"})
	t.Fatal("parent was not killed", e)
}

type crashGate struct{ marker string }

func (w crashGate) Write(b []byte) (int, error) {
	if e := os.WriteFile(w.marker, []byte("export reached"), 0600); e != nil {
		return 0, e
	}
	select {}
}
func checkParentDeath(t *testing.T, ctx context.Context, source string) {
	t.Helper()
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	child := exec.CommandContext(ctx, exe, "-test.run=^TestCrashChild$", "-test.timeout=2m")
	child.Env = append(os.Environ(), "AVM_FILE_CRASH_SOURCE="+source)
	var log bytes.Buffer
	child.Stdout = &log
	child.Stderr = &log
	if e = child.Start(); e != nil {
		t.Fatal(e)
	}
	defer child.Process.Kill()
	ready := false
	for until := time.Now().Add(50 * time.Second); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
		if _, e := os.Stat(source + ".ready"); e == nil {
			ready = true
			break
		}
	}
	if !ready {
		child.Process.Kill()
		child.Wait()
		t.Fatal("export did not reach crash point", log.String())
	}
	var pidDir string
	paths, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, p := range paths {
		b, _ := os.ReadFile(p)
		if bytes.Contains(b, []byte("\x00avm-file-recovery\x00")) {
			pidDir = filepath.Dir(p)
			break
		}
	}
	if pidDir == "" {
		t.Fatal("helper process missing")
	}
	status, _ := os.ReadFile(pidDir + "/status")
	if !bytes.Contains(status, []byte("Uid:\t65534\t65534\t65534\t65534")) || !bytes.Contains(status, []byte("CapEff:\t0000000000000000")) || !bytes.Contains(status, []byte("Seccomp:\t2")) {
		t.Fatalf("helper privilege boundary invalid: %s", status)
	}
	root, e := os.Readlink(pidDir + "/root")
	if e != nil || !strings.HasSuffix(root, "/jail") {
		t.Fatal("helper chroot unavailable", root, e)
	}
	child.Process.Kill()
	child.Wait()
	dead := false
	for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
		b, e := os.ReadFile(pidDir + "/stat")
		if os.IsNotExist(e) || bytes.Contains(b, []byte(") Z ")) {
			dead = true
			break
		}
	}
	if !dead {
		t.Fatal("helper survived parent death")
	}
	f, e := os.Open(source)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if _, e = Run(ctx, f, "raw", Request{Version: 1, Operation: "volumes"}, nil); e != nil {
		t.Fatal("owned lock was not released after crash", e)
	}
	t.Log("Parent SIGKILL terminated the unprivileged, chrooted, seccomp-filtered helper. A fresh inspection acquired the lock.")
}

func TestFolderArchiveRejectsUnsafeMembersBeforePublishing(t *testing.T) {
	for _, member := range []string{"symlink", "CON", "x:stream", "trail."} {
		t.Run(member, func(t *testing.T) {
			base := t.TempDir()
			dir := filepath.Join(base, "folder")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			p := filepath.Join(dir, member)
			var e error
			if member == "symlink" {
				e = os.Symlink("../outside", p)
			} else {
				e = os.WriteFile(p, []byte("test"), 0600)
			}
			if e != nil {
				t.Fatal(e)
			}
			root, e := os.OpenRoot(base)
			if e != nil {
				t.Fatal(e)
			}
			defer root.Close()
			var output bytes.Buffer
			if e = exportArchive(&output, root, "folder"); e == nil || output.Len() != 0 {
				t.Fatal("unsafe archive published", e)
			}
		})
	}
}
