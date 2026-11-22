// SPDX-License-Identifier: GPL-2.0-only
package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
	"unraid-advanced-vm/internal/virt"
)

type Notice struct{ Event, Subject, Description, Severity string }

// No VM name, file path, guest content or raw command output is forwarded.
func TaskNotice(j model.Job) (Notice, bool) {
	if strings.HasPrefix(j.Key, "schedule:restore:") && j.State != "recovery_required" && j.State != "partial" {
		return Notice{}, false
	}
	scope, _, _ := strings.Cut(j.Plan.Change.Kind, ".")
	topic := map[string]string{"snapshot": "Snapshot", "backup": "Backup", "restore": "Recovery"}[scope]
	if topic == "" || !noticeID.MatchString(j.ID) {
		return Notice{}, false
	}
	severity, summary := "normal", "completed"
	switch j.State {
	case "succeeded":
	case "failed":
		severity, summary = "warning", "failed"
	case "partial", "recovery_required":
		severity, summary = "alert", "requires inspection"
	default:
		return Notice{}, false
	}
	return Notice{"Advanced VM " + j.ID + " " + j.State, topic + " task " + summary, "Open Advanced VM Tasks for task " + j.ID + ".", severity}, true
}

var noticeID = regexp.MustCompile("^[a-f0-9]{32}$")

type Notifier struct {
	enabled func() bool
	send    func(context.Context, Notice) error
	ctx     context.Context
	mu      sync.Mutex
	queue   []Notice
	active  bool
	status  string
}

func NewNotifier(ctx context.Context, enabled func() bool) *Notifier {
	return &Notifier{ctx: ctx, enabled: enabled, send: sendNotice}
}
func (n *Notifier) Status() string {
	if n == nil {
		return ""
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.status
}
func (n *Notifier) Clear() {
	if n == nil {
		return
	}
	n.mu.Lock()
	n.queue = nil
	n.mu.Unlock()
}
func (n *Notifier) Offer(v Notice) {
	if n == nil || !n.enabled() || n.ctx.Err() != nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.enabled() {
		return
	}
	if len(n.queue) >= 32 {
		n.status = "queue_full"
		return
	}
	n.queue = append(n.queue, v)
	if !n.active {
		n.active = true
		go n.deliver()
	}
}
func (n *Notifier) deliver() {
	for {
		n.mu.Lock()
		if len(n.queue) == 0 || n.ctx.Err() != nil || !n.enabled() {
			n.active = false
			n.queue = nil
			n.mu.Unlock()
			return
		}
		v := n.queue[0]
		n.queue = n.queue[1:]
		n.mu.Unlock()
		ctx, cancel := context.WithTimeout(n.ctx, 10*time.Second)
		err := n.send(ctx, v)
		cancel()
		n.mu.Lock()
		n.status = "submitted"
		if err != nil {
			n.status = "delivery_failed"
			if errors.Is(err, errNoticeStorage) {
				n.status = "storage_blocked"
			}
		}
		n.mu.Unlock()
	}
}

// Synchronous receipt lets the scheduler acknowledge its pool-backed notification outbox.
func (n *Notifier) DeliverRestore(ctx context.Context, id, vm string, recovered bool) error {
	if n == nil || !n.enabled() {
		return errors.New("Notifications are disabled.")
	}
	subject, severity := "Scheduled restore test overdue", "warning"
	if recovered {
		subject, severity = "Scheduled restore test recovered", "normal"
	}
	err := n.send(ctx, Notice{Event: "Advanced VM " + id, Subject: subject, Description: "VM " + vm + ". Open the restore test schedule in Advanced VM.", Severity: severity})
	n.mu.Lock()
	n.status = "submitted"
	if err != nil {
		n.status = "delivery_failed"
		if errors.Is(err, errNoticeStorage) {
			n.status = "storage_blocked"
		}
	}
	n.mu.Unlock()
	return err
}

var errNoticeStorage = errors.New("native notification storage must be RAM or a direct mounted data pool")

const noticePathPHP = `$docroot='/usr/local/emhttp';require "$docroot/webGui/include/Wrappers.php";$c=parse_plugin_cfg("dynamix",true);if(!is_array($c))exit(2);echo json_encode($c['notify']['path']??'/tmp/notifications');`

func CheckNoticeStorage(ctx context.Context) error {
	raw, e := (virt.ExecRunner{Limit: 8192, Timeout: 3 * time.Second}).Run(ctx, "php", "-d", "short_open_tag=1", "-r", noticePathPHP)
	var base string
	if e != nil || json.Unmarshal(raw, &base) != nil || !filepath.IsAbs(base) || filepath.Clean(base) != base {
		return errNoticeStorage
	}
	mounts, e := storage.SystemMounts()
	if e != nil {
		return errNoticeStorage
	}
	for _, p := range []string{base, filepath.Join(base, "archive"), filepath.Join(base, "unread")} {
		if !safeNoticeDirectory(p, mounts) {
			return errNoticeStorage
		}
	}
	return nil
}
func safeNoticeDirectory(p string, mounts []storage.Mount) bool {
	real, e := filepath.EvalSymlinks(p)
	if e != nil || real != p {
		return false
	}
	st, e := os.Stat(real)
	if e != nil || !st.IsDir() {
		return false
	}
	m, e := storage.Match(real, mounts)
	if e != nil {
		return false
	}
	for _, v := range mounts {
		if v.Path == "/boot" && m.Device == v.Device {
			return false
		}
	}
	if m.FS == "tmpfs" || m.FS == "ramfs" || m.FS == "rootfs" {
		return !storage.Within(real, "/mnt") && !storage.Within(real, "/boot")
	}
	_, e = storage.VerifyPool(real, mounts)
	return e == nil
}
func sendNotice(ctx context.Context, v Notice) error {
	if e := CheckNoticeStorage(ctx); e != nil {
		return e
	}
	cmd := exec.CommandContext(ctx, "/usr/local/emhttp/webGui/scripts/notify", "-e", v.Event, "-s", v.Subject, "-d", v.Description, "-i", v.Severity, "-l", "/VMs/AdvancedVM", "-x")
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C", "HOME=/root"}
	cmd.WaitDelay = time.Second
	return cmd.Run()
}
