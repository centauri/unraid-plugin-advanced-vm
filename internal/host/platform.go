// SPDX-License-Identifier: GPL-2.0-only
package host

import (
	"context"
	_ "embed"
	"encoding/json"
	"os/exec"
	"strings"
	"time"
)

//go:embed platform.awk
var platformDetector string

type Platform struct {
	Unraid           string `json:"unraid"`
	Distribution     string `json:"distribution"`
	Base             string `json:"base"`
	ServiceSupported bool   `json:"serviceSupported"`
	Reason           string `json:"reason"`
}

func DetectPlatform() Platform { return detectPlatform("") }

func detectPlatform(root string) Platform {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/awk", "-v", "root="+root, "-f", "-")
	cmd.Env = []string{"LC_ALL=C"}
	cmd.Stdin = strings.NewReader(platformDetector)
	data, err := cmd.Output()
	var result Platform
	if err != nil || json.Unmarshal(data, &result) != nil || result.Base == "" {
		return Platform{Base: "unknown", Reason: "Host platform detection failed. Service startup is disabled."}
	}
	return result
}
