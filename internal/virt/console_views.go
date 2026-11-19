// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var webPort = regexp.MustCompile(`\[PORT:([0-9]{1,5})\]`)

func guestWebURL(template, name, ip string) (string, error) {
	if len(template) > 2048 || strings.ContainsAny(template, "\\\r\n\t") {
		return "", errors.New("Invalid guest WebUI address.")
	}
	template = strings.ReplaceAll(template, "[VMNAME]", url.PathEscape(strings.ReplaceAll(name, " ", "-")))
	template = webPort.ReplaceAllString(template, "$1")
	if strings.Contains(template, "[IP]") {
		if ip == "" {
			return "", errors.New("The guest agent has not reported a usable IP address.")
		}
		if strings.Contains(ip, ":") {
			ip = "[" + ip + "]"
		}
		template = strings.ReplaceAll(template, "[IP]", ip)
	}
	u, err := url.Parse(template)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", errors.New("The configured guest WebUI requires an HTTP or HTTPS address.")
	}
	return u.String(), nil
}
func (c *Client) ConsoleView(ctx context.Context, id, view string) (any, error) {
	if view == "" || view == "browser" {
		return c.Console(ctx, id)
	}
	if view != "remote" && view != "rdp" && view != "webui" {
		return nil, errors.New("Unknown console viewer.")
	}
	vm, err := c.VM(ctx, id)
	if err != nil {
		return nil, err
	}
	if vm.State != "running" || vm.Active == nil {
		return nil, errors.New("Start the VM before opening its console.")
	}
	x, _, err := Parse(vm.ActiveXML)
	if err != nil {
		return nil, err
	}
	if view == "remote" {
		if len(x.Devices.Graphics) == 1 {
			g := x.Devices.Graphics[0]
			p, err := strconv.Atoi(g.Port)
			if err == nil && p > 0 && p <= 65535 && (g.Type == "vnc" || g.Type == "spice") {
				return consoleEndpoint{g.Type, p}, nil
			}
		}
		return nil, errors.New("No Remote Viewer display is available.")
	}
	ip := ""
	if view == "rdp" || strings.Contains(vm.WebUI, "[IP]") {
		instance, err := c.liveID(ctx, id)
		if err != nil {
			return nil, err
		}
		read, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		raw, err := c.guestInfo(read, instance, "interface")
		if err != nil {
			return nil, errors.New("The guest agent has not reported a usable IP address.")
		}
		for _, nic := range guestInterfaces(guestFields(raw)) {
			for _, value := range nic.Addresses {
				addr, _, _ := strings.Cut(value, "/")
				a, e := netip.ParseAddr(addr)
				if e == nil && a.IsGlobalUnicast() && (ip == "" || a.Is4() && strings.Contains(ip, ":")) {
					ip = a.String()
				}
			}
		}
		now, err := c.liveID(ctx, id)
		if err != nil || now != instance {
			return nil, errors.New("The running VM instance changed.")
		}
		if ip == "" {
			return nil, errors.New("The guest agent has not reported a usable IP address.")
		}
	}
	if view == "rdp" {
		return map[string]string{"ip": ip}, nil
	}
	link, err := guestWebURL(vm.WebUI, vm.Name, ip)
	if err != nil {
		return nil, err
	}
	return map[string]string{"url": link}, nil
}
