// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"unraid-advanced-vm/internal/backupcopy"
	"unraid-advanced-vm/internal/model"
)

type externalMemory struct {
	mu                sync.Mutex
	objects           map[string][]byte
	puts              int
	fail              string
	ignoreConditional bool
}

func (m *externalMemory) Identity() string { return "memory-test-destination" }
func (m *externalMemory) Check() error     { return nil }
func (m *externalMemory) Close() error     { return nil }
func (m *externalMemory) Open(_ context.Context, key string) (io.ReadCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.objects[key]
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(bytes.Clone(b))), nil
}
func (m *externalMemory) Put(_ context.Context, key string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.HasSuffix(key, m.fail) && m.fail != "" {
		return errors.New("injected disconnect")
	}
	if _, exists := m.objects[key]; exists && !m.ignoreConditional {
		return backupcopy.ErrExists
	}
	m.objects[key] = bytes.Clone(data)
	m.puts++
	return nil
}
func (m *externalMemory) ListSets(context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := map[string]bool{}
	for k := range m.objects {
		parts := strings.Split(k, "/")
		if len(parts) == 3 && parts[0] == "sets" {
			seen[parts[1]] = true
		}
	}
	out := []string{}
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}
func externalFixture(t *testing.T) (*Coordinator, *externalMemory, model.Change) {
	c, _, _ := restoreFixture(t)
	c.MoveHost = strings.Repeat("1", 64)
	target := backupcopy.Target{ID: strings.Repeat("c", 32), Name: "Cloud test", Kind: "s3", Endpoint: "https://s3.example.test", Region: "us-east-1", Bucket: "backups", Prefix: "avm"}
	store := &externalMemory{objects: map[string][]byte{}}
	c.CopyTargets = func() []backupcopy.Target { return []backupcopy.Target{target} }
	c.externalOpen = func(backupcopy.Target) (backupcopy.Store, error) { return store, nil }
	return c, store, model.Change{Kind: "backup.copy", Mode: "external", VMID: testIntent().VMID, Target: testIntent().ID, Value: target.ID}
}
func TestExternalCopyRetrieveAndDurableTask(t *testing.T) {
	c, store, ch := externalFixture(t)
	ctx := context.Background()
	engine, journal := verificationEngine(t, c)
	p, e := engine.Preview(ctx, ch)
	if e != nil {
		t.Fatal(e)
	}
	job, e := engine.Submit(ctx, p.ID, p.ID)
	if e != nil {
		t.Fatal(e)
	}
	job = waitVerification(t, journal, job.ID)
	if job.State != "succeeded" || job.Code != "BACKUP_COPIED" {
		t.Fatal(job)
	}
	inv, e := c.ExternalInventory(ctx, ch.Value, ch.VMID, "")
	if e != nil || len(inv.Sets) != 1 || inv.Sets[0].Status != "completed" {
		t.Fatal(inv, e)
	}
	source := c.BackupDirectory()
	local := t.TempDir()
	c.BackupDirectory = func() string { return local }
	ch.Kind = "backup.retrieve"
	p, e = c.Preview(ctx, ch)
	if e != nil {
		t.Fatal(e)
	}
	code, _, e := c.runExternal(ctx, model.Job{Plan: p}, func(string) error { return nil })
	if e != nil || code != "BACKUP_RETRIEVED" {
		t.Fatal(code, e)
	}
	r, e := c.repository(local)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	if _, e = r.Verify(ctx, ch.Target); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"config.xml", "disk-0.raw"} {
		a, _ := os.ReadFile(filepath.Join(source, "set-"+ch.Target, name))
		b, _ := os.ReadFile(filepath.Join(local, "set-"+ch.Target, name))
		if !bytes.Equal(a, b) {
			t.Fatal(name)
		}
	}
	if !bytes.Contains(store.objects[externalKey(ch.Target, "transport.json")], []byte(ch.VMID)) {
		t.Fatal("identity lost")
	}
}
func TestExternalCopyResumesAndNeverPublishesCorruptSets(t *testing.T) {
	for _, scenario := range []string{"disconnect", "corrupt", "unsupported conditional writes"} {
		t.Run(scenario, func(t *testing.T) {
			c, s, ch := externalFixture(t)
			ctx := context.Background()
			p, e := c.Preview(ctx, ch)
			if e != nil {
				t.Fatal(e)
			}
			switch scenario {
			case "disconnect":
				s.fail = "part-001-00000000"
			case "corrupt":
				s.objects[partKey(ch.Target, 1, 0)] = []byte("bad-data")
			case "unsupported conditional writes":
				s.ignoreConditional = true
			}
			if _, _, e = c.runExternal(ctx, model.Job{Plan: p}, func(string) error { return nil }); e == nil {
				t.Fatal("failure ignored")
			}
			if _, exists := s.objects[externalKey(ch.Target, "complete.json")]; exists {
				t.Fatal("incomplete copy published")
			}
			if scenario == "unsupported conditional writes" {
				if _, exists := s.objects[externalKey(ch.Target, "transport.json")]; exists {
					t.Fatal("payload sent before capability check")
				}
				return
			}
			inspection, e := c.inspectExternal(ctx, model.Job{Plan: p})
			if e != nil || inspection["copyState"] != "incomplete" {
				t.Fatal(inspection, e)
			}
			if scenario == "disconnect" {
				s.fail = ""
				original := bytes.Clone(s.objects[partKey(ch.Target, 0, 0)])
				p, e = c.Preview(ctx, ch)
				if e != nil {
					t.Fatal(e)
				}
				if _, _, e = c.runExternal(ctx, model.Job{Plan: p}, func(string) error { return nil }); e != nil {
					t.Fatal(e)
				}
				if !bytes.Equal(original, s.objects[partKey(ch.Target, 0, 0)]) {
					t.Fatal("completed part changed")
				}
			}
		})
	}
}
func TestRetrievalRejectsCorruptChunkAndPreservesPartial(t *testing.T) {
	c, s, ch := externalFixture(t)
	ctx := context.Background()
	p, e := c.Preview(ctx, ch)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = c.runExternal(ctx, model.Job{Plan: p}, func(string) error { return nil }); e != nil {
		t.Fatal(e)
	}
	s.objects[partKey(ch.Target, 1, 0)] = []byte("bad-data")
	local := t.TempDir()
	c.BackupDirectory = func() string { return local }
	ch.Kind = "backup.retrieve"
	p, e = c.Preview(ctx, ch)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = c.runExternal(ctx, model.Job{Plan: p}, func(string) error { return nil }); e == nil {
		t.Fatal("corrupt external backup retrieved")
	}
	if _, e = os.Stat(filepath.Join(local, "set-"+ch.Target, "complete.json")); !os.IsNotExist(e) {
		t.Fatal("corrupt recovery published")
	}
	if _, e = os.Stat(filepath.Join(local, "set-"+ch.Target, "config.xml")); e != nil {
		t.Fatal("partial verified file lost")
	}
}
