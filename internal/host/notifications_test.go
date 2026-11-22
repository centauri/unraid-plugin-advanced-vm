// SPDX-License-Identifier: GPL-2.0-only
package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

func TestProtectionNoticesAreOptInBoundedAndRedacted(t *testing.T) {
	j := model.Job{ID: model.ID(), State: "recovery_required", Plan: model.Plan{Change: model.Change{Kind: "snapshot.restore", Target: "private guest name"}, Before: map[string]string{"path": "/mnt/private"}}}
	v, ok := TaskNotice(j)
	if !ok || v.Severity != "alert" || strings.Contains(v.Description, "private") {
		t.Fatal(v)
	}
	for _, state := range []string{"queued", "running", "verifying"} {
		j.State = state
		if _, ok := TaskNotice(j); ok {
			t.Fatal(state)
		}
	}
	var enabled atomic.Bool
	n := NewNotifier(context.Background(), enabled.Load)
	var sent atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	n.send = func(context.Context, Notice) error {
		if sent.Add(1) == 1 {
			close(started)
			<-release
		}
		return errNoticeStorage
	}
	n.Offer(v)
	if n.active || sent.Load() != 0 {
		t.Fatal("disabled notifier started")
	}
	enabled.Store(true)
	n.Offer(v)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("not started")
	}
	for range 50 {
		n.Offer(v)
	}
	if n.Status() != "queue_full" {
		t.Fatal(n.Status())
	}
	enabled.Store(false)
	close(release)
	for deadline := time.Now().Add(time.Second); ; {
		n.mu.Lock()
		active := n.active
		n.mu.Unlock()
		if !active {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("did not drain")
		}
		time.Sleep(time.Millisecond)
	}
	if sent.Load() != 1 || n.Status() != "storage_blocked" {
		t.Fatal("queue retried or status missing", sent.Load(), n.Status())
	}
}
func TestNotificationStorageRejectsMissingSymlinkAndBootDevice(t *testing.T) {
	d := t.TempDir()
	if real, e := filepath.EvalSymlinks(d); e == nil {
		d = real
	}
	mounts := []storage.Mount{{Path: "/", FS: "tmpfs", Device: "0:1"}, {Path: "/boot", FS: "vfat", Device: "8:1"}}
	if !safeNoticeDirectory(d, mounts) {
		t.Fatal("RAM archive rejected")
	}
	m := append(mounts, storage.Mount{Path: d, FS: "tmpfs", Device: "8:1"})
	if safeNoticeDirectory(d, m) || safeNoticeDirectory(filepath.Join(d, "missing"), mounts) {
		t.Fatal("unsafe archive accepted")
	}
	alias := filepath.Join(d, "alias")
	if e := os.Symlink(d, alias); e != nil {
		t.Fatal(e)
	}
	if safeNoticeDirectory(alias, mounts) {
		t.Fatal("symlink accepted")
	}
}
func TestNativeNoticeStorageReadOnly(t *testing.T) {
	if os.Getenv("AVM_INSPECT_NATIVE_NOTICES") != "1" {
		t.Skip("explicit native read-only check required")
	}
	if e := CheckNoticeStorage(context.Background()); e != nil && !errors.Is(e, errNoticeStorage) {
		t.Fatal(e)
	} else if e != nil {
		t.Fatal("native archive is unavailable", e)
	}
}

func TestScheduledRestoreUsesIncidentNotifications(t *testing.T) {
	j := model.Job{ID: strings.Repeat("b", 32), Key: "schedule:restore:vm:2026-11-19", State: "succeeded", Plan: model.Plan{Change: model.Change{Kind: "restore.external-test"}}}
	if _, ok := TaskNotice(j); ok {
		t.Fatal("duplicate generic restore success notification")
	}
	j.State = "recovery_required"
	if n, ok := TaskNotice(j); !ok || n.Severity != "alert" {
		t.Fatal("cleanup recovery must remain visible")
	}
}
