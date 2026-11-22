// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
	"unraid-advanced-vm/internal/backupcopy"
	"unraid-advanced-vm/internal/config"
	"unraid-advanced-vm/internal/host"
	"unraid-advanced-vm/internal/model"
)

// A real packaged daemon talks signed HTTPS to a loopback S3 fixture in an
// isolated Unraid kernel. The fixture has no route or production credentials.
func TestNativeCloudRetention(t *testing.T) {
	if os.Getenv("AVM_EXTERNAL_KERNEL_TEST") != "1" {
		t.Skip("requires isolated test kernel")
	}
	guard, err := os.ReadFile("/lab/native-guard")
	if err != nil || string(guard) != "avm-nas-s3-isolated\n" {
		t.Fatal("missing kernel guard")
	}
	base := "/mnt/ssd-pool/retention"
	state, source := base+"/state", base+"/backups"
	for _, d := range []string{state, source} {
		if err = os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	namespace := "archive"
	encrypted := os.Getenv("AVM_ENCRYPTED_RETENTION_TEST") == "1"
	recovery := sha256.Sum256([]byte("isolated fixture encryption key"))
	keyID := fmt.Sprintf("%x", sha256.Sum256(recovery[:]))
	if encrypted {
		namespace += "/sealed-v1/" + keyID
	}
	objs := map[string][]byte{}
	var mu sync.Mutex
	ignoreMatch, denySets, versioned := false, false, false
	var deletes []string
	versionCalls := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=isolated-test/") {
			http.Error(w, "auth", 403)
			return
		}
		q := r.URL.Query()
		if q.Has("versioning") {
			versionCalls++
			if versioned {
				fmt.Fprint(w, "<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>")
			} else {
				fmt.Fprint(w, "<VersioningConfiguration/>")
			}
			return
		}
		if q.Get("list-type") == "2" {
			type item struct {
				Key  string
				ETag string
				Size int
			}
			list := struct {
				XMLName xml.Name `xml:"ListBucketResult"`
				More    bool     `xml:"IsTruncated"`
				Next    string   `xml:"NextContinuationToken,omitempty"`
				Items   []item   `xml:"Contents"`
			}{}
			keys := []string{}
			prefix := q.Get("prefix")
			for k := range objs {
				if strings.HasPrefix(namespace+"/"+k, prefix) && k > q.Get("continuation-token") {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			if len(keys) > 7 {
				keys = keys[:7]
				list.More = true
				list.Next = keys[6]
			}
			for _, k := range keys {
				list.Items = append(list.Items, item{namespace + "/" + k, fakeTag(objs[k]), len(objs[k])})
			}
			_ = xml.NewEncoder(w).Encode(list)
			return
		}
		key, ok := strings.CutPrefix(r.URL.Path, "/native-backups/"+namespace+"/")
		if !ok {
			w.WriteHeader(404)
			return
		}
		data, exists := objs[key]
		switch r.Method {
		case "GET":
			if !exists {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("ETag", fakeTag(data))
			_, _ = w.Write(data)
		case "PUT":
			if r.Header.Get("If-None-Match") != "*" || exists {
				w.WriteHeader(412)
				return
			}
			b, e := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			if e != nil {
				w.WriteHeader(400)
				return
			}
			objs[key] = b
		case "DELETE":
			if denySets && strings.HasPrefix(key, "sets/") {
				w.WriteHeader(403)
				return
			}
			if !strings.Contains(r.Header.Get("Authorization"), "if-match") {
				w.WriteHeader(403)
				return
			}
			if !exists {
				w.WriteHeader(404)
				return
			}
			if !ignoreMatch && r.Header.Get("If-Match") != fakeTag(data) {
				w.WriteHeader(412)
				return
			}
			delete(objs, key)
			deletes = append(deletes, key)
			w.WriteHeader(204)
		default:
			w.WriteHeader(405)
		}
	}))
	defer server.Close()
	ca := base + "/ca.pem"
	if err = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.StateDirectory = state
	cfg.BackupDirectory = source
	cfg.AllowChanges = true
	cfg.Monitoring = false
	cfg.Logging = false
	target := backupcopy.Target{ID: model.ID(), Name: "Test archive", Kind: "s3", Endpoint: server.URL, Region: "us-east-1", Bucket: "native-backups", Prefix: "archive", KeepCopies: 1}
	if encrypted {
		target.ClientKeyID = keyID
	}
	cfg.BackupTargets = []backupcopy.Target{target}
	creds := backupcopy.Credentials{AccessKey: "isolated-test", SecretKey: "synthetic-local-fixture", TargetRevision: backupcopy.Revision(target)}
	if encrypted {
		creds.RecoveryKey = fmt.Sprintf("%x", recovery)
		t.Setenv("SSL_CERT_FILE", ca)
	}
	if err = backupcopy.SaveCredentials(state, target, creds); err != nil {
		t.Fatal(err)
	}
	configFile := base + "/settings.json"
	raw, _ := json.Marshal(cfg)
	if err = os.WriteFile(configFile, raw, 0600); err != nil {
		t.Fatal(err)
	}
	repo, err := OpenRepository(source)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	i := testIntent()
	stage, err := repo.Begin(i)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range i.Artifacts {
		if e := stage.WriteArtifact(ctx, a.Name, bytes.NewReader(bytes.Repeat([]byte("n"), int(a.Bytes)))); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := stage.Publish(ctx); e != nil {
		t.Fatal(e)
	}
	stage.Close()
	hostID := host.ID()
	if !digest.MatchString(hostID) {
		t.Fatal("missing simulator host identity")
	}
	old, mid, other, incomplete := strings.Repeat("1", 32), strings.Repeat("2", 32), strings.Repeat("3", 32), strings.Repeat("4", 32)
	seedRetentionCopy(objs, old, i.VMID, hostID, "stopped-full", -5, true)
	seedRetentionCopy(objs, mid, i.VMID, hostID, "stopped-full", -2, true)
	seedRetentionCopy(objs, other, "00000000-1111-4111-8111-000000000002", hostID, "stopped-full", -4, true)
	seedRetentionCopy(objs, incomplete, i.VMID, hostID, "stopped-full", 2, false)
	if encrypted {
		seed := objs
		objs = map[string][]byte{}
		store := backupcopy.NewS3(target, creds)
		for key, data := range seed {
			if err = store.Put(ctx, key, data); err != nil {
				t.Fatal(err)
			}
		}
		store.Close()
	}
	runDir := "/run/unraid-advanced-vm"
	bin := "/usr/local/emhttp/plugins/unraid-advanced-vm/bin/avmd"
	process := exec.Command(bin, "--config", configFile, "--runtime", runDir)
	process.Env = append(os.Environ(), "SSL_CERT_FILE="+ca)
	var logs bytes.Buffer
	process.Stderr = &logs
	if err = process.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		process.Process.Signal(os.Interrupt)
		process.Wait()
		if t.Failed() {
			t.Log(logs.String())
		}
	}()
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", runDir+"/api.sock")
	}}}
	defer client.CloseIdleConnections()
	for n := 0; n < 100; n++ {
		if _, e := os.Stat(runDir + "/api.sock"); e == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	req := func(resource string, body, out any) {
		t.Helper()
		var resp *http.Response
		var e error
		url := "http://localhost/v1" + resource
		if body == nil {
			resp, e = client.Get(url)
		} else {
			b, _ := json.Marshal(body)
			resp, e = client.Post(url, "application/json", bytes.NewReader(b))
		}
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		b, e := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if e != nil || resp.StatusCode != 200 || json.Unmarshal(b, out) != nil {
			t.Fatalf("API %d: %s", resp.StatusCode, b)
		}
	}
	preview := func(override string) CloudRetentionPreview {
		var out CloudRetentionPreview
		req("?resource=cloud-retention&targetId="+target.ID+override, nil, &out)
		return out
	}
	if p := preview(""); p.Candidates != 1 || p.CandidateBytes != 17 || p.Automatic || p.Blocked != "" {
		t.Fatalf("preview %+v", p)
	}
	if p := preview("&keep=3"); p.Candidates != 0 || p.Keep != 3 {
		t.Fatal("draft", p)
	}
	if len(deletes) != 0 {
		t.Fatal("preview mutated storage")
	}
	var settings map[string]any
	req("?resource=settings", nil, &settings)
	rev := settings["revision"]
	delete(settings, "revision")
	settings["backupTargets"].([]any)[0].(map[string]any)["autoPrune"] = true
	var saved map[string]bool
	req("", map[string]any{"action": "settings.apply", "revision": rev, "settings": settings}, &saved)
	if !saved["changed"] {
		t.Fatal(saved)
	}
	copyJob := func() model.Job {
		var plan model.Plan
		req("", map[string]any{"action": "plan", "change": model.Change{Kind: "backup.copy", Mode: "external", VMID: i.VMID, Target: i.ID, Value: target.ID}}, &plan)
		var job model.Job
		req("", map[string]any{"action": "submit", "planId": plan.ID, "key": plan.ID}, &job)
		for n := 0; n < 200; n++ {
			var jobs []model.Job
			req("?resource=tasks", nil, &jobs)
			for _, j := range jobs {
				if j.ID == job.ID && j.State != "running" && j.State != "queued" && j.State != "verifying" {
					return j
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("copy task timed out")
		return job
	}
	setModes := func(ignore, deny, v bool) { mu.Lock(); ignoreMatch, denySets, versioned = ignore, deny, v; mu.Unlock() }
	for _, m := range []struct {
		name    string
		a, b, v bool
	}{{"ignored If-Match", true, false, false}, {"delete denied", false, true, false}, {"versioning", false, false, true}} {
		setModes(m.a, m.b, m.v)
		j := copyJob()
		if j.Code != "BACKUP_COPIED" || !strings.Contains(j.Message, "deferred") {
			t.Fatalf("%s: %s %s", m.name, j.Code, j.Message)
		}
		mu.Lock()
		_, safe := objs[externalKey(old, "complete.json")]
		mu.Unlock()
		if !safe {
			t.Fatal("unsafe delete", m.name)
		}
		t.Log(m.name, "protected original")
	}
	setModes(false, false, false)
	j := copyJob()
	if j.Code != "BACKUP_COPIED" || !strings.Contains(j.Message, "removed 2") {
		t.Fatal(j.State, j.Code, j.Message)
	}
	p := preview("")
	if p.Candidates != 0 || len(p.Rows) != 3 {
		t.Fatal(p)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, id := range []string{old, mid} {
		for k := range objs {
			if strings.HasPrefix(k, "sets/"+id+"/") {
				t.Fatal("residue", k)
			}
		}
	}
	if _, ok := objs[externalKey(other, "complete.json")]; !ok {
		t.Fatal("unrelated VM touched")
	}
	if _, ok := objs[externalKey(incomplete, "transport.json")]; !ok {
		t.Fatal("partial set touched")
	}
	t.Logf("packaged daemon: preview 1 candidate / 17 bytes, draft limit 3 produced 0, actual verified copy retired 2 sets. Kept replacement, second VM, incomplete copy. Version checks %d", versionCalls)
}
