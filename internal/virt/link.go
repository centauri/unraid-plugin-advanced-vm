// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"strconv"
	"strings"
	"unraid-advanced-vm/internal/model"
)

func (c *Client) liveID(ctx context.Context, id string) (string, error) {
	raw, err := c.Call(ctx, "--readonly", "domid", id)
	if err != nil {
		return "", err
	}
	value := strings.TrimSpace(string(raw))
	n, err := strconv.ParseUint(value, 10, 32)
	if err != nil || n == 0 {
		return "", errors.New("running VM instance is unavailable")
	}
	return strconv.FormatUint(n, 10), nil
}

// domif-setlink without --config falls back to saved configuration on an
// inactive VM. Generate its XML without mutation, then explicitly require live.
func (c *Client) applyLiveLink(ctx context.Context, ch model.Change) error {
	if !ValidUUID(ch.VMID) || (ch.Value != "up" && ch.Value != "down") {
		return errors.New("invalid network link change")
	}
	runner, ok := c.Runner.(InputRunner)
	if !ok {
		return errors.New("explicit live device input is unavailable")
	}
	before, err := c.liveID(ctx, ch.VMID)
	if err != nil {
		return err
	}
	raw, err := c.Call(ctx, "--readonly", "domif-setlink", ch.VMID, ch.Target, ch.Value, "--print-xml")
	if err != nil {
		return err
	}
	if err = validateLinkXML(raw, ch); err != nil {
		return err
	}
	after, err := c.liveID(ctx, ch.VMID)
	if err != nil {
		return err
	}
	if before != after {
		return errors.New("running VM instance changed while preparing link update")
	}
	_, err = runner.RunInput(ctx, "virsh", raw, "--connect", "qemu:///system", "--quiet", "update-device", ch.VMID, "/dev/stdin", "--live")
	return err
}

func validateLinkXML(raw []byte, ch model.Change) error {
	if len(raw) == 0 || len(raw) > 2<<20 || bytes.Contains(raw, []byte("<!")) {
		return errors.New("invalid generated interface XML")
	}
	var device struct {
		XMLName xml.Name `xml:"interface"`
		MAC     []struct {
			Address string `xml:"address,attr"`
		} `xml:"mac"`
		Link []struct {
			State string `xml:"state,attr"`
		} `xml:"link"`
	}
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&device); err != nil {
		return errors.New("generated interface XML cannot be read")
	}
	if device.XMLName.Space != "" || len(device.MAC) != 1 || !strings.EqualFold(device.MAC[0].Address, ch.Target) || len(device.Link) != 1 || device.Link[0].State != ch.Value {
		return errors.New("generated interface does not match the reviewed target and link state")
	}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errors.New("invalid trailing interface XML")
		}
		if text, ok := token.(xml.CharData); !ok || len(bytes.TrimSpace(text)) != 0 {
			return errors.New("unexpected trailing interface content")
		}
	}
}
