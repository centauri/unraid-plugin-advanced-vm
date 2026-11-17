// SPDX-License-Identifier: GPL-2.0-only
package backupcopy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unraid-advanced-vm/internal/storage"
)

func TestS3SignedConditionalObjectsAndListing(t *testing.T) {
	var mu sync.Mutex
	objects := map[string][]byte{}
	count := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		count++
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=test-access/") || !strings.Contains(r.Header.Get("Authorization"), "/s3/aws4_request") || r.Header.Get("X-Amz-Security-Token") != "session-test" {
			t.Error("missing signed explicit credentials")
			w.WriteHeader(403)
			return
		}
		if r.URL.Query().Get("list-type") == "2" {
			io.WriteString(w, `<ListBucketResult><IsTruncated>false</IsTruncated><CommonPrefixes><Prefix>avm/sets/`+strings.Repeat("a", 32)+`/</Prefix></CommonPrefixes></ListBucketResult>`)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/test-bucket/avm/sets/") {
			t.Error("unsafe key", r.URL.Path)
			w.WriteHeader(400)
			return
		}
		if r.Method == "PUT" {
			if r.Header.Get("If-None-Match") != "*" || r.Header.Get("x-amz-server-side-encryption") != "AES256" {
				t.Error("missing conditional write/encryption")
				w.WriteHeader(400)
				return
			}
			b, _ := io.ReadAll(r.Body)
			h := sha256.Sum256(b)
			if r.Header.Get("X-Amz-Content-Sha256") != hex.EncodeToString(h[:]) {
				t.Error("payload hash differs")
			}
			if _, exists := objects[r.URL.Path]; exists {
				w.WriteHeader(412)
				return
			}
			objects[r.URL.Path] = b
			w.WriteHeader(200)
			return
		}
		if b, exists := objects[r.URL.Path]; exists {
			w.Write(b)
		} else {
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	target := Target{ID: strings.Repeat("f", 32), Name: "Cloud", Kind: "s3", Endpoint: server.URL, Region: "us-east-1", Bucket: "test-bucket", Prefix: "avm", ServerEncryption: true}
	c := NewS3(target, Credentials{AccessKey: "test-access", SecretKey: "secret-only-test", SessionToken: "session-test"})
	c.client.Transport = server.Client().Transport
	defer c.Close()
	key := "sets/" + strings.Repeat("a", 32) + "/transport.json"
	ctx := context.Background()
	if _, e := c.Open(ctx, key); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	if e := c.Put(ctx, key, []byte("first")); e != nil {
		t.Fatal(e)
	}
	if e := c.Put(ctx, key, []byte("overwrite")); e != ErrExists {
		t.Fatal(e)
	}
	f, e := c.Open(ctx, key)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if string(b) != "first" {
		t.Fatal("overwritten")
	}
	list, e := c.ListSets(ctx)
	if e != nil || len(list) != 1 {
		t.Fatal(list, e)
	}
	before := count
	if e = c.Put(ctx, "../escape", []byte("x")); e == nil || count != before {
		t.Fatal("unsafe object key sent")
	}
}
func TestS3DoesNotFollowRedirectsOrExposeResponseSecrets(t *testing.T) {
	secret := "secret-access-token"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "https://invalid.example/?token="+secret)
		w.WriteHeader(307)
		w.Write([]byte(secret))
	}))
	defer server.Close()
	c := NewS3(Target{Endpoint: server.URL, Bucket: "test", Prefix: "avm", Region: "us-east-1"}, Credentials{AccessKey: "test-access", SecretKey: secret})
	c.client.Transport = server.Client().Transport
	_, e := c.Open(context.Background(), "sets/"+strings.Repeat("a", 32)+"/complete.json")
	if e == nil || strings.Contains(e.Error(), secret) || !strings.Contains(e.Error(), "307") {
		t.Fatal(e)
	}
}
func TestNASAtomicObjectsAndUnsafePaths(t *testing.T) {
	dir := t.TempDir()
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	n := &NAS{root: root, identity: "fixture", check: func() error { return nil }}
	defer n.Close()
	ctx := context.Background()
	key := "sets/" + strings.Repeat("a", 32) + "/transport.json"
	if e = n.Put(ctx, key, []byte("first")); e != nil {
		t.Fatal(e)
	}
	if e = n.Put(ctx, key, []byte("second")); e != ErrExists {
		t.Fatal(e)
	}
	f, e := n.Open(ctx, key)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if string(b) != "first" {
		t.Fatal("overwrite")
	}
	out, e := n.ListSets(ctx)
	if e != nil || len(out) != 1 {
		t.Fatal(out, e)
	}
	os.Remove(filepath.Join(dir, key))
	os.Symlink("/etc/passwd", filepath.Join(dir, key))
	if _, e = n.Open(ctx, key); e == nil {
		t.Fatal("symlink read")
	}
	if e = n.Put(ctx, "sets/../outside", []byte("x")); e == nil {
		t.Fatal("path escaped")
	}
}
func TestNASGuardRejectsLocalFallbackAndUnboundedMounts(t *testing.T) {
	// A real existing path is needed for symlink resolution, but mount evidence is isolated.
	dir := t.TempDir()
	if !strings.HasPrefix(dir, "/mnt/") {
		dir = "/mnt/avm-backupcopy-validation-does-not-exist"
	}
	if _, e := VerifyNetworkPath(dir, []storage.Mount{{Path: "/", Root: "/", FS: "tmpfs", Options: "rw"}}); e == nil {
		t.Fatal("fallback admitted")
	}
	for _, target := range []Target{{ID: strings.Repeat("a", 32), Name: "NAS", Kind: "nas", Path: "/boot/backup"}, {ID: strings.Repeat("a", 32), Name: "Cloud", Kind: "s3", Endpoint: "http://cloud.example", Region: "us-east-1", Bucket: "valid-bucket", Prefix: "avm"}, {ID: strings.Repeat("a", 32), Name: "Cloud", Kind: "s3", Endpoint: "https://key:secret@cloud.example", Region: "us-east-1", Bucket: "valid-bucket", Prefix: "avm"}} {
		if target.Validate() == nil {
			t.Fatal("unsafe destination accepted")
		}
	}
}

func TestNetworkMountPolicy(t *testing.T) {
	good := storage.Mount{ID: "4", Device: "0:51", Root: "/", Path: "/mnt/remotes/nas", FS: "cifs", Options: "rw,soft"}
	if _, e := verifyNetworkMount(good.Path+"/avm", []storage.Mount{good}); e != nil {
		t.Fatal(e)
	}
	for _, which := range []string{"local", "hard", "readonly", "bind", "boot", "nested"} {
		t.Run(which, func(t *testing.T) {
			m := good
			mounts := []storage.Mount{}
			switch which {
			case "local":
				m.FS = "zfs"
			case "hard":
				m.Options = "rw,hard"
			case "readonly":
				m.Options = "ro,soft"
			case "bind":
				m.Root = "/alias"
			case "boot":
				mounts = append(mounts, storage.Mount{Path: "/boot", Device: m.Device})
			case "nested":
				mounts = append(mounts, storage.Mount{Path: good.Path + "/avm/nested", FS: "tmpfs"})
			}
			mounts = append(mounts, m)
			if _, e := verifyNetworkMount(good.Path+"/avm", mounts); e == nil {
				t.Fatal("unsafe mount admitted")
			}
		})
	}
	for _, fs := range []string{"nfs", "nfs4"} {
		m := good
		m.FS = fs
		m.Options = "rw,softerr"
		if _, e := verifyNetworkMount(m.Path+"/avm", []storage.Mount{m}); e != nil {
			t.Fatal(e)
		}
	}
}
