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
	"unraid-advanced-vm/internal/transfer"
)

// Each object is at most 32 MiB. Conditional single-object PUT avoids provider-
// specific multipart completion semantics and leaves no abandoned multipart IDs.
type S3 struct {
	Budget      *transfer.Pacer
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
	return s.requestMatch(ctx, method, key, query, data, "")
}
func (s *S3) requestMatch(ctx context.Context, method, key string, query url.Values, data []byte, match string) (*http.Response, error) {
	if key != "" && !keyPattern.MatchString(key) {
		return nil, errors.New("Invalid S3 backup object name.")
	}
	u, e := url.Parse(s.target.Endpoint)
	if e != nil {
		return nil, e
	}
	u.Path = "/" + s.target.Bucket
	if key != "" {
		u.Path += "/" + s.target.objectPrefix() + "/" + key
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
	if match != "" {
		req.Header.Set("If-Match", match)
	}
	if e = signS3(req, s.credentials, s.target.Region, sum, s.now()); e != nil {
		return nil, errors.New("S3 request signing failed.")
	}
	client := s.client
	var idle *time.Timer
	var cancel context.CancelFunc
	// The timeout on metadata is absolute. Large rate-limited bodies get an
	// inactivity timeout so a healthy slow stream can outlive five minutes.
	payload := (method == "GET" || method == "PUT") && strings.Contains(key, "/part-")
	if payload {
		var stream context.Context
		stream, cancel = context.WithCancel(ctx)
		req = req.WithContext(stream)
		idle = time.AfterFunc(5*time.Minute, cancel)
		if method == "PUT" {
			req.Body = io.NopCloser(transfer.Payload(stream, bytes.NewReader(data), s.Budget, true, func() { idle.Reset(5 * time.Minute) }))
			req.GetBody = nil
		}
		client = &http.Client{Transport: s.client.Transport, CheckRedirect: s.client.CheckRedirect}
	}
	resp, e := client.Do(req)
	if payload {
		if e != nil {
			idle.Stop()
			cancel()
		} else {
			body := resp.Body
			var reader io.Reader = body
			if method == "GET" && resp.StatusCode == http.StatusOK {
				reader = transfer.Payload(req.Context(), body, s.Budget, false, func() { idle.Reset(5 * time.Minute) })
			}
			resp.Body = &payloadBody{Reader: reader, close: func() error { idle.Stop(); cancel(); return body.Close() }}
		}
	}
	if e != nil {
		return nil, errors.New("S3 connection failed or timed out. Check the endpoint, certificate and network.")
	}
	if resp.StatusCode == 404 {
		resp.Body.Close()
		return nil, os.ErrNotExist
	}
	if resp.StatusCode == 403 && method == "DELETE" {
		resp.Body.Close()
		return nil, ErrDeleteDenied
	}
	if resp.StatusCode == 412 && method == "DELETE" {
		resp.Body.Close()
		return nil, ErrObjectChanged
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

type payloadBody struct {
	io.Reader
	close func() error
}

func (b *payloadBody) Close() error { return b.close() }

func (s *S3) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	r, e := s.request(ctx, "GET", key, nil, nil)
	if e != nil {
		return nil, e
	}
	if s.target.ClientKeyID != "" {
		defer r.Body.Close()
		return s.decryptObject(key, r.Body)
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
	if s.target.ClientKeyID != "" {
		sealed, err := s.sealObject(key, data)
		if err != nil {
			return err
		}
		data = sealed
	}
	r, e := s.request(ctx, "PUT", key, nil, data)
	if e == nil {
		r.Body.Close()
	}
	return e
}
func (s *S3) ListSets(ctx context.Context) ([]string, error) { return s.listNamespace(ctx, "sets") }
func (s *S3) ListChainPoints(ctx context.Context) ([]string, error) {
	return s.listNamespace(ctx, "chains")
}
func (s *S3) listNamespace(ctx context.Context, namespace string) ([]string, error) {
	prefix := s.target.objectPrefix() + "/" + namespace + "/"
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
