// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// This fixed read-only probe checks the OS drive. It never requests a key or accepts commands from the API.
const windowsSecurityProbe = `$ErrorActionPreference='Stop'
$t=Get-Tpm
$v=Get-WmiObject -Namespace 'root\CIMV2\Security\MicrosoftVolumeEncryption' -Class Win32_EncryptableVolume -Filter ("DriveLetter='"+$env:SystemDrive+"'")
$p=$v.GetProtectionStatus();$l=$v.GetLockStatus();$c=$v.GetConversionStatus(0);$k=$v.GetKeyProtectors(1)
if($p.ReturnValue -ne 0 -or $l.ReturnValue -ne 0 -or $c.ReturnValue -ne 0 -or $k.ReturnValue -ne 0){exit 2}
[Console]::WriteLine((@{uuid=[string](Get-CimInstance Win32_ComputerSystemProduct).UUID;secure=[bool](Confirm-SecureBootUEFI);ready=[bool]($t.TpmPresent -and $t.TpmReady);protected=[bool]($p.ProtectionStatus -eq 1);unlocked=[bool]($l.LockStatus -eq 0);encrypted=[bool]($c.ConversionStatus -eq 1 -and $c.EncryptionPercentage -eq 100);tpmProtector=[bool](@($k.VolumeKeyProtectorID | Where-Object {$_}).Count -gt 0)} | ConvertTo-Json -Compress))`

func (c *Coordinator) cloudAgent(ctx context.Context, id, cmd string, args any, result any) error {
	req := map[string]any{"execute": cmd}
	if args != nil {
		req["arguments"] = args
	}
	raw, e := json.Marshal(req)
	if e != nil {
		return e
	}
	raw, e = c.Virt.Call(ctx, "qemu-agent-command", id, string(raw), "--timeout", "5")
	if e != nil {
		return e
	}
	var reply struct {
		Return json.RawMessage `json:"return"`
	}
	if json.Unmarshal(raw, &reply) != nil || len(reply.Return) == 0 {
		return errors.New("Guest agent response unavailable.")
	}
	return json.Unmarshal(reply.Return, result)
}
func (c *Coordinator) attestCloudGuest(parent context.Context, id, profile string) error {
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	var osInfo struct{ ID, Name string }
	for {
		if e := c.cloudAgent(ctx, id, "guest-get-osinfo", nil, &osInfo); e == nil && (osInfo.ID != "" || osInfo.Name != "") {
			break
		}
		select {
		case <-ctx.Done():
			return errors.New("Guest boot could not be confirmed before the timeout.")
		case <-time.After(2 * time.Second):
		}
	}
	if profile != "windows-secure" {
		return nil
	}
	if osInfo.ID != "mswindows" {
		return errors.New("The guest agent did not identify Windows.")
	}
	var process struct{ PID int }
	if e := c.cloudAgent(ctx, id, "guest-exec", map[string]any{"path": `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, "arg": []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", windowsSecurityProbe}, "capture-output": true}, &process); e != nil || process.PID <= 0 {
		return errors.New("Windows guest security inspection unavailable.")
	}
	for {
		var status struct {
			Exited    bool
			ExitCode  *int
			Data      string `json:"out-data"`
			Truncated bool   `json:"out-truncated"`
		}
		if e := c.cloudAgent(ctx, id, "guest-exec-status", map[string]int{"pid": process.PID}, &status); e != nil {
			return errors.New("Windows security check lost the guest agent.")
		}
		if status.Exited {
			raw, e := base64.StdEncoding.DecodeString(status.Data)
			var proof struct {
				UUID                                                        string
				Secure, Ready, Protected, Unlocked, Encrypted, TPMProtector bool
			}
			if status.ExitCode == nil || *status.ExitCode != 0 || e != nil || status.Truncated || len(raw) > 4096 || json.Unmarshal(raw, &proof) != nil || !strings.EqualFold(proof.UUID, id) || !proof.Secure || !proof.Ready || !proof.Protected || !proof.Unlocked || !proof.Encrypted || !proof.TPMProtector {
				return errors.New("Windows did not confirm Secure Boot, a ready TPM and a fully encrypted, unlocked OS volume with TPM protection.")
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("Windows security inspection timed out.")
		case <-time.After(time.Second):
		}
	}
}
