// SPDX-License-Identifier: GPL-2.0-only
package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unraid-advanced-vm/internal/virt"
)

const Command = "avm-inventory-v1"
const ForcedCommand = "/usr/local/emhttp/plugins/unraid-advanced-vm/bin/avmd --serve-inventory"
const maxWire = 512 << 10

type VM struct {
	UUID      string `json:"uuid"`
	Name      string `json:"name"`
	State     string `json:"state"`
	CPUs      int    `json:"vcpus"`
	MemoryKiB int64  `json:"memoryKiB"`
}
type Snapshot struct {
	Schema int       `json:"schema"`
	HostID string    `json:"hostId"`
	Name   string    `json:"name"`
	OS     string    `json:"os"`
	Plugin string    `json:"plugin"`
	At     time.Time `json:"at"`
	VMs    []VM      `json:"vms"`
}

var identity = regexp.MustCompile(`^[a-f0-9]{64}$`)

func clean(s string, max int) bool {
	return strings.TrimSpace(s) != "" && len(s) <= max && strings.IndexFunc(s, unicode.IsControl) < 0
}
func (s Snapshot) validate() error {
	if s.Schema != 1 || !identity.MatchString(s.HostID) || !clean(s.Name, 253) || !clean(s.OS, 80) || !clean(s.Plugin, 80) || s.At.IsZero() || s.VMs == nil || len(s.VMs) > 1000 {
		return errors.New("invalid host inventory")
	}
	seen := map[string]bool{}
	for _, v := range s.VMs {
		if !virt.ValidUUID(v.UUID) || seen[strings.ToLower(v.UUID)] || !clean(v.Name, 256) || !clean(v.State, 48) || v.CPUs < 0 || v.CPUs > 65536 || v.MemoryKiB < 0 || v.MemoryKiB > 1<<46 {
			return errors.New("invalid remote VM inventory")
		}
		seen[strings.ToLower(v.UUID)] = true
	}
	return nil
}
func Collect(ctx context.Context, c *virt.Client, id, osVersion, plugin string) (Snapshot, error) {
	name, err := os.Hostname()
	if err != nil {
		return Snapshot{}, err
	}
	s := Snapshot{Schema: 1, HostID: id, Name: name, OS: strings.Trim(strings.TrimPrefix(osVersion, "version="), "\""), Plugin: plugin, VMs: []VM{}, At: time.Now().UTC()}
	ids, err := c.Call(ctx, "--readonly", "list", "--all", "--uuid")
	if err != nil {
		return s, err
	}
	list := strings.Fields(string(ids))
	if len(list) > 1000 {
		return s, errors.New("inventory exceeds supported size")
	}
	for _, id := range list {
		if !virt.ValidUUID(id) {
			return s, errors.New("invalid domain identity")
		}
		raw, err := c.Call(ctx, "--readonly", "dominfo", id)
		if err != nil {
			return s, errors.New("VM inventory changed or is unavailable")
		}
		fields := map[string]string{}
		for line := range strings.SplitSeq(string(raw), "\n") {
			k, v, ok := strings.Cut(line, ":")
			if ok {
				fields[k] = strings.TrimSpace(v)
			}
		}
		cpu, e := strconv.Atoi(fields["CPU(s)"])
		mem, units, ok := strings.Cut(fields["Used memory"], " ")
		size, err := strconv.ParseInt(mem, 10, 64)
		if !strings.EqualFold(fields["UUID"], id) || e != nil || err != nil || !ok || units != "KiB" {
			return s, errors.New("unsupported VM inventory format")
		}
		s.VMs = append(s.VMs, VM{id, fields["Name"], fields["State"], cpu, size})
	}
	return s, s.validate()
}
func decode(r io.Reader) (Snapshot, error) {
	var s Snapshot
	data, e := io.ReadAll(io.LimitReader(r, maxWire+1))
	if e != nil || len(data) > maxWire {
		return s, errors.New("remote inventory exceeded the supported limit")
	}
	if e = json.Unmarshal(data, &s); e != nil {
		return s, errors.New("remote inventory is not valid JSON")
	}
	return s, s.validate()
}
func Export(ctx context.Context, original string, w io.Writer, collect func(context.Context) (Snapshot, error)) error {
	if original != Command {
		return errors.New("only the read-only inventory command is allowed")
	}
	s, err := collect(ctx)
	if err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil || len(b) > maxWire {
		return fmt.Errorf("inventory exceeds the transport limit")
	}
	_, err = w.Write(append(b, '\n'))
	return err
}
