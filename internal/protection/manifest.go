// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"
)

const ManifestVersion = 1
const maxManifest = 256 << 10

var setID = regexp.MustCompile(`^[a-f0-9]{32}$`)
var vmID = regexp.MustCompile(`^[a-fA-F0-9]{8}(?:-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$`)
var artifactName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,95}$`)
var digest = regexp.MustCompile(`^[a-f0-9]{64}$`)

type ArtifactSpec struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	Target string `json:"target,omitempty"`
	Format string `json:"format,omitempty"`
	Bytes  int64  `json:"bytes"`
}
type Intent struct {
	RetentionOwner string         `json:"retentionOwner,omitempty"`
	Version        int            `json:"version"`
	ID             string         `json:"id"`
	JobID          string         `json:"jobId"`
	VMID           string         `json:"vmId"`
	VMName         string         `json:"vmName"`
	Created        time.Time      `json:"created"`
	Mode           string         `json:"mode"`
	Consistency    string         `json:"consistency"`
	Artifacts      []ArtifactSpec `json:"artifacts"`
}
type Manifest struct {
	Intent
	Checksums map[string]string `json:"checksums"`
}
type Completion struct {
	Version        int    `json:"version"`
	ID             string `json:"id"`
	ManifestSHA256 string `json:"manifestSHA256"`
}
type Set struct {
	ID       string    `json:"id"`
	Status   string    `json:"status"`
	Intent   *Intent   `json:"intent,omitempty"`
	Manifest *Manifest `json:"manifest,omitempty"`
	Message  string    `json:"message,omitempty"`
}

func (i Intent) Validate() error {
	if i.RetentionOwner != "" && !digest.MatchString(i.RetentionOwner) {
		return errors.New("invalid retention owner")
	}
	if i.Version != ManifestVersion || !setID.MatchString(i.ID) || !setID.MatchString(i.JobID) || !vmID.MatchString(i.VMID) || i.Created.IsZero() || len(i.VMName) > 1024 {
		return errors.New("invalid backup identity or manifest version")
	}
	if i.Mode != "stopped-full" && i.Mode != "live-disks" && i.Mode != "template" {
		return errors.New("unsupported backup mode")
	}
	if i.Mode == "template" && i.Consistency != "generalized" || i.Mode == "stopped-full" && i.Consistency != "shutdown" || i.Mode == "live-disks" && i.Consistency != "crash" && i.Consistency != "filesystem" {
		return errors.New("unsupported backup consistency classification")
	}
	if len(i.Artifacts) == 0 || len(i.Artifacts) > 256 {
		return errors.New("backup artifact count is outside limits")
	}
	names, targets := map[string]bool{}, map[string]bool{}
	configs, disks := 0, 0
	var total int64
	for _, a := range i.Artifacts {
		if !artifactName.MatchString(a.Name) || a.Name == "intent.json" || a.Name == "manifest.json" || a.Name == "complete.json" || names[a.Name] || a.Bytes <= 0 || a.Bytes > 1<<50 {
			return errors.New("invalid or duplicate backup artifact")
		}
		names[a.Name] = true
		total += a.Bytes
		if total > 1<<52 {
			return errors.New("backup set exceeds size limit")
		}
		switch a.Role {
		case "disk":
			if a.Target == "" || len(a.Target) > 64 || targets[a.Target] || a.Format != "raw" && a.Format != "qcow2" {
				return errors.New("invalid backup disk mapping")
			}
			targets[a.Target] = true
			disks++
		case "config":
			configs++
			if a.Target != "" || a.Format != "" || a.Bytes > 2<<20 {
				return errors.New("invalid backup configuration artifact")
			}
		case "nvram", "tpm", "firmware", "secret":
			if i.Mode != "stopped-full" || a.Target != "" || a.Format != "" {
				return errors.New("recovery state is not part of a live disk backup")
			}
		default:
			return errors.New("unknown backup artifact role")
		}
	}
	if configs != 1 || disks == 0 {
		return errors.New("one configuration and at least one disk artifact are required")
	}
	return nil
}
func (m Manifest) Validate() error {
	if e := m.Intent.Validate(); e != nil {
		return e
	}
	if len(m.Checksums) != len(m.Artifacts) {
		return errors.New("manifest checksum coverage is incomplete")
	}
	for _, a := range m.Artifacts {
		if !digest.MatchString(m.Checksums[a.Name]) {
			return errors.New("invalid artifact checksum")
		}
	}
	return nil
}

// Manifest input is data only. Unknown fields, duplicate keys, concatenated JSON
// and excessive nesting are rejected before any artifact path is opened.
func decodeDocument(raw []byte, dst any) error {
	if len(raw) > maxManifest {
		return errors.New("backup metadata exceeds size limit")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tokens := 0
	var scan func(int) error
	scan = func(depth int) error {
		tokens++
		if depth > 32 || tokens > 20000 {
			return errors.New("backup metadata nesting exceeds limit")
		}
		token, e := dec.Token()
		if e != nil {
			return e
		}
		d, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		switch d {
		case '{':
			keys := map[string]bool{}
			for dec.More() {
				key, e := dec.Token()
				if e != nil {
					return e
				}
				k, ok := key.(string)
				k = strings.ToLower(k)
				if !ok || keys[k] {
					return errors.New("duplicate backup metadata field")
				}
				keys[k] = true
				if e = scan(depth + 1); e != nil {
					return e
				}
			}
		case '[':
			for dec.More() {
				if e := scan(depth + 1); e != nil {
					return e
				}
			}
		default:
			return errors.New("invalid backup JSON delimiter")
		}
		_, e = dec.Token()
		return e
	}
	if e := scan(0); e != nil {
		return e
	}
	if _, e := dec.Token(); e != io.EOF {
		return errors.New("trailing backup metadata")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst)
}

// Summary is intentionally compact: listing 1,000 sets must not retain 1,000
// complete manifests or perform disk-image reads.
type Summary struct {
	ParentSet        string `json:"parentSet,omitempty"`
	ChainLength      int    `json:"chainLength,omitempty"`
	VirtualBytes     int64  `json:"virtualBytes,omitempty"`
	CopySource       string `json:"copySource,omitempty"`
	retentionOwner   string
	hold             string
	Cleanup          string     `json:"cleanup,omitempty"`
	Keep             int        `json:"keep,omitempty"`
	DiskTargets      []string   `json:"diskTargets,omitempty"`
	RecoveryRoles    []string   `json:"recoveryRoles,omitempty"`
	RetentionManaged bool       `json:"retentionManaged,omitempty"`
	ID               string     `json:"id"`
	Status           string     `json:"status"`
	VMID             string     `json:"vmId,omitempty"`
	VMName           string     `json:"vmName,omitempty"`
	Created          *time.Time `json:"created,omitempty"`
	Mode             string     `json:"mode,omitempty"`
	Consistency      string     `json:"consistency,omitempty"`
	StoredBytes      int64      `json:"storedBytes"`
	Message          string     `json:"message,omitempty"`
}

func summarize(s Set) Summary {
	out := Summary{ID: s.ID, Status: s.Status, Message: s.Message}
	if s.Intent != nil {
		i := s.Intent
		out.RetentionManaged = i.RetentionOwner != ""
		out.retentionOwner = i.RetentionOwner
		out.VMID = i.VMID
		out.VMName = i.VMName
		out.Created = &i.Created
		out.Mode = i.Mode
		out.Consistency = i.Consistency
		for _, a := range i.Artifacts {
			out.StoredBytes += a.Bytes
			if s.Status == "completed" {
				if a.Role == "disk" {
					out.DiskTargets = append(out.DiskTargets, a.Target)
				} else {
					out.RecoveryRoles = append(out.RecoveryRoles, a.Role)
				}
			}
		}
	}
	return out
}
