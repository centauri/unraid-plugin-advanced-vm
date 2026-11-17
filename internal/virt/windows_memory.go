// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
)

// Windows QGA has no Linux memory-block API. Read the memory visible to
// the guest OS using a fixed local query. No path or argument comes from a plan.
func (c *Client) windowsVisibleKiB(ctx context.Context, id string) (int64, error) {
	query := func(name string, args map[string]any, out any) error {
		cmd, _ := json.Marshal(struct {
			Execute   string         `json:"execute"`
			Arguments map[string]any `json:"arguments,omitempty"`
		}{name, args})
		raw, err := c.Call(ctx, "qemu-agent-command", id, string(cmd), "--timeout", "4")
		if err != nil || len(raw) > 32<<10 {
			return errors.New("Windows memory observation unavailable")
		}
		var response struct {
			Return json.RawMessage `json:"return"`
		}
		if json.Unmarshal(raw, &response) != nil || len(response.Return) == 0 || json.Unmarshal(response.Return, out) != nil {
			return errors.New("invalid Windows memory observation")
		}
		return nil
	}
	var osinfo struct{ ID string }
	if e := query("guest-get-osinfo", nil, &osinfo); e != nil || osinfo.ID != "mswindows" {
		return 0, errors.New("memory verification requires guest memory-block support or Windows guest-agent observation")
	}
	const script = `$ErrorActionPreference="Stop";[Console]::Write([int64](Get-CimInstance -ClassName Win32_OperatingSystem -Property TotalVisibleMemorySize -OperationTimeoutSec 4).TotalVisibleMemorySize)`
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var proc struct{ PID int }
	e := query("guest-exec", map[string]any{"path": `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, "arg": []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script}, "capture-output": true}, &proc)
	if e != nil || proc.PID <= 0 {
		return 0, errors.New("Windows memory verification requires the QEMU guest agent and its guest-exec permission")
	}
	for {
		var s struct {
			Exited    bool
			ExitCode  *int   `json:"exitcode"`
			Data      string `json:"out-data"`
			Truncated bool   `json:"out-truncated"`
		}
		if err := query("guest-exec-status", map[string]any{"pid": proc.PID}, &s); err != nil {
			return 0, err
		}
		if s.Exited {
			b, err := base64.StdEncoding.DecodeString(s.Data)
			n, parseErr := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
			if err != nil || parseErr != nil || s.Truncated || s.ExitCode == nil || *s.ExitCode != 0 || n <= 0 || n > 1<<42 {
				return 0, errors.New("Windows did not report valid visible memory")
			}
			return n, nil
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// This advisory describes a measured guest combination. Other editions and
// CPU models still use their own observed guest outcome.
func (c *Client) windowsCPUAdvisory(ctx context.Context, id string, d model.Definition) string {
	if d.Machine != "pc-i440fx-9.2" || d.CPUModel != "qemu64" {
		return ""
	}
	raw, e := c.Call(ctx, "qemu-agent-command", id, `{"execute":"guest-get-osinfo"}`, "--timeout", "3")
	var v struct {
		Return struct {
			ID    string
			Name  string `json:"pretty-name"`
			Build string `json:"kernel-release"`
		}
	}
	if e == nil && json.Unmarshal(raw, &v) == nil && v.Return.ID == "mswindows" && v.Return.Name == "Windows 10 IoT Enterprise LTSC 2021" && v.Return.Build == "19044" {
		return "windows_19044_cpu"
	}
	return ""
}
