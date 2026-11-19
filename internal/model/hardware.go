// SPDX-License-Identifier: GPL-2.0-only
package model

// Only explicitly supported, non-secret fields are exposed to the WebGUI.
type HardwareField struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Value   string   `json:"value"`
	Choices []string `json:"choices,omitempty"`
	Minimum int      `json:"minimum,omitempty"`
	Maximum int      `json:"maximum,omitempty"`
}
type HardwareGroup struct {
	Key     string          `json:"key"`
	Title   string          `json:"title"`
	Help    string          `json:"help"`
	Reason  string          `json:"reason,omitempty"`
	Offline bool            `json:"offline"`
	Fields  []HardwareField `json:"fields"`
}

type NUMACell struct {
	CPUs      string `json:"cpus"`
	MemoryMiB int64  `json:"memoryMiB"`
}
