// SPDX-License-Identifier: GPL-2.0-only
package backupcopy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// S3 header authentication with a complete signed payload. No streaming,
// presigning, virtual-host rewriting or credential discovery is supported.
// Protocol and independent vectors:
// https://docs.aws.amazon.com/AmazonS3/latest/developerguide/sig-v4-header-based-auth.html
func signS3(req *http.Request, credentials Credentials, region, payload string, now time.Time) error {
	if req.URL.Opaque != "" {
		return errors.New("Unsupported S3 request URL.")
	}
	query, e := url.ParseQuery(req.URL.RawQuery)
	if e != nil {
		return errors.New("Invalid S3 query.")
	}
	pairs := []string{}
	for k, values := range query {
		for _, v := range values {
			pairs = append(pairs, s3Encode(k, false)+"="+s3Encode(v, false))
		}
	}
	sort.Strings(pairs)
	req.URL.RawQuery = strings.Join(pairs, "&")
	path := req.URL.Path
	if path == "" {
		path = "/"
	}
	path = s3Encode(path, true)
	req.URL.RawPath = path
	timestamp := now.UTC().Format("20060102T150405Z")
	date := now.UTC().Format("20060102")
	req.Header.Set("X-Amz-Date", timestamp)
	req.Header.Set("X-Amz-Content-Sha256", payload)
	if credentials.SessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", credentials.SessionToken)
	}
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	headers := map[string]string{"host": host}
	for k, vs := range req.Header {
		key := strings.ToLower(k)
		if key == "authorization" || key == "host" {
			continue
		}
		values := make([]string, len(vs))
		for i, v := range vs {
			values[i] = strings.Join(strings.Fields(v), " ")
		}
		headers[key] = strings.Join(values, ",")
	}
	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, k)
	}
	sort.Strings(names)
	var canonical strings.Builder
	for _, k := range names {
		canonical.WriteString(k + ":" + headers[k] + "\n")
	}
	signed := strings.Join(names, ";")
	request := strings.Join([]string{req.Method, path, req.URL.RawQuery, canonical.String(), signed, payload}, "\n")
	scope := date + "/" + region + "/s3/aws4_request"
	stringToSign := "AWS4-HMAC-SHA256\n" + timestamp + "\n" + scope + "\n" + hashString(request)
	key := []byte("AWS4" + credentials.SecretKey)
	for _, s := range []string{date, region, "s3", "aws4_request"} {
		next := mac(key, s)
		clear(key)
		key = next
	}
	signature := hex.EncodeToString(mac(key, stringToSign))
	clear(key)
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+credentials.AccessKey+"/"+scope+", SignedHeaders="+signed+", Signature="+signature)
	return nil
}
func hashString(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func mac(key []byte, s string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(s))
	return h.Sum(nil)
}
func s3Encode(s string, slash bool) string {
	const digits = "0123456789ABCDEF"
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-_.~", rune(c)) || slash && c == '/' {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(digits[c>>4])
			b.WriteByte(digits[c&15])
		}
	}
	return b.String()
}
