// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/backupcopy"
	"unraid-advanced-vm/internal/model"
)

type retentionFixture struct {
	*externalMemory
	deny, versioned bool
	failDelete      string
	deleted         []string
}

func (s *retentionFixture) Objects(_ context.Context, set string) ([]backupcopy.Object, error) {
	var objects []backupcopy.Object
	prefix := "sets/"
	if set != "" {
		prefix += set + "/"
	}
	for k, b := range s.objects {
		if strings.HasPrefix(k, prefix) {
			objects = append(objects, backupcopy.Object{Key: k, ETag: fakeTag(b), Bytes: int64(len(b))})
		}
	}
	sort.Slice(objects, func(i, j int) bool { return objects[i].Key < objects[j].Key })
	return objects, nil
}
func fakeTag(b []byte) string { return "\"" + digestBytes(string(b)) + "\"" }
func (s *retentionFixture) Unversioned(context.Context) error {
	if s.versioned {
		return errors.New("versioned")
	}
	return nil
}
func (s *retentionFixture) ProveDelete(context.Context, string) error {
	if s.deny {
		return errors.New("delete denied")
	}
	return nil
}
func (s *retentionFixture) DeleteMatch(_ context.Context, o backupcopy.Object) error {
	if o.Key == s.failDelete {
		return errors.New("connection lost")
	}
	if fakeTag(s.objects[o.Key]) != o.ETag {
		return backupcopy.ErrObjectChanged
	}
	delete(s.objects, o.Key)
	s.deleted = append(s.deleted, o.Key)
	return nil
}
func seedRetentionCopy(objects map[string][]byte, id, vm, host, mode string, age int, seal bool) {
	i := testIntent()
	i.ID = id
	i.VMID = vm
	i.Created = i.Created.Add(time.Duration(age) * time.Hour)
	i.Mode = mode
	if mode == "live-disks" {
		i.Consistency = "crash"
	}
	sums := map[string]string{}
	for n, a := range i.Artifacts {
		b := bytes.Repeat([]byte("x"), int(a.Bytes))
		sums[a.Name] = digestBytes(string(b))
		objects[partKey(id, n, 0)] = b
	}
	d := ExternalTransport{1, host, backupcopy.ChunkBytes, Manifest{Intent: i, Checksums: sums}}
	raw := transportBytes(d)
	objects[externalKey(id, "transport.json")] = raw
	if seal {
		objects[externalKey(id, "complete.json")], _ = json.Marshal(externalCompletion{1, digestBytes(string(raw))})
	}
}
func TestCloudRetentionGuards(t *testing.T) {
	for _, scenario := range []string{"success", "draft", "disabled", "failure before publication", "foreign source", "another VM", "incomplete", "missing part", "unknown dependency", "unexpected object", "restore hold", "operation hold", "versioned", "denied", "policy changed", "candidate changed", "corrupt replacement", "interrupted delete", "newest stopped backup"} {
		t.Run(scenario, func(t *testing.T) {
			c, m, ch := externalFixture(t)
			s := &retentionFixture{externalMemory: m}
			target := c.CopyTargets()[0]
			target.KeepCopies = 1
			target.AutoPrune = true
			c.CopyTargets = func() []backupcopy.Target { return []backupcopy.Target{target} }
			c.externalOpen = func(backupcopy.Target) (backupcopy.Store, error) { return s, nil }
			c.CheckIdle = func(context.Context, string) error {
				if scenario == "operation hold" {
					return errors.New("busy")
				}
				return nil
			}
			old := strings.Repeat("1", 32)
			host, vm := c.MoveHost, ch.VMID
			if scenario == "foreign source" {
				host = strings.Repeat("f", 64)
			}
			if scenario == "another VM" {
				vm = "00000000-1111-4111-8111-000000000002"
			}
			seedRetentionCopy(s.objects, old, vm, host, "stopped-full", -5, scenario != "incomplete")
			switch scenario {
			case "unknown dependency":
				s.objects[externalKey(strings.Repeat("e", 32), "transport.json")] = []byte(`{"version":2}`)
			case "unexpected object":
				s.objects[externalKey(old, "future-parent.json")] = []byte("unknown")
			case "missing part":
				delete(s.objects, partKey(old, 1, 0))
			case "versioned":
				s.versioned = true
			case "denied":
				s.deny = true
			case "disabled":
				target.AutoPrune = false
			case "failure before publication":
				s.fail = "part-001-00000000"
			case "restore hold":
				path := filepath.Join(c.BackupDirectory(), "set-"+old)
				if e := os.Mkdir(path, 0700); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(filepath.Join(path, restoreHold), []byte("hold"), 0600); e != nil {
					t.Fatal(e)
				}
			case "corrupt replacement":
				target.KeepCopies = 2
				mid := strings.Repeat("2", 32)
				seedRetentionCopy(s.objects, mid, vm, host, "stopped-full", -2, true)
				s.objects[partKey(mid, 1, 0)] = []byte("bad-data")
			case "interrupted delete":
				s.failDelete = partKey(old, 0, 0)
			case "newest stopped backup":
				// Retention of a live-only history must keep the last stopped full set.
				seedRetentionCopy(s.objects, strings.Repeat("3", 32), vm, host, "live-disks", 3, true)
				p, e := c.CloudRetention(context.Background(), target.ID, vm, nil)
				if e != nil || p.Candidates != 0 {
					t.Fatal(p, e)
				}
				return
			}
			ctx := context.Background()
			if scenario == "draft" {
				n := 0
				before := len(s.objects)
				r, e := c.CloudRetention(ctx, target.ID, "", &n)
				if e != nil || r.Keep != 0 || r.Blocked == "" || len(s.objects) != before || target.KeepCopies != 1 {
					t.Fatal(r, e)
				}
				return
			}
			p, e := c.Preview(ctx, ch)
			if e != nil {
				t.Fatal(e)
			}
			job := model.Job{ID: model.ID(), Plan: p}
			code, msg, e := c.RunWorkflow(ctx, job, func(stage string) error {
				if stage == "external_retire_"+old {
					if scenario == "policy changed" {
						target.AutoPrune = false
					}
					if scenario == "candidate changed" {
						s.objects[partKey(old, 1, 0)] = []byte("new-data")
					}
				}
				return nil
			})
			switch scenario {
			case "success":
				if e != nil || code != "BACKUP_COPIED" || len(s.deleted) != 4 || s.deleted[0] != externalKey(old, "complete.json") || s.deleted[3] != externalKey(old, "transport.json") {
					t.Fatal(code, msg, s.deleted, e)
				}
			case "failure before publication":
				if e == nil || len(s.deleted) > 0 {
					t.Fatal(code, e)
				}
			case "interrupted delete":
				if code != "CLOUD_RETENTION_PARTIAL" || e == nil || len(s.deleted) != 1 {
					t.Fatal(code, e)
				}
				job.Stage = "external_retire_" + old
				view, e := c.InspectWorkflow(ctx, job)
				if e != nil || view["outcomes"].(map[string]string)["candidateState"] != "incomplete" {
					t.Fatal(view, e)
				}
			default:
				if e != nil || code != "BACKUP_COPIED" || len(s.deleted) > 0 {
					t.Fatal(code, msg, e, s.deleted)
				}
			}
			if scenario != "failure before publication" {
				d, state, e := externalDescribe(ctx, s, ch.Target)
				if e != nil || state != "completed" || d.Manifest.ID != ch.Target {
					t.Fatal("lost replacement", state, e)
				}
			}
		})
	}
}
