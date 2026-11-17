// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"encoding/xml"
	"errors"
	"slices"
	"strings"
)

// Preserve native network identity without importing scripts, filters, host
// devices or external sockets via the saved interface fragment.
func recoveryInterface(raw string, n xml.StartElement) (string, error) {
	var node rollbackNode
	if xml.Unmarshal([]byte(raw), &node) != nil {
		return "", errors.New("unsupported recovery network interface")
	}
	kind := ""
	for _, a := range n.Attr {
		switch a.Name {
		case xml.Name{Local: "type"}:
			kind = a.Value
		case xml.Name{Local: "trustGuestRxFilters"}:
			if a.Value != "yes" && a.Value != "no" {
				return "", errors.New("unsupported guest RX filter policy")
			}
		default:
			return "", errors.New("unsupported recovery interface attribute")
		}
	}
	source, ok := map[string]string{"bridge": "bridge", "network": "network", "direct": "dev mode"}[kind]
	if !ok {
		return "", errors.New("unsupported recovery network backend")
	}
	allowed := map[string]string{"mac": "address", "model": "type", "source": source, "target": "dev", "address": "type domain bus slot function multifunction", "link": "state", "alias": "name", "boot": "order", "rom": "enabled bar"}
	seen := map[string]bool{}
	for _, child := range node.Children {
		name := child.XMLName.Local
		fields, ok := allowed[name]
		if !ok || seen[name] || child.XMLName.Space != "" || len(child.Children) != 0 || strings.TrimSpace(child.Text) != "" {
			return "", errors.New("unmapped recovery network element: " + name)
		}
		seen[name] = true
		for _, a := range child.Attr {
			if a.Name.Space != "" || !slices.Contains(strings.Fields(fields), a.Name.Local) {
				return "", errors.New("unmapped recovery network attribute")
			}
		}
	}
	if !seen["source"] || !seen["mac"] {
		return "", errors.New("recovery network requires its saved source and MAC")
	}
	return raw, nil
}
