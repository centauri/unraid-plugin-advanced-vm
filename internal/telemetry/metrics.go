// SPDX-License-Identifier: GPL-2.0-only
package telemetry

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
	"unraid-advanced-vm/internal/virt"
)

const metricResponseBudget = 2 << 20

// Read addresses each domain by UUID. domstats prints names even when called
// with UUID arguments: pairing a bulk result with a separate name inventory
// could assign samples to the wrong VM during rename/delete/recreate races.
func (c *Collector) Read(parent context.Context) (map[string]map[string]uint64, error) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	call := func(args ...string) ([]byte, error) {
		return c.Client.Call(ctx, append([]string{"--readonly"}, args...)...)
	}
	raw, err := call("list", "--all", "--uuid")
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(string(raw))
	if len(ids) > 1000 {
		return nil, errors.New("metric inventory exceeds supported size")
	}
	seen := map[string]bool{}
	for i, id := range ids {
		id = strings.ToLower(id)
		if !virt.ValidUUID(id) || seen[id] {
			return nil, errors.New("invalid metric inventory identity")
		}
		ids[i], seen[id] = id, true
	}
	out := map[string]map[string]uint64{}
	var mu sync.Mutex
	var workers sync.WaitGroup
	var firstError error
	next, used := 0, 2
	// Bound libvirt connections and subprocesses independently of VM/tab count.
	for worker := 0; worker < min(4, len(ids)); worker++ {
		workers.Go(func() {
			for {
				mu.Lock()
				if next == len(ids) || firstError != nil || ctx.Err() != nil {
					mu.Unlock()
					return
				}
				id := ids[next]
				next++
				mu.Unlock()
				raw, e := call("domstats", "--raw", "--state", "--cpu-total", "--vcpu", "--balloon", "--block", "--interface", id)
				var values map[string]uint64
				var cost int
				if e == nil {
					values, cost, e = parseMetrics(raw)
				}
				mu.Lock()
				if e == nil && used+cost+len(id)+8 > metricResponseBudget {
					e = errors.New("metric response budget exceeded")
				}
				if e != nil {
					if firstError == nil {
						firstError = e
						cancel()
					}
				} else {
					out[id] = values
					used += cost + len(id) + 8
				}
				mu.Unlock()
			}
		})
	}
	workers.Wait()
	if firstError != nil {
		return nil, firstError
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func parseMetrics(raw []byte) (map[string]uint64, int, error) {
	out := map[string]uint64{}
	records, cost := 0, 2
	vcpus := map[string]uint64{}
	devices := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Domain: '") {
			name := strings.TrimSuffix(strings.TrimPrefix(line, "Domain: '"), "'")
			// virsh can fall back from a missing UUID to a literal name. Such
			// a fallback necessarily prints that UUID-shaped name; reject it.
			if virt.ValidUUID(name) {
				return nil, 0, errors.New("UUID-shaped VM names are ambiguous for statistics")
			}
			records++
			if records > 1 {
				return nil, 0, errors.New("ambiguous domain statistics")
			}
			continue
		}
		if records == 0 {
			continue
		}
		kv := strings.SplitN(line, "=", 2)
		if len(kv) != 2 || len(kv[0]) > 128 {
			continue
		}
		key := kv[0]
		if key == "balloon.last_update" {
			key = "balloon.last-update"
		}
		parts := strings.Split(key, ".")
		if len(parts) == 3 {
			index, err := strconv.ParseUint(parts[1], 10, 16)
			if err == nil && strconv.FormatUint(index, 10) == parts[1] {
				if parts[0] == "vcpu" && parts[2] == "time" {
					v, err := strconv.ParseUint(kv[1], 10, 64)
					if _, exists := vcpus[key]; err != nil || exists || len(vcpus) >= 4096 {
						return nil, 0, errors.New("invalid vCPU time counter")
					}
					vcpus[key] = v
				}
				if (parts[0] == "net" || parts[0] == "block") && (parts[2] == "name" || parts[2] == "path") {
					if len(devices) >= 1024 {
						return nil, 0, errors.New("device inventory exceeds limit")
					}
					devices[key] = kv[1]
					continue
				}
			}
		}
		if strings.HasPrefix(key, "vcpu.") && key != "vcpu.current" {
			continue
		}
		valid := key != ""
		for _, ch := range key {
			if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '.' || ch == '_') {
				valid = false
				break
			}
		}
		// libvirt uses a hyphen in the balloon freshness timestamp.
		if !valid && key != "balloon.last-update" {
			continue
		}
		value, err := strconv.ParseUint(kv[1], 10, 64)
		if err != nil {
			continue
		} // Discard names, paths, negative and nonnumeric values.
		if _, duplicate := out[key]; duplicate {
			return nil, 0, errors.New("duplicate statistic")
		}
		if len(out) >= 512 {
			return nil, 0, errors.New("domain statistics exceed supported size")
		}
		out[key] = value
		cost += len(key) + len(kv[1]) + 4
	}
	if records != 1 {
		return nil, 0, errors.New("domain statistics missing")
	}
	// Keep a time total only for a complete vCPU set. Missing counters are not zero.
	if len(vcpus) > 0 && uint64(len(vcpus)) == out["vcpu.current"] {
		var sum uint64
		for _, v := range vcpus {
			if v > math.MaxUint64-sum {
				return nil, 0, errors.New("vCPU time overflow")
			}
			sum += v
		}
		out["vcpu.time.sum"] = sum
		cost += 40
	}
	// Keep path and interface names out of history. A change to the device
	// at a libvirt index must break the rate series across hotplug.
	for key, name := range devices {
		prefix, ok := strings.CutSuffix(key, ".name")
		if !ok {
			continue
		}
		identity := sha256.Sum256([]byte(name + "\x00" + devices[prefix+".path"]))
		out[prefix+".identity"] = binary.BigEndian.Uint64(identity[:8]) >> 16
		cost += len(prefix) + 30
	}
	return out, cost, nil
}
