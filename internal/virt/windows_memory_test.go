// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/model"
)

type winAgent struct {
	visible int64
	exit    int
	called  []string
}

func (a *winAgent) Run(ctx context.Context, cmd string, args ...string) ([]byte, error) {
	var q struct {
		Execute   string
		Arguments map[string]any
	}
	if len(args) < 6 || cmd != "virsh" || json.Unmarshal([]byte(args[len(args)-3]), &q) != nil {
		return nil, errors.New("unexpected request")
	}
	a.called = append(a.called, q.Execute)
	switch q.Execute {
	case "guest-get-memory-block-info":
		return nil, errors.New("not supported")
	case "guest-get-osinfo":
		return []byte(`{"return":{"id":"mswindows"}}`), nil
	case "guest-exec":
		if q.Arguments["path"] != `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe` {
			return nil, errors.New("unexpected executable")
		}
		return []byte(`{"return":{"pid":32}}`), nil
	case "guest-exec-status":
		return []byte(fmt.Sprintf(`{"return":{"exited":true,"exitcode":%d,"out-data":"%s"}}`, a.exit, base64.StdEncoding.EncodeToString([]byte(strconv.FormatInt(a.visible, 10))))), nil
	}
	return nil, errors.New("unexpected agent command")
}
func TestWindowsVisibilityAfterDIMM(t *testing.T) {
	p := model.Plan{Change: model.Change{Kind: "memory.hotplug", VMID: "12345678-1111-2222-3333-444444444444", Value: "512"}, Before: map[string]string{"visibleKiB": "4189020"}}
	for _, tc := range []struct {
		visible int64
		exit    int
		ok      bool
	}{{4713308, 0, true}, {4189020, 0, false}, {4713307, 0, false}, {4713308, 1, false}} {
		a := &winAgent{visible: tc.visible, exit: tc.exit}
		c := Client{Runner: a}
		s, ok := c.observeGuest(context.Background(), p)
		if ok != tc.ok || strings.Join(a.called, ",") != "guest-get-memory-block-info,guest-get-osinfo,guest-exec,guest-exec-status" {
			t.Fatal(s, ok, a.called)
		}
	}
}
