// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"encoding/xml"
	"errors"
	"io"
	"path/filepath"
	"strings"
)

type imageReference struct {
	Path, Format, Owner, Target string
	CatalogueVM, CatalogueEntry string
	Active                      bool
	Layers                      []imageReference
}
type storageLayer struct {
	Type   string `xml:"type,attr"`
	Source struct {
		File string `xml:"file,attr"`
	} `xml:"source"`
	Format struct {
		Type string `xml:"type,attr"`
	} `xml:"format"`
	Backing *storageLayer `xml:"backingStore"`
}

func referencePath(path string) error {
	if len(path) == 0 || len(path) > 4096 || !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\x00\r\n") {
		return errors.New("storage reference is not a canonical absolute file path")
	}
	return nil
}
func referenceXML(raw string) error {
	if len(raw) > 2<<20 || strings.Contains(strings.ToUpper(raw), "<!DOCTYPE") || strings.Contains(raw, "<!ENTITY") {
		return errors.New("unsafe or oversized storage XML")
	}
	return nil
}
func domainReferences(raw, owner string, active bool) ([]imageReference, error) {
	if err := referenceXML(raw); err != nil {
		return nil, err
	}
	devices, err := domainDevices(raw)
	if err != nil {
		return nil, err
	}
	refs := []imageReference{}
	targets := map[string]bool{}
	for _, device := range devices {
		if device.node.XMLName.Local != "disk" {
			continue
		}
		var disk struct {
			Type   string `xml:"type,attr"`
			Device string `xml:"device,attr"`
			Driver struct {
				Type string `xml:"type,attr"`
			} `xml:"driver"`
			Source struct {
				File string `xml:"file,attr"`
			} `xml:"source"`
			Target struct {
				Dev string `xml:"dev,attr"`
			} `xml:"target"`
			Backing *storageLayer `xml:"backingStore"`
		}
		if err = xml.Unmarshal([]byte(device.data), &disk); err != nil {
			return nil, err
		}
		if disk.Type != "file" || !simpleDiskXML(device.data) {
			return nil, errors.New("a domain has unsupported storage dependencies")
		}
		if disk.Source.File == "" && (disk.Device == "cdrom" || disk.Device == "floppy") {
			continue
		}
		if targets[disk.Target.Dev] || disk.Target.Dev == "" {
			return nil, errors.New("duplicate or missing storage target")
		}
		targets[disk.Target.Dev] = true
		if err = referencePath(disk.Source.File); err != nil {
			return nil, err
		}
		if disk.Driver.Type != "raw" && disk.Driver.Type != "qcow2" {
			return nil, errors.New("a domain disk format is unsupported")
		}
		ref := imageReference{Path: disk.Source.File, Format: disk.Driver.Type, Owner: owner, Target: disk.Target.Dev, Active: active}
		if active {
			terminal := disk.Driver.Type == "raw"
			seen := map[string]bool{disk.Source.File: true}
			for layer := disk.Backing; layer != nil; layer = layer.Backing {
				if len(ref.Layers) >= 63 {
					return nil, errors.New("active chain exceeds limit")
				}
				if layer.Type == "" {
					if layer.Source.File != "" || layer.Backing != nil {
						return nil, errors.New("ambiguous active chain terminator")
					}
					terminal = true
					break
				}
				if layer.Type != "file" || referencePath(layer.Source.File) != nil || seen[layer.Source.File] || (layer.Format.Type != "raw" && layer.Format.Type != "qcow2") {
					return nil, errors.New("active backing chain is unsupported")
				}
				seen[layer.Source.File] = true
				ref.Layers = append(ref.Layers, imageReference{Path: layer.Source.File, Format: layer.Format.Type, Active: true})
				terminal = layer.Format.Type == "raw"
			}
			if !terminal {
				return nil, errors.New("active backing chain is incomplete")
			}
		}
		refs = append(refs, ref)
	}
	// Protect firmware state as a direct file reference, without image inspection.
	var osState struct {
		OS struct {
			Loader string `xml:"loader"`
			NVRAM  struct {
				Path   string `xml:",chardata"`
				Source struct {
					File string `xml:"file,attr"`
				} `xml:"source"`
			} `xml:"nvram"`
		} `xml:"os"`
	}
	if err = xml.Unmarshal([]byte(raw), &osState); err != nil {
		return nil, err
	}
	paths := []string{strings.TrimSpace(osState.OS.NVRAM.Path), osState.OS.NVRAM.Source.File}
	if loader := strings.TrimSpace(osState.OS.Loader); strings.HasPrefix(loader, "/mnt/") {
		paths = append(paths, loader)
	}
	for _, path := range paths {
		if path != "" {
			if err = referencePath(path); err != nil {
				return nil, err
			}
			refs = append(refs, imageReference{Path: path, Format: "direct"})
		}
	}
	return refs, nil
}
func snapshotReferences(raw, owner, name string) ([]imageReference, error) {
	if err := referenceXML(raw); err != nil {
		return nil, err
	}
	if err := snapshotReferenceShape(raw); err != nil {
		return nil, err
	}
	var root struct {
		XMLName xml.Name
		Name    string `xml:"name"`
		Domain  struct {
			Inner string `xml:",innerxml"`
		} `xml:"domain"`
		Inactive struct {
			Inner string `xml:",innerxml"`
		} `xml:"inactiveDomain"`
		Disks []struct {
			Snapshot string `xml:"snapshot,attr"`
			Type     string `xml:"type,attr"`
			Source   struct {
				File string `xml:"file,attr"`
			} `xml:"source"`
			Driver struct {
				Type string `xml:"type,attr"`
			} `xml:"driver"`
		} `xml:"disks>disk"`
		Memory struct {
			Snapshot string `xml:"snapshot,attr"`
			File     string `xml:"file,attr"`
		} `xml:"memory"`
	}
	if xml.Unmarshal([]byte(raw), &root) != nil || root.XMLName.Local != "domainsnapshot" || root.Name != name || root.Domain.Inner == "" {
		return nil, errors.New("snapshot metadata lacks a complete domain definition")
	}
	// Unknown top-level snapshot extensions could introduce untracked dependencies.
	allowed := map[string]bool{"name": true, "description": true, "state": true, "parent": true, "creationTime": true, "memory": true, "disks": true, "domain": true, "inactiveDomain": true, "active": true, "cookie": true}
	dec := xml.NewDecoder(strings.NewReader(raw))
	depth := 0
	for {
		tok, e := dec.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, e
		}
		switch n := tok.(type) {
		case xml.StartElement:
			if depth == 1 && !allowed[n.Name.Local] {
				return nil, errors.New("unknown snapshot extension")
			}
			depth++
		case xml.EndElement:
			depth--
		}
	}
	refs := []imageReference{}
	for _, inner := range []string{root.Domain.Inner, root.Inactive.Inner} {
		if inner == "" {
			continue
		}
		domain := "<domain>" + inner + "</domain>"
		x, _, err := Parse(domain)
		if err != nil || !strings.EqualFold(x.UUID, owner) {
			return nil, errors.New("snapshot domain identity differs")
		}
		part, err := domainReferences(domain, "", false)
		if err != nil {
			return nil, err
		}
		refs = append(refs, part...)
	}
	for _, disk := range root.Disks {
		switch disk.Snapshot {
		case "external":
			if disk.Type != "" && disk.Type != "file" {
				return nil, errors.New("non-file snapshot storage")
			}
			if referencePath(disk.Source.File) != nil || (disk.Driver.Type != "" && disk.Driver.Type != "qcow2") {
				return nil, errors.New("unsupported external snapshot reference")
			}
			refs = append(refs, imageReference{Path: disk.Source.File, Format: "qcow2"})
		case "no", "internal":
			if disk.Source.File != "" {
				return nil, errors.New("ambiguous snapshot source")
			}
		default:
			return nil, errors.New("unknown snapshot disk policy")
		}
	}
	if root.Memory.Snapshot == "external" {
		if referencePath(root.Memory.File) != nil {
			return nil, errors.New("invalid snapshot memory path")
		}
		refs = append(refs, imageReference{Path: root.Memory.File, Format: "direct"})
	} else if root.Memory.File != "" {
		return nil, errors.New("ambiguous snapshot memory path")
	}
	for i := range refs {
		refs[i].CatalogueEntry = name
	}
	return refs, nil
}

// Snapshot disk/memory metadata has a deliberately narrow read-only schema.
// Unknown nested sources must not be silently ignored by encoding/xml.
func snapshotReferenceShape(raw string) error {
	dec := xml.NewDecoder(strings.NewReader(raw))
	path := []string{}
	singleton := map[string]bool{}
	diskFields := map[string]bool{}
	diskTargets := map[string]bool{}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch n := tok.(type) {
		case xml.StartElement:
			parent := strings.Join(path, "/")
			allowed := ""
			check := false
			switch parent {
			case "domainsnapshot":
				if singleton[n.Name.Local] {
					return errors.New("duplicate snapshot section")
				}
				singleton[n.Name.Local] = true
				if n.Name.Local == "memory" {
					allowed = "snapshot file"
					check = true
				}
			case "domainsnapshot/disks":
				if n.Name.Local != "disk" {
					return errors.New("unknown snapshot disk element")
				}
				allowed = "name snapshot type"
				check = true
				diskFields = map[string]bool{}
				target := ""
				for _, a := range n.Attr {
					if a.Name.Local == "name" {
						target = a.Value
					}
				}
				if target == "" || diskTargets[target] {
					return errors.New("ambiguous snapshot disk target")
				}
				diskTargets[target] = true
			case "domainsnapshot/disks/disk":
				if diskFields[n.Name.Local] {
					return errors.New("duplicate snapshot disk field")
				}
				diskFields[n.Name.Local] = true
				switch n.Name.Local {
				case "driver":
					allowed = "type"
				case "source":
					allowed = "file"
				default:
					return errors.New("unknown snapshot disk dependency")
				}
				check = true
			case "domainsnapshot/disks/disk/driver", "domainsnapshot/disks/disk/source", "domainsnapshot/memory":
				return errors.New("unknown nested snapshot dependency")
			}
			if check {
				seen := map[string]bool{}
				for _, a := range n.Attr {
					if a.Name.Space != "" || seen[a.Name.Local] || !strings.Contains(" "+allowed+" ", " "+a.Name.Local+" ") {
						return errors.New("unknown or duplicate snapshot attribute")
					}
					seen[a.Name.Local] = true
				}
			}
			path = append(path, n.Name.Local)
		case xml.EndElement:
			if len(path) == 0 {
				return errors.New("invalid snapshot XML nesting")
			}
			path = path[:len(path)-1]
		}
	}
}

// Inspect additional file consumers before irreversible backup removal. The same
// scan applies to both current definitions and domain XML inside snapshots.
func retirementDependencies(raw string) ([]imageReference, error) {
	dec := xml.NewDecoder(strings.NewReader(raw))
	stack := []string{}
	refs := []imageReference{}
	add := func(path string) error {
		if err := referencePath(path); err != nil {
			return err
		}
		refs = append(refs, imageReference{Path: path, Format: "ancillary"})
		return nil
	}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return refs, nil
		}
		if err != nil {
			return nil, err
		}
		switch node := tok.(type) {
		case xml.StartElement:
			if node.Name.Local == "metadata" {
				if err := dec.Skip(); err != nil {
					return nil, err
				}
				continue
			}
			name := node.Name.Local
			stack = append(stack, name)
			path := "/" + strings.Join(stack, "/")
			if node.Name.Space == "http://libvirt.org/schemas/domain/qemu/1.0" || strings.HasSuffix(path, "/devices/filesystem") {
				return nil, errors.New("an opaque VM storage dependency prevents automatic backup removal")
			}
			if strings.HasSuffix(path, "/tpm/backend/source") {
				var typ, p string
				for _, a := range node.Attr {
					if a.Name.Local == "type" {
						typ = a.Value
					}
					if a.Name.Local == "path" {
						p = a.Value
					}
				}
				if typ != "dir" && typ != "file" {
					return nil, errors.New("unknown TPM storage dependency")
				}
				if e := add(p); e != nil {
					return nil, e
				}
				if typ == "dir" {
					refs[len(refs)-1].Format = "tpm-directory"
				}
			}
			for _, a := range node.Attr {
				if (name == "nvram" && a.Name.Local == "template" || name == "entry" && a.Name.Local == "file") && a.Value != "" {
					if err = add(a.Value); err != nil {
						return nil, err
					}
				}
			}
			if strings.HasSuffix(path, "/os/kernel") || strings.HasSuffix(path, "/os/initrd") || strings.HasSuffix(path, "/os/dtb") || strings.HasSuffix(path, "/os/loader") || strings.HasSuffix(path, "/os/acpi/table") {
				var value string
				if err = dec.DecodeElement(&value, &node); err != nil {
					return nil, err
				}
				if value = strings.TrimSpace(value); value != "" {
					if err = add(value); err != nil {
						return nil, err
					}
				}
				stack = stack[:len(stack)-1]
			}
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		}
	}
}
