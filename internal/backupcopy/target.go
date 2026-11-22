// SPDX-License-Identifier: GPL-2.0-only
package backupcopy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unraid-advanced-vm/internal/transfer"
)

const ChunkBytes = 32 << 20

var ID = regexp.MustCompile(`^[a-f0-9]{32}$`)
var fingerprintPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var keyPattern = regexp.MustCompile(`^(?:sets|probes|chains)/[a-f0-9]{32}/(?:transport\.json|complete\.json|part-[0-9]{3}-[0-9]{8})$`)
var ErrExists = errors.New("destination object already exists")

type Target struct {
	ClientKeyID      string           `json:"clientKeyId,omitempty"`
	KeepCopies       int              `json:"keepCopies,omitempty"`
	AutoPrune        bool             `json:"autoPrune,omitempty"`
	Bandwidth        *transfer.Policy `json:"bandwidth,omitempty"`
	ID               string           `json:"id"`
	Name             string           `json:"name"`
	Kind             string           `json:"kind"`
	Path             string           `json:"path,omitempty"`
	Endpoint         string           `json:"endpoint,omitempty"`
	Region           string           `json:"region,omitempty"`
	Bucket           string           `json:"bucket,omitempty"`
	Prefix           string           `json:"prefix,omitempty"`
	ServerEncryption bool             `json:"serverEncryption,omitempty"`
}

func Revision(t Target) string {
	// Operational limits do not change the remote identity, saved credentials or a reviewed transfer.
	t.Bandwidth = nil
	t.KeepCopies = 0
	t.AutoPrune = false
	b, _ := json.Marshal(t)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func (t Target) Validate() error {
	if !ID.MatchString(t.ID) || len(t.Name) < 1 || len(t.Name) > 80 || strings.TrimSpace(t.Name) != t.Name || strings.IndexFunc(t.Name, unicode.IsControl) >= 0 {
		return errors.New("Enter a unique destination name and valid identity.")
	}
	if t.KeepCopies < 0 || t.KeepCopies > 100 || (t.AutoPrune && t.KeepCopies == 0) || (t.Kind != "s3" && t.KeepCopies != 0) {
		return errors.New("Choose 1 to 100 copies per VM for S3 retention, or disable the policy.")
	}
	if t.Bandwidth != nil {
		if t.Kind != "s3" {
			return errors.New("Bandwidth settings require an S3 destination.")
		}
		if e := t.Bandwidth.Validate(); e != nil {
			return e
		}
	}
	if t.ClientKeyID != "" && (t.Kind != "s3" || !fingerprintPattern.MatchString(t.ClientKeyID)) {
		return errors.New("Enter a valid S3 recovery key fingerprint.")
	}
	switch t.Kind {
	case "nas":
		if !strings.HasPrefix(t.Path, "/mnt/") || filepath.Clean(t.Path) != t.Path || len(t.Path) > 1024 || strings.IndexFunc(t.Path, unicode.IsControl) >= 0 || t.Endpoint != "" || t.Region != "" || t.Bucket != "" || t.Prefix != "" || t.ServerEncryption {
			return errors.New("Select an existing directory on a mounted SMB or NFS share.")
		}
	case "s3":
		u, e := url.Parse(t.Endpoint)
		if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" || len(t.Endpoint) > 512 || t.Path != "" {
			return errors.New("Enter an HTTPS S3 endpoint without credentials, a path or query.")
		}
		if !regexp.MustCompile(`^[a-zA-Z0-9-]{1,64}$`).MatchString(t.Region) || !regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`).MatchString(t.Bucket) || strings.Contains(t.Bucket, "..") {
			return errors.New("Enter a valid S3 region and bucket name.")
		}
		if len(t.Prefix) > 256 || t.Prefix == "" || !regexp.MustCompile(`^[a-zA-Z0-9_/-]+$`).MatchString(t.Prefix) || strings.HasPrefix(t.Prefix, "/") || strings.HasSuffix(t.Prefix, "/") || strings.Contains(t.Prefix, "//") {
			return errors.New("Choose a dedicated S3 prefix using letters, digits, slashes, underscores or hyphens.")
		}
	default:
		return errors.New("Choose an SMB/NFS share or S3-compatible destination.")
	}
	return nil
}
func Validate(targets []Target) error {
	if len(targets) > 8 {
		return errors.New("At most eight external backup destinations are supported.")
	}
	ids, names := map[string]bool{}, map[string]bool{}
	destinationsByPrefix := map[string]Target{}
	for _, t := range targets {
		if err := t.Validate(); err != nil {
			return err
		}
		if t.Kind == "s3" {
			endpoint, _ := url.Parse(t.Endpoint) // Validated above.
			namespace := strings.TrimSuffix(strings.ToLower(endpoint.Host), ":443") + "/" + t.Bucket + "/" + t.objectPrefix()
			previous, exists := destinationsByPrefix[namespace]
			if exists && previous.ClientKeyID != t.ClientKeyID {
				return errors.New("Use a dedicated S3 prefix for encrypted backups.")
			}
			if exists && (previous.AutoPrune || t.AutoPrune) {
				return errors.New("Automatic cleanup needs a dedicated bucket prefix for each destination.")
			}
			destinationsByPrefix[namespace] = t
		}
		if ids[t.ID] || names[strings.ToLower(t.Name)] {
			return errors.New("External backup destination names and identities must be unique.")
		}
		ids[t.ID] = true
		names[strings.ToLower(t.Name)] = true
	}
	return nil
}
func Find(targets []Target, id string) (Target, error) {
	for _, t := range targets {
		if t.ID == id {
			return t, t.Validate()
		}
	}
	return Target{}, errors.New("Choose a configured external backup destination.")
}

// Blobs are immutable. Completion is a separate conditional write after read-back.
type Store interface {
	Identity() string
	Open(context.Context, string) (io.ReadCloser, error)
	Put(context.Context, string, []byte) error
	ListSets(context.Context) ([]string, error)
	Check() error
	Close() error
}

func Open(t Target, state string) (Store, error) {
	if e := t.Validate(); e != nil {
		return nil, e
	}
	if t.Kind == "nas" {
		return OpenNAS(t)
	}
	creds, e := ReadCredentials(state, t)
	if e != nil {
		return nil, e
	}
	return NewS3(t, creds), nil
}
