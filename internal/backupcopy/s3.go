// SPDX-License-Identifier: GPL-2.0-only
package backupcopy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

// Each object is at most 32 MiB. Conditional single-object PUT avoids provider-
// specific multipart completion semantics and leaves no abandoned multipart IDs.
type S3 struct {
	target      Target
	credentials Credentials
	client      *http.Client
	now         func() time.Time
}

func NewS3(t Target, c Credentials) *S3 {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.MaxConnsPerHost = 2
	return &S3{target: t, credentials: c, now: time.Now, client: &http.Client{Transport: tr, Timeout: 5 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (s *S3) Identity() string { return Revision(s.target) }
func (s *S3) Check() error     { return s.target.Validate() }
func (s *S3) Close() error     { s.client.CloseIdleConnections(); return nil }
func (s *S3) request(ctx context.Context, method, key string, query url.Values, data []byte) (*http.Response, error) {
	if key != "" && !keyPattern.MatchString(key) {
		return nil, errors.New("Invalid S3 backup object name.")
	}
	u, e := url.Parse(s.target.Endpoint)
	if e != nil {
		return nil, e
	}
	u.Path = "/" + s.target.Bucket
	if key != "" {
		u.Path += "/" + s.target.Prefix + "/" + key
	}
	u.RawQuery = query.Encode()
	req, e := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(data))
	if e != nil {
		return nil, errors.New("S3 request could not be prepared.")
	}
	hash := sha256.Sum256(data)
	sum := hex.EncodeToString(hash[:])
	req.Header.Set("x-amz-content-sha256", sum)
	if method == "PUT" {
		req.Header.Set("If-None-Match", "*")
		req.Header.Set("Content-Type", "application/octet-stream")
		if s.target.ServerEncryption {
			req.Header.Set("x-amz-server-side-encryption", "AES256")
		}
	}
	if e = signS3(req, s.credentials, s.target.Region, sum, s.now()); e != nil {
		return nil, errors.New("S3 request signing failed.")
	}
	resp, e := s.client.Do(req)
	if e != nil {
		return nil, errors.New("S3 connection failed or timed out. Check the endpoint, certificate and network.")
	}
	if resp.StatusCode == 404 {
		resp.Body.Close()
		return nil, os.ErrNotExist
	}
	if resp.StatusCode == 412 {
		resp.Body.Close()
		return nil, ErrExists
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("S3 returned HTTP %d. Check access permissions and conditional-write support.", resp.StatusCode)
	}
	return resp, nil
}
func (s *S3) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	r, e := s.request(ctx, "GET", key, nil, nil)
	if e != nil {
		return nil, e
	}
	if r.ContentLength > ChunkBytes {
		r.Body.Close()
		return nil, errors.New("S3 object exceeds the supported chunk size.")
	}
	return r.Body, nil
}
func (s *S3) Put(ctx context.Context, key string, data []byte) error {
	if len(data) > ChunkBytes {
		return errors.New("S3 object exceeds the supported chunk size.")
	}
	r, e := s.request(ctx, "PUT", key, nil, data)
	if e == nil {
		r.Body.Close()
	}
	return e
}
func (s *S3) ListSets(ctx context.Context) ([]string, error) {
	prefix := s.target.Prefix + "/sets/"
	out := []string{}
	seen := map[string]bool{}
	token := ""
	for page := 0; page < 10; page++ {
		q := url.Values{"list-type": {"2"}, "prefix": {prefix}, "delimiter": {"/"}, "max-keys": {"1000"}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		r, e := s.request(ctx, "GET", "", q, nil)
		if e != nil {
			return nil, e
		}
		raw, e := io.ReadAll(io.LimitReader(r.Body, 256<<10))
		r.Body.Close()
		if e != nil || len(raw) == 256<<10 {
			return nil, errors.New("S3 set listing exceeds limits.")
		}
		var listing struct {
			Prefixes []struct{ Prefix string } `xml:"CommonPrefixes"`
			More     bool                      `xml:"IsTruncated"`
			Next     string                    `xml:"NextContinuationToken"`
		}
		if xml.Unmarshal(raw, &listing) != nil {
			return nil, errors.New("Invalid S3 set listing.")
		}
		for _, p := range listing.Prefixes {
			id, ok := strings.CutPrefix(p.Prefix, prefix)
			id = strings.TrimSuffix(id, "/")
			if !ok || !ID.MatchString(id) {
				return nil, errors.New("Unexpected S3 backup prefix.")
			}
			if !seen[id] {
				out = append(out, id)
				seen[id] = true
			}
			if len(out) > 1000 {
				return nil, errors.New("External repository exceeds the 1000-set listing limit.")
			}
		}
		if !listing.More {
			sort.Strings(out)
			return out, nil
		}
		if listing.Next == "" || listing.Next == token || len(listing.Next) > 4096 {
			return nil, errors.New("Invalid S3 pagination.")
		}
		token = listing.Next
	}
	return nil, errors.New("S3 set listing exceeds page limits.")
}
