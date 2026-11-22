// SPDX-License-Identifier: GPL-2.0-only
package backupcopy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"io"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
)

// Object describes a current object, including the ETag needed for a conditional delete.
type Object struct {
	Key   string
	ETag  string
	Bytes int64
}

func KnownSetKey(key string) bool {
	return strings.HasPrefix(key, "sets/") && keyPattern.MatchString(key)
}

type RetirementStore interface {
	Store
	Objects(context.Context, string) ([]Object, error)
	Unversioned(context.Context) error
	ProveDelete(context.Context, string) error
	DeleteMatch(context.Context, Object) error
}

var ErrDeleteDenied = errors.New("Delete permission was denied for the selected S3 object.")
var ErrObjectChanged = errors.New("The external object changed after inspection.")
var validETag = regexp.MustCompile(`^"[a-zA-Z0-9_.:+/-]{1,128}"$`)

func (s *S3) controlXML(ctx context.Context, query url.Values, max int64, dst any) error {
	resp, err := s.request(ctx, "GET", "", query, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > max || xml.Unmarshal(data, dst) != nil {
		return errors.New("Invalid or oversized S3 retention metadata.")
	}
	return nil
}
func (s *S3) Objects(ctx context.Context, set string) ([]Object, error) {
	prefix := s.target.objectPrefix() + "/sets/"
	if set != "" {
		if !ID.MatchString(set) {
			return nil, errors.New("Invalid retention set identity.")
		}
		prefix += set + "/"
	}
	out := []Object{}
	seen := map[string]bool{}
	tokens := map[string]bool{}
	query := url.Values{"list-type": {"2"}, "prefix": {prefix}, "max-keys": {"1000"}}
	for page := 0; page < 64; page++ {
		var list struct {
			XMLName xml.Name `xml:"ListBucketResult"`
			More    *bool    `xml:"IsTruncated"`
			Next    string   `xml:"NextContinuationToken"`
			Items   []struct {
				Key  string
				ETag string
				Size *int64
			} `xml:"Contents"`
			Groups []struct{} `xml:"CommonPrefixes"`
		}
		if err := s.controlXML(ctx, query, 2<<20, &list); err != nil {
			return nil, err
		}
		if list.More == nil || len(list.Groups) != 0 {
			return nil, errors.New("S3 returned an incomplete object inventory.")
		}
		for _, o := range list.Items {
			key := strings.TrimPrefix(o.Key, s.target.objectPrefix()+"/")
			if len(key) > 1024 || !strings.HasPrefix(o.Key, prefix) || seen[key] || o.Size == nil || *o.Size < 0 || !validETag.MatchString(o.ETag) {
				return nil, errors.New("Invalid S3 retention object inventory.")
			}
			size := *o.Size
			if s.target.ClientKeyID != "" {
				if size < int64(envelopeBytes) {
					return nil, errors.New("Invalid encrypted retention object size.")
				}
				size -= int64(envelopeBytes)
			}
			out = append(out, Object{key, o.ETag, size})
			seen[key] = true
			if len(out) > 50000 {
				return nil, errors.New("The retention inventory exceeds 50000 objects.")
			}
		}
		if !*list.More {
			sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
			return out, nil
		}
		if list.Next == "" || len(list.Next) > 4096 || tokens[list.Next] {
			return nil, errors.New("Invalid S3 retention pagination.")
		}
		tokens[list.Next] = true
		query.Set("continuation-token", list.Next)
	}
	return nil, errors.New("The retention inventory exceeds the page limit.")
}
func (s *S3) Unversioned(ctx context.Context) error {
	var cfg struct {
		XMLName xml.Name `xml:"VersioningConfiguration"`
		Status  string
	}
	if err := s.controlXML(ctx, url.Values{"versioning": {""}}, 4096, &cfg); err != nil {
		return err
	}
	if cfg.Status != "" {
		return errors.New("Automatic cleanup requires an unversioned bucket. Versioned or suspended buckets are protected.")
	}
	return nil
}
func (s *S3) DeleteMatch(ctx context.Context, o Object) error {
	if !(KnownSetKey(o.Key) || strings.HasPrefix(o.Key, "probes/") && keyPattern.MatchString(o.Key)) || !validETag.MatchString(o.ETag) {
		return errors.New("Invalid conditional deletion identity.")
	}
	resp, err := s.requestMatch(ctx, "DELETE", o.Key, nil, nil, o.ETag)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 204 {
		return errors.New("The provider did not confirm conditional deletion.")
	}
	return nil
}

// Use the copy job's own create-only probe. A provider that ignores If-Match
// can only remove this disposable object during capability detection.
func (s *S3) ProveDelete(ctx context.Context, job string) error {
	if !ID.MatchString(job) {
		return errors.New("Invalid retention probe identity.")
	}
	key := "probes/" + job + "/transport.json"
	resp, err := s.request(ctx, "GET", key, nil, nil)
	if err != nil {
		return err
	}
	tag := resp.Header.Get("ETag")
	var probe io.Reader = resp.Body
	if s.target.ClientKeyID != "" {
		plain, err := s.decryptObject(key, io.LimitReader(resp.Body, int64(64+envelopeBytes)))
		if err != nil {
			resp.Body.Close()
			return err
		}
		defer plain.Close()
		probe = plain
	}
	data, err := io.ReadAll(io.LimitReader(probe, 64))
	resp.Body.Close()
	if err != nil || string(data) != job || !validETag.MatchString(tag) {
		return errors.New("The retention probe changed.")
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return err
	}
	wrong := "\"" + hex.EncodeToString(nonce[:]) + "\""
	if wrong == tag || !errors.Is(s.DeleteMatch(ctx, Object{Key: key, ETag: wrong}), ErrObjectChanged) {
		return errors.New("The destination did not enforce conditional deletion. Check scoped delete permissions and provider support.")
	}
	if err = s.DeleteMatch(ctx, Object{Key: key, ETag: tag}); err != nil {
		return err
	}
	check, err := s.Open(ctx, key)
	if err == nil {
		check.Close()
	}
	if !os.IsNotExist(err) {
		return errors.New("The retention probe deletion could not be verified.")
	}
	return nil
}
