// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unraid-advanced-vm/internal/backupcopy"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/transfer"
)

// Opt-in tests run only inside the disposable outer kernel, never the owner's host.
func TestNativeExternalTransports(t *testing.T) {
	if os.Getenv("AVM_EXTERNAL_KERNEL_TEST") != "1" {
		t.Skip("requires isolated test kernel")
	}
	guard, e := os.ReadFile("/lab/native-guard")
	if e != nil || string(guard) != "avm-nas-s3-isolated\n" {
		t.Fatal("missing kernel guard")
	}
	if os.Geteuid() != 0 {
		t.Fatal("native tests require the isolated kernel root")
	}
	ctx := context.Background()
	for _, kind := range []string{"nas", "s3"} {
		t.Run(kind, func(t *testing.T) {
			base := "/mnt/ssd-pool/" + kind
			for _, n := range []string{"source", "state", "retrieved"} {
				if e = os.MkdirAll(filepath.Join(base, n), 0700); e != nil {
					t.Fatal(e)
				}
			}
			target := backupcopy.Target{ID: model.ID(), Name: "Isolated " + kind, Kind: kind}
			var mu sync.Mutex
			objects := map[string][]byte{}
			rejectPart := false
			var wireUp, wireDown int64
			if kind == "nas" {
				target.Path = "/mnt/remotes/nas/backup"
			} else {
				server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					mu.Lock()
					defer mu.Unlock()
					if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=isolated-test/") {
						w.WriteHeader(403)
						return
					}
					if r.URL.Query().Get("list-type") == "2" {
						if strings.HasSuffix(r.URL.Query().Get("prefix"), "/chains/") {
							fmt.Fprint(w, "<ListBucketResult><IsTruncated>false</IsTruncated>")
							for k := range objects {
								if strings.HasPrefix(k, "/native-backups/"+r.URL.Query().Get("prefix")) && strings.HasSuffix(k, "/complete.json") {
									fmt.Fprintf(w, "<CommonPrefixes><Prefix>%s</Prefix></CommonPrefixes>", strings.TrimSuffix(strings.TrimPrefix(k, "/native-backups/"), "complete.json"))
								}
							}
							fmt.Fprint(w, "</ListBucketResult>")
							return
						}
						fmt.Fprintf(w, `<ListBucketResult><IsTruncated>false</IsTruncated><CommonPrefixes><Prefix>avm/sets/%s/</Prefix></CommonPrefixes></ListBucketResult>`, strings.Repeat("a", 32))
						return
					}
					if r.Method == "PUT" {
						if r.Header.Get("If-None-Match") != "*" {
							w.WriteHeader(400)
							return
						}
						if _, ok := objects[r.URL.Path]; ok {
							w.WriteHeader(412)
							return
						}
						if rejectPart && strings.HasSuffix(r.URL.Path, "part-001-00000001") {
							w.WriteHeader(503)
							return
						}
						b, e := io.ReadAll(io.LimitReader(r.Body, backupcopy.ChunkBytes+1))
						if e != nil || len(b) > backupcopy.ChunkBytes {
							w.WriteHeader(400)
							return
						}
						if strings.Contains(r.URL.Path, "/part-") {
							wireUp += int64(len(b))
						}
						objects[r.URL.Path] = b
						return
					}
					b, ok := objects[r.URL.Path]
					if !ok {
						w.WriteHeader(404)
						return
					}
					if strings.Contains(r.URL.Path, "/part-") {
						wireDown += int64(len(b))
					}
					w.Write(b)
				}))
				defer server.Close()
				cert := filepath.Join(base, "test-ca.pem")
				if e = os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); e != nil {
					t.Fatal(e)
				}
				t.Setenv("SSL_CERT_FILE", cert)
				target.Endpoint = server.URL
				target.Region = "us-east-1"
				target.Bucket = "native-backups"
				target.Prefix = "avm"
				target.ServerEncryption = true
				creds := backupcopy.Credentials{AccessKey: "isolated-test", SecretKey: "isolated-secret-never-real", TargetRevision: backupcopy.Revision(target)}
				if e = backupcopy.SaveCredentials(base+"/state", target, creds); e != nil {
					t.Fatal(e)
				}
				if _, e = backupcopy.ReadCredentials(base+"/state", target); e != nil {
					t.Fatal(e)
				}
				changed := target
				changed.Endpoint = "https://changed.example.test"
				if _, e = backupcopy.ReadCredentials(base+"/state", changed); e == nil {
					t.Fatal("credential reuse after endpoint change")
				}
				secret := base + "/state/s3-copy-" + target.ID + ".json"
				os.Chmod(secret, 0644)
				if _, e = backupcopy.ReadCredentials(base+"/state", target); e == nil {
					t.Fatal("public secret file accepted")
				}
				os.Chmod(secret, 0600)
			}
			if kind == "s3" {
				c, source, points, want := incrementalFixture(t)
				defer source.Close()
				c.StateDirectory = func() string { return base + "/state" }
				c.MoveHost = strings.Repeat("2", 64)
				enc := target
				recovery := sha256.Sum256([]byte("disposable recovery key"))
				enc.ClientKeyID = fmt.Sprintf("%x", sha256.Sum256(recovery[:]))
				enc.ID = model.ID()
				cred := backupcopy.Credentials{AccessKey: "isolated-test", SecretKey: "isolated-secret-never-real", RecoveryKey: fmt.Sprintf("%x", recovery), TargetRevision: backupcopy.Revision(enc)}
				if err := backupcopy.SaveCredentials(base+"/state", enc, cred); err != nil {
					t.Fatal(err)
				}
				c.CopyTargets = func() []backupcopy.Target { return []backupcopy.Target{enc} }
				ch := model.Change{Kind: copyChain, Mode: "external", VMID: points[1].Point.VMID, Target: points[1].Point.ID, Value: enc.ID}
				runPoint := func() model.Plan {
					p, err := c.Preview(ctx, ch)
					if err != nil {
						t.Fatal(err)
					}
					_, _, err = c.RunWorkflow(ctx, model.Job{ID: model.ID(), Plan: p}, func(string) error { return nil })
					if err != nil {
						t.Fatal(err)
					}
					return p
				}
				runPoint()
				inv, err := c.ExternalChains(ctx, enc.ID, ch.VMID, "")
				if err != nil || len(inv.Sets) != 2 {
					t.Fatal(inv, err)
				}
				mu.Lock()
				for k, b := range objects {
					if strings.Contains(k, "/sealed-v1/") && (!bytes.HasPrefix(b, []byte("AVMS3E01")) || bytes.Contains(b, []byte("Incremental fixture"))) {
						t.Fatal("plaintext in encrypted S3 target")
					}
				}
				mu.Unlock()
				empty := t.TempDir()
				c.BackupDirectory = func() string { return empty }
				ch.Kind = retrieveChain
				got, err := os.ReadFile(filepath.Join(empty, "set-"+runPoint().ID, "disk-00.raw"))
				if err != nil || !bytes.Equal(got, want) {
					t.Fatal("S3 chain reconstruction failed", err)
				}
				mu.Lock()
				wireUp = 0
				wireDown = 0
				mu.Unlock()
				t.Log("S3_ENCRYPTED_CHAIN_COLD_RECOVERY_PASS")
			}
			r, e := OpenRepository(base + "/source")
			if e != nil {
				t.Fatal(e)
			}
			defer r.Close()
			payload := bytes.Repeat([]byte("checksummed-disk-content"), backupcopy.ChunkBytes/23+93)
			i := testIntent()
			i.Artifacts[0].Bytes = int64(len(recoveryXML))
			i.Artifacts[1].Bytes = int64(len(payload))
			i.Artifacts = append(i.Artifacts, ArtifactSpec{Name: "nvram.bin", Role: "nvram", Bytes: 14}, ArtifactSpec{Name: "tpm.bin", Role: "tpm", Bytes: 12})
			stage, e := r.Begin(i)
			if e != nil {
				t.Fatal(e)
			}
			for name, b := range map[string][]byte{"config.xml": []byte(recoveryXML), "disk-0.raw": payload, "nvram.bin": []byte("firmware-state"), "tpm.bin": []byte("tpm-fixture!")} {
				if e = stage.WriteArtifact(ctx, name, bytes.NewReader(b)); e != nil {
					t.Fatal(e)
				}
			}
			if _, e = stage.Publish(ctx); e != nil {
				t.Fatal(e)
			}
			stage.Close()
			c := &Coordinator{MoveHost: strings.Repeat("1", 64), CopyTargets: func() []backupcopy.Target { return []backupcopy.Target{target} }, StateDirectory: func() string { return base + "/state" }, BackupDirectory: func() string { return base + "/source" }}
			if kind == "s3" {
				c.Transfers = &transfer.Manager{}
				c.Transfers.Configure(map[string]transfer.Policy{target.ID: {KiB: 16384}})
			}
			if err := c.TestCopyDestination(ctx, "copy-external", target.ID); err != nil {
				t.Fatal("destination read-back test", err)
			}
			ch := model.Change{Kind: "backup.copy", Mode: "external", VMID: i.VMID, Target: i.ID, Value: target.ID}
			run := func() (string, error) {
				p, e := c.Preview(ctx, ch)
				if e != nil {
					return "", e
				}
				id := model.ID()
				mu.Lock()
				up, down := wireUp, wireDown
				mu.Unlock()
				started := time.Now()
				code, _, e := c.RunWorkflow(ctx, model.Job{ID: id, Plan: p}, func(string) error { return nil })
				if kind == "s3" {
					s := c.Transfers.Snapshot(id)
					if s == nil || s.Done > s.Total {
						t.Fatal("missing or invalid transfer measurement", s)
					}
					if e == nil {
						mu.Lock()
						sent, received := wireUp-up, wireDown-down
						mu.Unlock()
						if s.Sent != sent || s.Received != received || s.Verified != s.Total || s.Done != s.Total {
							t.Fatal("observed and measured bytes differ", s, sent, received)
						}
						if code == "BACKUP_COPIED" && (s.Sent == 0 || s.Sent >= s.Total-backupcopy.ChunkBytes+1 || s.Received != 2*s.Total) {
							t.Fatal("resumed chunk counted incorrectly", s)
						}
						if code == "BACKUP_RETRIEVED" && (s.Sent != 0 || s.Received != s.Total) {
							t.Fatal("wrong download bytes", s)
						}
						if float64(sent+received)/time.Since(started).Seconds() > 1.02*16384*1024 {
							t.Fatal("destination limit exceeded")
						}
						t.Logf("%s sent=%d received=%d verified=%d elapsed=%.2fs", code, sent, received, s.Verified, time.Since(started).Seconds())
					} else {
						t.Logf("interrupted sent=%d received=%d verified=%d", s.Sent, s.Received, s.Verified)
					}
				}
				return code, e
			}
			if kind == "s3" {
				mu.Lock()
				rejectPart = true
				mu.Unlock()
				if _, e = run(); e == nil {
					t.Fatal("interruption not detected")
				}
				mu.Lock()
				if _, ok := objects["/native-backups/avm/sets/"+i.ID+"/complete.json"]; ok {
					t.Fatal("partial published")
				}
				rejectPart = false
				mu.Unlock()
			}
			if code, e := run(); e != nil || code != "BACKUP_COPIED" {
				t.Fatal(code, e)
			}
			inv, e := c.ExternalInventory(ctx, target.ID, i.VMID, "")
			if e != nil || len(inv.Sets) != 1 || inv.Sets[0].Status != "completed" {
				t.Fatal(inv, e)
			}
			ch.Kind = "backup.retrieve"
			c.BackupDirectory = func() string { return base + "/retrieved" }
			if code, e := run(); e != nil || code != "BACKUP_RETRIEVED" {
				t.Fatal(code, e)
			}
			out, e := OpenRepository(base + "/retrieved")
			if e != nil {
				t.Fatal(e)
			}
			defer out.Close()
			if _, e = out.Verify(ctx, i.ID); e != nil {
				t.Fatal(e)
			}
			for _, a := range i.Artifacts {
				original, e := os.ReadFile(filepath.Join(base, "source", "set-"+i.ID, a.Name))
				if e != nil {
					t.Fatal(e)
				}
				copied, e := os.ReadFile(filepath.Join(base, "retrieved", "set-"+i.ID, a.Name))
				if e != nil || !bytes.Equal(original, copied) {
					t.Fatal("artifact differs", a.Name, e)
				}
			}
			if kind == "nas" {
				pinned, e := backupcopy.OpenNAS(target)
				if e != nil {
					t.Fatal(e)
				}
				defer pinned.Close()
				if b, e := exec.Command("umount", "-l", "/mnt/remotes/nas").CombinedOutput(); e != nil {
					t.Fatal(string(b), e)
				}
				if pinned.Check() == nil {
					t.Fatal("lost network mount not detected")
				}
				if _, e = backupcopy.OpenNAS(target); e == nil {
					t.Fatal("local fallback accepted")
				}
				if _, e = os.Stat("/mnt/remotes/nas/backup"); !os.IsNotExist(e) {
					t.Fatal("local fallback directory exists", e)
				}
			}
			t.Logf("%s round-trip verified: %d-byte multi-chunk disk, XML, NVRAM, TPM, preserved UUID", kind, len(payload))
		})
	}
}
