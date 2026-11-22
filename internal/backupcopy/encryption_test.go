// SPDX-License-Identifier: GPL-2.0-only
package backupcopy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestEncryptedObjects(t *testing.T) {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i)
	}
	key := hex.EncodeToString(raw)
	target := Target{Prefix: "fixture", ClientKeyID: fmt.Sprintf("%x", sha256.Sum256(raw))}
	client := NewS3(target, Credentials{RecoveryKey: key})
	defer client.Close()
	name := "sets/" + strings.Repeat("a", 32) + "/transport.json"
	// Reference produced independently with libsodium crypto_aead_xchacha20poly1305_ietf_encrypt.
	fixture, _ := hex.DecodeString("41564d5333453031000102030405060708090a0b0c0d0e0f1011121314151617fdb0600ce3ffe4c3432843a3ae3cdc893f2e47cb97793958ac5e4c0884d648e947b2338c")
	read := func(s *S3, k string, b []byte) (string, error) {
		r, e := s.decryptObject(k, bytes.NewReader(b))
		if e != nil {
			return "", e
		}
		defer r.Close()
		data, e := io.ReadAll(r)
		return string(data), e
	}
	if got, err := read(client, name, fixture); err != nil || got != "cross-implementation" {
		t.Fatal(got, err)
	}
	ciphertext, err := client.sealObject(name, []byte("cross-implementation"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := client.sealObject(name, []byte("cross-implementation"))
	if err != nil || bytes.Equal(second, ciphertext) || bytes.Contains(ciphertext, []byte("cross-implementation")) {
		t.Fatal("plaintext or nonce reuse")
	}
	if got, err := read(client, name, ciphertext); err != nil || got != "cross-implementation" {
		t.Fatal(got, err)
	}
	if _, err = read(client, name+"1", ciphertext); err == nil {
		t.Fatal("substituted object accepted")
	}
	for _, bad := range [][]byte{ciphertext[:len(ciphertext)-1], []byte("plaintext"), append(append([]byte{}, ciphertext...), 0)} {
		if _, err = read(client, name, bad); err == nil {
			t.Fatal("invalid envelope accepted")
		}
	}
	client.credentials.RecoveryKey = strings.Repeat("e", 64)
	if _, err = read(client, name, ciphertext); err == nil {
		t.Fatal("wrong recovery key accepted")
	}
	if target.objectPrefix() == target.Prefix {
		t.Fatal("encrypted and plaintext namespaces overlap")
	}
}

func TestEncryptedAndPlainDestinationsCannotSharePhysicalNamespace(t *testing.T) {
	encrypted := Target{ID: strings.Repeat("a", 32), Kind: "s3", Name: "Encrypted", Endpoint: "https://s3.example", Bucket: "test-bucket", Prefix: "archive", Region: "test", ClientKeyID: strings.Repeat("b", 64)}
	plain := encrypted
	plain.ID = strings.Repeat("c", 32)
	plain.Name = "Plain"
	plain.ClientKeyID = ""
	if err := Validate([]Target{plain, encrypted}); err != nil {
		t.Fatal(err)
	}
	plain.Prefix = encrypted.objectPrefix()
	plain.Endpoint = "https://s3.example:443"
	for _, targets := range [][]Target{{plain, encrypted}, {encrypted, plain}} {
		if Validate(targets) == nil {
			t.Fatal("allowed an encrypted and plaintext destination to share a physical namespace")
		}
	}
}
