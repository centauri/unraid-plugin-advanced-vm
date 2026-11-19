// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type GuestInterface struct {
	Name      string   `json:"name"`
	Addresses []string `json:"addresses"`
}
type GuestDetails struct {
	Hostname   string           `json:"hostname,omitempty"`
	OS         string           `json:"os,omitempty"`
	Kernel     string           `json:"kernel,omitempty"`
	Interfaces []GuestInterface `json:"interfaces,omitempty"`
	Reported   []string         `json:"reported"`
}

// libvirt requires its normal local connection for virDomainGetGuestInfo,
// including these read-only guest observations.
func (c *Client) guestInfo(ctx context.Context, instance, category string) ([]byte, error) {
	return c.Call(ctx, "guestinfo", instance, "--"+category)
}

func guestFields(raw []byte) map[string]string {
	fields := map[string]string{}
	for _, l := range strings.Split(string(raw), "\n") {
		k, v, ok := strings.Cut(l, ":")
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if ok && len(k) <= 64 && len(v) <= 256 && strings.IndexFunc(v, unicode.IsControl) < 0 {
			fields[k] = v
		}
	}
	return fields
}
func guestInterfaces(f map[string]string) []GuestInterface {
	n, _ := strconv.Atoi(f["if.count"])
	var out []GuestInterface
	for i := 0; i < min(n, 64); i++ {
		prefix := "if." + strconv.Itoa(i) + "."
		iface := GuestInterface{Name: f[prefix+"name"], Addresses: []string{}}
		count, _ := strconv.Atoi(f[prefix+"addr.count"])
		for j := 0; j < min(count, 64); j++ {
			k := prefix + "addr." + strconv.Itoa(j) + "."
			ip, err := netip.ParseAddr(f[k+"addr"])
			if err != nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
				continue
			}
			address := ip.String()
			if bits, err := strconv.Atoi(f[k+"prefix"]); err == nil && bits >= 0 && bits <= ip.BitLen() {
				address = netip.PrefixFrom(ip, bits).String()
			}
			iface.Addresses = append(iface.Addresses, address)
		}
		if len(iface.Addresses) > 0 {
			out = append(out, iface)
		}
	}
	return out
}
func (c *Client) GuestDetails(parent context.Context, id string) (GuestDetails, error) {
	result := GuestDetails{Reported: []string{}}
	if !ValidUUID(id) {
		return result, errors.New("invalid VM identity")
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	instance, err := c.liveID(ctx, id)
	if err != nil {
		return result, errors.New("guest instance unavailable")
	}
	identity := func() bool {
		v, e := c.Call(ctx, "--readonly", "domuuid", instance)
		return e == nil && strings.EqualFold(strings.TrimSpace(string(v)), id)
	}
	if !identity() {
		return result, errors.New("guest instance changed")
	}
	// libvirt requires a normal connection for guestinfo. Only these three
	// read operations are exposed; guest data is never recorded in telemetry.
	for _, category := range []string{"hostname", "os", "interface"} {
		part, done := context.WithTimeout(ctx, 2500*time.Millisecond)
		raw, e := c.guestInfo(part, instance, category)
		done()
		if e != nil || len(raw) > 128<<10 {
			continue
		}
		f := guestFields(raw)
		switch category {
		case "hostname":
			result.Hostname = f["hostname"]
		case "os":
			result.OS = f["os.pretty-name"]
			if result.OS == "" {
				result.OS = strings.TrimSpace(f["os.name"] + " " + f["os.version"])
			}
			result.Kernel = f["os.kernel-release"]
		case "interface":
			result.Interfaces = guestInterfaces(f)
		}
		result.Reported = append(result.Reported, category)
	}
	if !identity() {
		return GuestDetails{}, errors.New("guest instance changed")
	}
	return result, nil
}
