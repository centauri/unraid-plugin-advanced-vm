// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"unraid-advanced-vm/internal/model"
)

func supportsMemoryReporting(d model.Definition) bool {
	switch d.BalloonModel {
	case "virtio", "virtio-transitional", "virtio-non-transitional":
		return true
	default:
		return false
	}
}

func (c *Client) applyMemoryReporting(ctx context.Context, p model.Plan, scope string) error {
	ch := p.Change
	if scope != "live" || ch.Mode != "live" || (ch.Value != "0" && ch.Value != "10") {
		return errors.New("Unsupported memory reporting change.")
	}
	if err := c.checkReviewedInstance(ctx, p); err != nil {
		return err
	}
	current, err := c.ReadScope(ctx, ch, scope)
	if err != nil {
		return err
	}
	if current != p.BeforeScopes[scope] || current.Extra != p.Before["liveInstance"] {
		return errors.New("The active memory reporting setting changed after review.")
	}
	// Use the reviewed domain ID so a restart cannot redirect this change to the next boot.
	_, err = c.Call(ctx, "dommemstat", current.Extra, "--period", ch.Value, "--live")
	return err
}
