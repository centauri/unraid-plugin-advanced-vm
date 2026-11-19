// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unraid-advanced-vm/internal/model"
)

// Read-only adapter for the QEMU JSON shape observed in Unraid 7.3.4.
// Extensions and other backends are retained untouched and block mutation.
func nativeSnapshotReferences(raw []byte) ([]imageReference, error) {
	if len(raw) > 1<<20 {
		return nil, errors.New("native catalogue exceeds size limit")
	}
	if err := uniqueJSON(raw); err != nil {
		return nil, err
	}
	text := strings.TrimSpace(string(raw))
	if text == "null" || text == "[]" || text == "{}" {
		return nil, nil
	}
	var records map[string]json.RawMessage
	if len(raw) > 1<<20 || json.Unmarshal(raw, &records) != nil || len(records) > 512 {
		return nil, errors.New("unsupported native snapshot catalogue")
	}
	allowed := map[string]bool{}
	for _, k := range strings.Fields("name parent state desc memory creationtime method backing primarypath disks xml") {
		allowed[k] = true
	}
	refs := []imageReference{}
	for key, raw := range records {
		first := len(refs)
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil || fields == nil {
			return nil, errors.New("invalid native snapshot record")
		}
		for field := range fields {
			if !allowed[field] {
				return nil, errors.New("unknown native snapshot extension")
			}
		}
		if err := nativeDiskShapes(fields); err != nil {
			return nil, err
		}
		var record struct {
			Name    string              `json:"name"`
			Method  string              `json:"method"`
			XML     string              `json:"xml"`
			Backing map[string][]string `json:"backing"`
			Disks   []struct {
				Attributes map[string]string `json:"@attributes"`
				Source     struct {
					Attributes map[string]string `json:"@attributes"`
				} `json:"source"`
				Driver struct {
					Attributes map[string]string `json:"@attributes"`
				} `json:"driver"`
			} `json:"disks"`
			Memory struct {
				Attributes map[string]string `json:"@attributes"`
			} `json:"memory"`
		}
		if json.Unmarshal(raw, &record) != nil || record.Name != key || record.Method != "QEMU" || len(record.Disks) == 0 || len(record.Disks) > 256 {
			return nil, errors.New("native snapshot backend or disk mapping is unsupported")
		}
		seen := map[string]bool{}
		for _, disk := range record.Disks {
			target := disk.Attributes["name"]
			if target == "" || seen[target] {
				return nil, errors.New("native snapshot target is ambiguous")
			}
			seen[target] = true
			if disk.Attributes["type"] != "file" || disk.Attributes["snapshot"] != "external" || disk.Driver.Attributes["type"] != "qcow2" {
				return nil, errors.New("native snapshot disk type is unsupported")
			}
			forward := record.Backing[target]
			reverse := record.Backing["r"+target]
			if len(forward) == 0 || len(forward) > 64 || len(reverse) != len(forward) || forward[0] != disk.Source.Attributes["file"] {
				return nil, errors.New("native snapshot chain mapping is incomplete")
			}
			paths := map[string]bool{}
			for i, path := range forward {
				if referencePath(path) != nil || paths[path] || reverse[len(reverse)-1-i] != path {
					return nil, errors.New("native snapshot chain mapping is inconsistent")
				}
				paths[path] = true
				format := ""
				if i == 0 {
					format = "qcow2"
				}
				refs = append(refs, imageReference{Path: path, Format: format})
			}
		}
		if len(record.Backing) != 2*len(seen) {
			return nil, errors.New("native snapshot has unmapped backing references")
		}
		mode := record.Memory.Attributes["snapshot"]
		if mode == "external" {
			path := record.Memory.Attributes["file"]
			if referencePath(path) != nil {
				return nil, errors.New("native memory reference is invalid")
			}
			refs = append(refs, imageReference{Path: path, Format: "direct"})
		} else if mode != "no" || record.Memory.Attributes["file"] != "" {
			return nil, errors.New("native memory snapshot type is unsupported")
		}
		if record.XML != "" {
			part, e := domainReferences(record.XML, "", false)
			if e != nil {
				return nil, e
			}
			refs = append(refs, part...)
		}
		for i := first; i < len(refs); i++ {
			refs[i].CatalogueEntry = key
		}
	}
	return refs, nil
}
func readNativeCatalogues(root string) ([]imageReference, string, error) {
	return catalogueUsage(root, nil)
}
func catalogueUsage(root string, usedBytes *int) ([]imageReference, string, error) {
	st, err := os.Lstat(root)
	if os.IsNotExist(err) {
		return nil, "absent", nil
	}
	if err != nil {
		return nil, "", err
	}
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return nil, "", errors.New("unsupported native snapshot catalogue location")
	}
	dir, err := os.Open(root)
	if err != nil {
		return nil, "", err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(1001)
	if err != nil && err != io.EOF {
		return nil, "", err
	}
	if len(entries) > 1000 {
		return nil, "", errors.New("native snapshot catalogue exceeds limit")
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	refs := []imageReference{}
	seals := []string{}
	budget := 0
	for _, entry := range entries {
		if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			return nil, "", errors.New("unknown native catalogue entry")
		}
		path := filepath.Join(root, entry.Name(), "snapshots.db")
		st, e := os.Lstat(path)
		if os.IsNotExist(e) {
			seals = append(seals, entry.Name(), "absent")
			continue
		}
		if e != nil {
			return nil, "", e
		}
		if !st.Mode().IsRegular() || st.Size() > 1<<20 {
			return nil, "", errors.New("unsupported native catalogue file")
		}
		f, e := os.Open(path)
		if e != nil {
			return nil, "", e
		}
		opened, e := f.Stat()
		if e != nil || !os.SameFile(st, opened) {
			f.Close()
			return nil, "", errors.New("catalogue file replaced while opening")
		}
		raw, e := io.ReadAll(io.LimitReader(f, (1<<20)+1))
		f.Close()
		if e != nil {
			return nil, "", e
		}
		budget += len(raw)
		if usedBytes != nil {
			*usedBytes = budget
		}
		if len(raw) > 1<<20 || budget > 8<<20 {
			return nil, "", errors.New("snapshot catalogue read budget exceeded")
		}
		part, e := nativeSnapshotReferences(raw)
		if e != nil {
			return nil, "", e
		}
		for i := range part {
			part[i].CatalogueVM = entry.Name()
		}
		refs = append(refs, part...)
		if len(refs) > 4096 {
			return nil, "", errors.New("snapshot reference limit exceeded")
		}
		seals = append(seals, entry.Name(), model.Revision(string(raw)))
	}
	return refs, model.Revision(seals...), nil
}

// Reject ambiguous JSON instead of accepting the decoder's last duplicate value.
func uniqueJSON(raw []byte) error {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	tokens := 0
	var value func(int) error
	value = func(depth int) error {
		tokens++
		if depth > 64 || tokens > 100000 {
			return errors.New("catalogue nesting or token limit exceeded")
		}
		token, e := dec.Token()
		if e != nil {
			return e
		}
		delim, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for dec.More() {
				k, e := dec.Token()
				if e != nil {
					return e
				}
				key, ok := k.(string)
				if !ok || seen[key] {
					return errors.New("duplicate catalogue field")
				}
				seen[key] = true
				if e = value(depth + 1); e != nil {
					return e
				}
			}
		case '[':
			for dec.More() {
				if e = value(depth + 1); e != nil {
					return e
				}
			}
		default:
			return errors.New("invalid catalogue delimiter")
		}
		_, e = dec.Token()
		return e
	}
	if e := value(0); e != nil {
		return e
	}
	if _, e := dec.Token(); e != io.EOF {
		return errors.New("trailing catalogue data")
	}
	return nil
}
func knownJSONKeys(raw json.RawMessage, allowed string) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return errors.New("invalid catalogue object")
	}
	for k := range fields {
		if !strings.Contains(" "+allowed+" ", " "+k+" ") {
			return errors.New("unknown native snapshot dependency field")
		}
	}
	return nil
}
func nativeDiskShapes(fields map[string]json.RawMessage) error {
	var disks []map[string]json.RawMessage
	if json.Unmarshal(fields["disks"], &disks) != nil {
		return errors.New("invalid snapshot disks")
	}
	for _, d := range disks {
		for key := range d {
			if key != "@attributes" && key != "driver" && key != "source" {
				return errors.New("unknown snapshot disk field")
			}
		}
		if e := knownJSONKeys(d["@attributes"], "name snapshot type"); e != nil {
			return e
		}
		for key, allowed := range map[string]string{"source": "file", "driver": "type"} {
			if e := knownJSONKeys(d[key], "@attributes"); e != nil {
				return e
			}
			var x map[string]json.RawMessage
			json.Unmarshal(d[key], &x)
			if e := knownJSONKeys(x["@attributes"], allowed); e != nil {
				return e
			}
		}
	}
	if e := knownJSONKeys(fields["memory"], "@attributes"); e != nil {
		return e
	}
	var memory map[string]json.RawMessage
	json.Unmarshal(fields["memory"], &memory)
	return knownJSONKeys(memory["@attributes"], "snapshot file")
}
