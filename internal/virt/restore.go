// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"path/filepath"
	"sort"
	"strings"
)

type xmlEdit struct {
	start, end int
	text       string
}

func editElements(raw string, callbacks map[string]func(string, xml.StartElement) (string, error)) (string, error) {
	dec := xml.NewDecoder(strings.NewReader(raw))
	stack := []string{}
	starts := []int{}
	nodes := []xml.StartElement{}
	edits := []xmlEdit{}
	for {
		offset := int(dec.InputOffset())
		tok, e := dec.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return "", e
		}
		switch n := tok.(type) {
		case xml.StartElement:
			stack = append(stack, n.Name.Local)
			starts = append(starts, offset)
			nodes = append(nodes, n)
		case xml.EndElement:
			path := strings.Join(stack, "/")
			i := len(stack) - 1
			if callback, ok := callbacks[path]; ok {
				text, e := callback(raw[starts[i]:int(dec.InputOffset())], nodes[i])
				if e != nil {
					return "", e
				}
				edits = append(edits, xmlEdit{starts[i], int(dec.InputOffset()), text})
			}
			stack = stack[:i]
			starts = starts[:i]
			nodes = nodes[:i]
		}
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start > edits[j].start })
	previous := len(raw)
	for _, edit := range edits {
		if edit.end > previous {
			return "", errors.New("overlapping XML changes")
		}
		raw = raw[:edit.start] + edit.text + raw[edit.end:]
		previous = edit.start
	}
	return raw, nil
}
func leafXML(node xml.StartElement, text string, attrs map[string]string, remove map[string]bool) (string, error) {
	out := []xml.Attr{}
	for _, a := range node.Attr {
		if remove[a.Name.Local] {
			continue
		}
		if v, ok := attrs[a.Name.Local]; ok {
			a.Value = v
			delete(attrs, a.Name.Local)
		}
		out = append(out, a)
	}
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, xml.Attr{Name: xml.Name{Local: k}, Value: attrs[k]})
	}
	node.Attr = out
	var b bytes.Buffer
	e := xml.NewEncoder(&b)
	if err := e.EncodeToken(node); err != nil {
		return "", err
	}
	if text != "" {
		if err := e.EncodeToken(xml.CharData(text)); err != nil {
			return "", err
		}
	}
	if err := e.EncodeToken(node.End()); err != nil {
		return "", err
	}
	if err := e.Flush(); err != nil {
		return "", err
	}
	return b.String(), nil
}

// RestoreDefinition produces an isolated validation definition, without defining
// or starting it. Unknown/unrelated XML bytes survive; interfaces are removed so
// a later deliberate boot cannot use the original guest's network identity.
func RestoreDefinition(raw, id, name, directory string, disks map[string]string) (string, error) {
	return restoreDefinition(raw, id, name, directory, disks, id, false)
}

// Restore the original libvirt identity while giving supported guests a new
// generation ID so that the guest can detect restoration from an older point.
func OriginalDefinition(raw, id, name, directory string, disks map[string]string, generation string) (string, error) {
	return restoreDefinition(raw, id, name, directory, disks, generation, true)
}

func restoreDefinition(raw, id, name, directory string, disks map[string]string, generation string, original bool) (string, error) {
	x, loader, nvram, e := BackupDefinition(raw)
	if e != nil {
		return "", e
	}
	if !ValidUUID(id) || !ValidUUID(generation) || (strings.EqualFold(x.UUID, id) != original) || (original && x.Name != name) || name == "" || len(name) > 200 || strings.ContainsAny(name, "/\x00\r\n") || referencePath(directory) != nil {
		return "", errors.New("invalid restore identity")
	}
	count := 0
	for _, d := range x.Devices.Disks {
		if d.Device == "disk" {
			count++
			if filename, ok := disks[d.Target.Dev]; !ok || filepath.Base(filename) != filename || filename == "." || filename == ".." {
				return "", errors.New("restore disk mapping is incomplete")
			}
		}
	}
	if count != len(disks) {
		return "", errors.New("restore has extra disk mappings")
	}
	leaf := func(text string) func(string, xml.StartElement) (string, error) {
		return func(_ string, n xml.StartElement) (string, error) { return leafXML(n, text, nil, nil) }
	}
	callbacks := map[string]func(string, xml.StartElement) (string, error){"domain/name": leaf(name), "domain/uuid": leaf(id), "domain/genid": leaf(generation), "domain/devices/interface": func(string, xml.StartElement) (string, error) { return "", nil }, "domain/devices/disk": func(disk string, n xml.StartElement) (string, error) {
		var d struct {
			Device string `xml:"device,attr"`
			Target struct {
				Dev string `xml:"dev,attr"`
			} `xml:"target"`
		}
		if xml.Unmarshal([]byte(disk), &d) != nil {
			return "", errors.New("invalid restore disk")
		}
		if d.Device != "disk" {
			return disk, nil
		}
		return editElements(disk, map[string]func(string, xml.StartElement) (string, error){
			"disk/driver": func(_ string, n xml.StartElement) (string, error) {
				return leafXML(n, "", map[string]string{"type": "raw"}, nil)
			},
			"disk/source": func(_ string, n xml.StartElement) (string, error) {
				return leafXML(n, "", map[string]string{"file": filepath.Join(directory, disks[d.Target.Dev])}, nil)
			},
			"disk/backingStore": func(string, xml.StartElement) (string, error) { return "", nil },
		})
	}}
	tpm, e := SoftwareTPM(raw)
	if e != nil {
		return "", e
	}
	if original || tpm != nil {
		raw, e = isolatedTPMDevices(raw)
		if e != nil {
			return "", e
		}
	}
	if original {
		callbacks["domain/devices/interface"] = recoveryInterface
	}
	if tpm != nil {
		callbacks["domain/devices/tpm/backend"] = tpmBackendAt(directory)
	}
	if loader != "" {
		callbacks["domain/os/loader"] = leaf(filepath.Join(directory, "firmware.bin"))
	}
	if nvram != "" {
		callbacks["domain/os/nvram"] = func(_ string, n xml.StartElement) (string, error) {
			return leafXML(n, filepath.Join(directory, "nvram.bin"), nil, map[string]bool{"template": true, "templateFormat": true})
		}
	}
	result, e := editElements(raw, callbacks)
	if e != nil {
		return "", e
	}
	restored, definition, e := Parse(result)
	if e != nil || restored.UUID != id || restored.Name != name || (!original && len(definition.NICs) != 0) {
		return "", errors.New("restore definition did not validate")
	}
	for _, d := range definition.Disks {
		if d.Source != filepath.Join(directory, disks[d.Target]) || d.Format != "raw" || d.Backing {
			return "", errors.New("restored disk mapping did not validate")
		}
	}
	return result, nil
}

func tpmBackendAt(directory string) func(string, xml.StartElement) (string, error) {
	return func(backend string, n xml.StartElement) (string, error) {
		data, e := editElements(backend, map[string]func(string, xml.StartElement) (string, error){"backend/source": func(string, xml.StartElement) (string, error) { return "", nil }})
		if e != nil {
			return "", e
		}
		source, e := leafXML(xml.StartElement{Name: xml.Name{Local: "source"}}, "", map[string]string{"type": "dir", "path": filepath.Join(directory, "swtpm")}, nil)
		if e != nil {
			return "", e
		}
		i := strings.IndexByte(data, '>')
		if i < 0 {
			return "", errors.New("invalid TPM backend")
		}
		if strings.HasSuffix(data[:i], "/") {
			return data[:i-1] + ">" + source + "</backend>", nil
		}
		return data[:i+1] + source + data[i+1:], nil
	}
}
