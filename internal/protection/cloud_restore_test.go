// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

type cloudListOnly struct{}

func (cloudListOnly) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	if strings.Contains(strings.Join(args, " "), "--readonly list ") {
		return nil, nil
	}
	return nil, errors.New("unexpected hypervisor action")
}

func preparedCloudFixture(t *testing.T) (*Coordinator, *externalMemory, model.Change, model.Plan) {
	t.Helper()
	c, s, ch := externalFixture(t)
	ctx := context.Background()
	p, e := c.Preview(ctx, ch)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = c.runExternal(ctx, model.Job{Plan: p}, func(string) error { return nil }); e != nil {
		t.Fatal(e)
	}
	d, _, e := externalDescribe(ctx, s, ch.Target)
	if e != nil {
		t.Fatal(e)
	}
	// Use an independently generated, viable cloud configuration. The existing
	// local set intentionally has a different XML and cannot satisfy this test.
	for i, a := range d.Manifest.Artifacts {
		if a.Role != "config" {
			continue
		}
		raw := []byte(strings.Replace(recoveryXML, ">1024<", ">65536<", 1))
		s.objects[partKey(ch.Target, i, 0)] = raw
		d.Manifest.Artifacts[i].Bytes = int64(len(raw))
		d.Manifest.Checksums[a.Name] = digestBytes(string(raw))
	}
	doc := transportBytes(d)
	s.objects[externalKey(ch.Target, "transport.json")] = doc
	s.objects[externalKey(ch.Target, "complete.json")], _ = json.Marshal(externalCompletion{1, digestBytes(string(doc))})
	c.Virt = &virt.Client{Runner: cloudListOnly{}}
	c.Unused = func(context.Context, []string) error { return nil }
	ch.Kind = cloudTestKind
	src, e := c.cloudSource(ctx, ch)
	if e != nil {
		t.Fatal(e)
	}
	defer src.store.Close()
	r, identity, _, e := c.destination(c.RestoreDirectory())
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	id := model.ID()
	testPlan := model.Plan{ID: id, Change: ch, Before: map[string]string{"sourceSet": ch.Target, "destination": c.RestoreDirectory(), "poolIdentity": identity, "storeIdentity": s.Identity(), "transport": digestBytes(string(doc)), "targetRevision": p.Before["targetRevision"], "newName": cloudName(id), "newVM": restoreUUID(id)}}
	return c, s, ch, testPlan
}

func TestCloudRestorePreflightAndFailedDownload(t *testing.T) {
	for _, problem := range []string{"space", "checksum", "partial download", "incomplete set", "wrong VM", "wrong security profile", "changed pool", "referenced file"} {
		t.Run(problem, func(t *testing.T) {
			ctx := context.Background()
			c, s, ch, p := preparedCloudFixture(t)
			writes := s.puts
			sentinel := filepath.Join(c.RestoreDirectory(), "unrelated.raw")
			if e := os.WriteFile(sentinel, []byte("keep"), 0600); e != nil {
				t.Fatal(e)
			}
			switch problem {
			case "space":
				open := c.open
				c.open = func(path string) (*Repository, error) {
					r, e := open(path)
					if e == nil {
						r.space = func(uint64) error { return errors.New("pool full") }
					}
					return r, e
				}
				if _, e := c.Preview(ctx, ch); e == nil || !strings.Contains(e.Error(), "Insufficient restore pool space") {
					t.Fatal(e)
				}
			case "checksum", "partial download", "referenced file":
				key := partKey(ch.Target, 1, 0)
				if problem == "partial download" {
					delete(s.objects, key)
				} else {
					s.objects[key] = bytes.Repeat([]byte("X"), len(s.objects[key]))
				}
				if problem == "referenced file" {
					c.Unused = func(context.Context, []string) error { return errors.New("another VM references the file") }
				}
				code, _, e := c.runCloudTest(ctx, p, func(string) error { return nil })
				if e == nil || code != "" {
					t.Fatal(code, e)
				}
				var failure cloudTestFailure
				if errors.As(e, &failure) != (problem != "referenced file") {
					t.Fatal("wrong recovery classification", e)
				}
			case "incomplete set":
				delete(s.objects, externalKey(ch.Target, "complete.json"))
				if _, e := c.Preview(ctx, ch); e == nil {
					t.Fatal("incomplete set admitted")
				}
			case "wrong VM":
				ch.VMID = restoreUUID(model.ID())
				if _, e := c.Preview(ctx, ch); e == nil {
					t.Fatal("wrong VM admitted")
				}
			case "wrong security profile":
				ch.Extra = "windows-secure"
				if _, e := c.Preview(ctx, ch); e == nil {
					t.Fatal("missing TPM accepted")
				}
			case "changed pool":
				p.Before["poolIdentity"] = "different"
				if _, _, e := c.runCloudTest(ctx, p, func(string) error { return nil }); e == nil {
					t.Fatal("pool change accepted")
				}
			}
			_, e := os.Stat(filepath.Join(c.RestoreDirectory(), cloudDirectory(p.ID)))
			if (problem != "referenced file" && !os.IsNotExist(e)) || (problem == "referenced file" && e != nil) {
				t.Fatal("unexpected cleanup outcome", e)
			}
			b, e := os.ReadFile(sentinel)
			if e != nil || string(b) != "keep" || s.puts != writes {
				t.Fatal("unrelated data changed")
			}
			r, e := c.repository(c.BackupDirectory())
			if e != nil {
				t.Fatal(e)
			}
			defer r.Close()
			if _, e = r.Verify(ctx, ch.Target); e != nil {
				t.Fatal("local backup changed", e)
			}
		})
	}
}

type cloudProofRunner struct {
	id    string
	proof map[string]any
	os    string
	calls int
}

func (s *cloudProofRunner) Run(_ context.Context, bin string, args ...string) ([]byte, error) {
	if bin != "virsh" || len(args) != 8 || args[3] != "qemu-agent-command" || args[4] != s.id {
		return nil, errors.New("unexpected guest or host command")
	}
	var request struct {
		Execute   string
		Arguments map[string]any
	}
	if err := json.Unmarshal([]byte(args[5]), &request); err != nil {
		return nil, err
	}
	s.calls++
	var result any
	switch request.Execute {
	case "guest-get-osinfo":
		result = map[string]string{"id": s.os}
	case "guest-exec":
		result = map[string]int{"pid": 12}
	case "guest-exec-status":
		if request.Arguments["pid"] != float64(12) {
			return nil, errors.New("wrong guest process")
		}
		raw, _ := json.Marshal(s.proof)
		result = map[string]any{"exited": true, "exitcode": 0, "out-data": raw}
	default:
		return nil, errors.New("unexpected agent command")
	}
	return json.Marshal(map[string]any{"return": result})
}

func TestCloudWindowsVerificationRequiresWholeGuestProof(t *testing.T) {
	for _, missing := range []string{"", "secure", "ready", "protected", "unlocked", "encrypted", "tpmProtector", "uuid", "windows"} {
		t.Run("missing_"+missing, func(t *testing.T) {
			id := restoreUUID(model.ID())
			runner := &cloudProofRunner{id: id, os: "mswindows", proof: map[string]any{"uuid": id, "secure": true, "ready": true, "protected": true, "unlocked": true, "encrypted": true, "tpmProtector": true}}
			if missing == "windows" {
				runner.os = "linux"
			} else if missing == "uuid" {
				runner.proof["uuid"] = restoreUUID(model.ID())
			} else {
				delete(runner.proof, missing)
			}
			c := Coordinator{Virt: &virt.Client{Runner: runner}}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			e := c.attestCloudGuest(ctx, id, "windows-secure")
			if (e == nil) != (missing == "") {
				t.Fatal(missing, e)
			}
			if missing == "windows" && runner.calls != 1 {
				t.Fatal("PowerShell attempted on non-Windows guest")
			}
		})
	}
}
