// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

type importDisk struct {
	Source, Target, Bus, Format string
	Bytes                       int64
}
type appliance struct {
	CPUs     int
	Memory   int64
	Machine  string
	Disks    []importDisk
	Networks int
	Notes    []string
}

const envelopeNS = "http://schemas.dmtf.org/ovf/envelope/"

type item struct{ Type, Quantity, Units, Host, Connection, Subtype string }

// Do not let extension elements with the same local names replace CIM fields.
func readOVFItem(d *xml.Decoder, start xml.StartElement, notes map[string]bool) (item, error) {
	var v item
	fields := map[string]*string{"ResourceType": &v.Type, "VirtualQuantity": &v.Quantity, "AllocationUnits": &v.Units, "HostResource": &v.Host, "Connection": &v.Connection, "ResourceSubType": &v.Subtype}
	seen := map[string]bool{}
	for {
		t, err := d.Token()
		if err != nil {
			return v, err
		}
		switch n := t.(type) {
		case xml.EndElement:
			if n.Name == start.Name {
				return v, nil
			}
		case xml.StartElement:
			key := n.Name.Local
			if n.Name.Space != "http://schemas.dmtf.org/wbem/wscim/1/cim-schema/2/CIM_ResourceAllocationSettingData" {
				return v, fmt.Errorf("unsupported OVF item extension %q", key)
			}
			if seen[key] {
				return v, fmt.Errorf("duplicate OVF item field %q", key)
			}
			seen[key] = true
			if ref, ok := fields[key]; ok {
				if err = d.DecodeElement(ref, &n); err != nil {
					return v, err
				}
			} else {
				switch key {
				case "Caption", "Description", "InstanceID", "ElementName":
				default:
					notes["Omitted OVF item field "+key] = true
				}
				if err = d.Skip(); err != nil {
					return v, err
				}
			}
		}
	}
}

// Scan skipped descriptive sections too. Never interpret instructions, DTDs,
// executable domain extensions or unbounded nested input.
func checkOVFXML(raw []byte) error {
	if len(raw) > 512<<10 {
		return errors.New("OVF descriptor exceeds limit")
	}
	d := xml.NewDecoder(strings.NewReader(string(raw)))
	depth := 0
	for {
		t, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch n := t.(type) {
		case xml.Directive:
			return errors.New("OVF directives are unsupported")
		case xml.ProcInst:
			if n.Target != "xml" {
				return errors.New("OVF processing instructions are unsupported")
			}
		case xml.StartElement:
			depth++
			if depth > 32 || strings.Contains(n.Name.Space, "libvirt.org/schemas/domain/") {
				return errors.New("unsupported OVF nesting or executable extension")
			}
			keys := map[xml.Name]bool{}
			for _, a := range n.Attr {
				if keys[a.Name] {
					return errors.New("duplicate OVF attribute")
				}
				keys[a.Name] = true
			}
		case xml.EndElement:
			depth--
		}
	}
}

func parseOVF(raw []byte) (appliance, error) {
	a := appliance{Machine: "q35"}
	if err := checkOVFXML(raw); err != nil {
		return a, err
	}
	dec := xml.NewDecoder(strings.NewReader(string(raw)))
	var stack []string
	files := map[string]string{}
	disks := map[string]string{}
	var attached []string
	networks := map[string]bool{}
	var links []string
	notes := map[string]bool{}
	envelopes, systems, sections := 0, 0, 0
	for {
		tok, e := dec.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return a, e
		}
		switch n := tok.(type) {
		case xml.Directive:
			return a, errors.New("XML declarations with external data are unsupported")
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.StartElement:
			if len(stack) > 32 {
				return a, errors.New("OVF nesting limit exceeded")
			}
			stack = append(stack, n.Name.Local)
			path := strings.Join(stack, "/")
			attr := map[string]string{}
			for _, v := range n.Attr {
				if v.Name.Space == "" || strings.HasPrefix(v.Name.Space, envelopeNS) {
					attr[v.Name.Local] = v.Value
				}
			}
			if len(stack) == 1 && (n.Name.Local != "Envelope" || (n.Name.Space != envelopeNS+"1" && n.Name.Space != envelopeNS+"2")) {
				return a, errors.New("expected a DMTF OVF envelope")
			}
			switch path {
			case "Envelope":
				envelopes++
			case "Envelope/References", "Envelope/DiskSection", "Envelope/NetworkSection":
			case "Envelope/VirtualSystem":
				systems++
			case "Envelope/VirtualSystem/VirtualHardwareSection":
				sections++
			case "Envelope/References/File":
				id, href := attr["id"], attr["href"]
				if id == "" || files[id] != "" || !inputName.MatchString(href) || attr["compression"] != "" || attr["chunkSize"] != "" {
					return a, errors.New("invalid, external, compressed or duplicate OVF file")
				}
				files[id] = href
			case "Envelope/DiskSection/Disk":
				id, ref := attr["diskId"], attr["fileRef"]
				if id == "" || ref == "" || disks[id] != "" || attr["parentRef"] != "" {
					return a, errors.New("OVF requires independent declared disks")
				}
				disks[id] = ref
			case "Envelope/NetworkSection/Network":
				if attr["name"] == "" || networks[attr["name"]] {
					return a, errors.New("invalid OVF logical network")
				}
				networks[attr["name"]] = true
			case "Envelope/VirtualSystem/VirtualHardwareSection/Item":
				v, e := readOVFItem(dec, n, notes)
				if e != nil {
					return a, e
				}
				stack = stack[:len(stack)-1]
				if v.Subtype != "" {
					notes["Mapped hardware subtype "+v.Subtype] = true
				}
				switch strings.TrimSpace(v.Type) {
				case "3":
					if a.CPUs != 0 {
						return a, errors.New("duplicate OVF CPU specification")
					}
					a.CPUs, e = strconv.Atoi(strings.TrimSpace(v.Quantity))
					if e != nil || a.CPUs < 1 || a.CPUs > 256 {
						return a, errors.New("invalid OVF CPU count")
					}
				case "4":
					if a.Memory != 0 {
						return a, errors.New("duplicate OVF memory specification")
					}
					q, e := strconv.ParseInt(strings.TrimSpace(v.Quantity), 10, 32)
					if e != nil || q <= 0 {
						return a, errors.New("invalid OVF memory")
					}
					switch strings.ToLower(strings.TrimSpace(v.Units)) {
					case "byte * 2^20", "megabytes", "mib":
						a.Memory = q
					case "byte * 2^30", "gib":
						a.Memory = q * 1024
					default:
						return a, errors.New("unsupported OVF memory units")
					}
				case "17":
					id, ok := strings.CutPrefix(strings.TrimSpace(v.Host), "ovf:/disk/")
					if !ok || id == "" || slices.Contains(attached, id) {
						return a, errors.New("invalid OVF disk mapping")
					}
					attached = append(attached, id)
				case "10":
					links = append(links, strings.TrimSpace(v.Connection))
					a.Networks++
				case "5", "6", "20":
					notes["Storage controller mapped to VirtIO"] = true
				default:
					if attr["required"] != "false" {
						return a, fmt.Errorf("unsupported required OVF hardware resource %q", v.Type)
					}
					notes["Omitted optional hardware resource "+v.Type] = true
				}
			default:
				switch n.Name.Local {
				case "Info", "Name", "Description", "System", "OperatingSystemSection", "AnnotationSection", "VirtualSystemIdentifier", "VirtualSystemType", "InstanceID", "ElementName":
				default:
					if attr["required"] == "false" {
						notes["Omitted optional OVF element "+n.Name.Local] = true
					} else {
						return a, errors.New("unsupported OVF element: " + n.Name.Local)
					}
				}
				if e := dec.Skip(); e != nil {
					return a, e
				}
				stack = stack[:len(stack)-1]
			}
		}
	}
	if envelopes != 1 || systems != 1 || sections != 1 || a.CPUs < 1 || a.Memory < 32 || a.Memory > 1<<20 || len(attached) == 0 || len(attached) > 26 || len(attached) != len(disks) || len(files) != len(disks) || a.Networks > 8 {
		return a, errors.New("OVF requires one VM, bounded CPU and memory and complete disk mappings")
	}
	for _, v := range links {
		if v != "" && !networks[v] {
			return a, errors.New("unknown OVF logical network")
		}
		if v != "" {
			notes["Source network: "+v] = true
		}
	}
	seen := map[string]bool{}
	for i, id := range attached {
		name := files[disks[id]]
		format := inputFormat(name)
		if seen[name] || (format != "qcow2" && format != "raw" && format != "vmdk" && format != "vhdx") {
			return a, errors.New("OVF disk file is unsupported or shared")
		}
		seen[name] = true
		a.Disks = append(a.Disks, importDisk{Source: name, Format: format, Target: "vd" + string(rune('a'+i)), Bus: "virtio"})
	}
	for n := range notes {
		a.Notes = append(a.Notes, n)
	}
	slices.Sort(a.Notes)
	return a, nil
}
