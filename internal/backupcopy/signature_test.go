// SPDX-License-Identifier: GPL-2.0-only
package backupcopy

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// Public AWS examples are test vectors, never usable credentials.
// https://docs.aws.amazon.com/AmazonS3/latest/developerguide/sig-v4-header-based-auth.html
func TestSignatureOfficialS3Vectors(t *testing.T) {
	credentials := Credentials{AccessKey: "AKIAIOSFODNN7EXAMPLE", SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}
	stamp := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		method, path, body, signature string
		headers                       map[string]string
	}{
		{"GET", "/test.txt", "", "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41", map[string]string{"Range": "bytes=0-9"}},
		{"PUT", "/test$file.text", "Welcome to Amazon S3.", "98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd", map[string]string{"Date": "Fri, 24 May 2013 00:00:00 GMT", "X-Amz-Storage-Class": "REDUCED_REDUNDANCY"}},
		{"GET", "/?lifecycle", "", "fea454ca298b7da1c68078a5d1bdbfbbe0d65c699e0f91ac7a200a0136783543", nil},
		{"GET", "/?prefix=J&max-keys=2", "", "34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7", nil},
	} {
		t.Run(tc.path, func(t *testing.T) {
			r, _ := http.NewRequest(tc.method, "https://examplebucket.s3.amazonaws.com"+tc.path, strings.NewReader(tc.body))
			for k, v := range tc.headers {
				r.Header.Set(k, v)
			}
			if e := signS3(r, credentials, "us-east-1", hashString(tc.body), stamp); e != nil {
				t.Fatal(e)
			}
			if !strings.HasSuffix(r.Header.Get("Authorization"), "Signature="+tc.signature) {
				t.Fatal("official signature differs", r.Header.Get("Authorization"))
			}
		})
	}
}
func TestSignatureBindsConditionTokenEncryptionAndEscapedQuery(t *testing.T) {
	r, _ := http.NewRequest("PUT", "https://s3.example:9443/bucket/avm/sets?continuation-token=a%2Bb%2Fc%3D+d&prefix=avm%2F", nil)
	r.Header.Set("If-None-Match", "*")
	r.Header.Set("X-Amz-Server-Side-Encryption", "AES256")
	c := Credentials{AccessKey: "test-access", SecretKey: "test-secret", SessionToken: "token/+="}
	stamp := time.Date(2026, 11, 17, 13, 0, 0, 0, time.UTC)
	if e := signS3(r, c, "eu-west-1", hashString(""), stamp); e != nil {
		t.Fatal(e)
	}
	signed := r.Header.Get("Authorization")
	if !strings.Contains(signed, "SignedHeaders=host;if-none-match;x-amz-content-sha256;x-amz-date;x-amz-security-token;x-amz-server-side-encryption,") || r.URL.RawQuery != "continuation-token=a%2Bb%2Fc%3D%20d&prefix=avm%2F" {
		t.Fatal("unbound headers or incorrect query", signed, r.URL.RawQuery)
	}
	r.Header.Set("If-None-Match", "different")
	signS3(r, c, "eu-west-1", hashString(""), stamp)
	if signed == r.Header.Get("Authorization") {
		t.Fatal("condition not authenticated")
	}
	if s3Encode("a/ü $+", true) != "a/%C3%BC%20%24%2B" {
		t.Fatal("UTF-8 encoding")
	}
}
