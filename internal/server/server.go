// SPDX-License-Identifier: GPL-2.0-only
package server

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unraid-advanced-vm/internal/backupcopy"
	"unraid-advanced-vm/internal/config"
	"unraid-advanced-vm/internal/fleet"
	"unraid-advanced-vm/internal/host"
	"unraid-advanced-vm/internal/incremental"
	"unraid-advanced-vm/internal/jobs"
	"unraid-advanced-vm/internal/journal"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/protection"
	"unraid-advanced-vm/internal/scheduler"
	"unraid-advanced-vm/internal/startup"
	"unraid-advanced-vm/internal/storage"
	"unraid-advanced-vm/internal/telemetry"
	"unraid-advanced-vm/internal/transfer"
	"unraid-advanced-vm/internal/virt"
)

const BuildVersion = "2026.11.22r-beta"

type API struct {
	transfers    transfer.Manager
	overviewSlot chan struct{}
	readSlots    chan struct{}
	growthSlots  chan struct{}
	notices      *host.Notifier

	schedules          *scheduler.Runner
	schedulePool       string
	noticeRetry        time.Time
	scheduleError      string
	stateHasUnresolved func(context.Context, string) (bool, error)
	mu                 sync.Mutex
	draining           bool
	Settings           *config.Store
	Virt               *virt.Client
	Collector          *telemetry.Collector
	engine             *jobs.Engine
	guard              *storage.Guard
	dir                *os.File
	pool               string
	ctx                context.Context
	Platform           host.Platform
	OSVersion          string
	Compatible         bool
}

func New(ctx context.Context, s *config.Store, v *virt.Client) *API {
	a := &API{overviewSlot: make(chan struct{}, 1), readSlots: make(chan struct{}, 3), growthSlots: make(chan struct{}, 2), Settings: s, Virt: v, ctx: ctx, stateHasUnresolved: func(ctx context.Context, path string) (bool, error) {
		busy, e := journal.UnresolvedInDirectory(ctx, path)
		if busy || e != nil {
			return busy, e
		}
		return protection.HasCheckpointRecords(ctx, path)
	}}
	a.configureBandwidth(s.Get())
	a.Collector = telemetry.NewCollector(s, v)
	a.notices = host.NewNotifier(ctx, func() bool { v := s.Get(); return v.Enabled && v.Notifications })
	a.Platform = host.DetectPlatform()
	if a.Platform.Unraid != "" {
		a.OSVersion = fmt.Sprintf("version=%q", a.Platform.Unraid)
	}
	a.Compatible = a.Platform.ServiceSupported
	return a
}
func (a *API) configureBandwidth(s config.Settings) {
	limits := make(map[string]transfer.Policy)
	for _, t := range s.BackupTargets {
		if t.Kind == "s3" {
			var limit transfer.Policy
			if t.Bandwidth != nil {
				limit = *t.Bandwidth
			}
			limits[t.ID] = limit
		}
	}
	a.transfers.Configure(limits)
}
func (a *API) addTransferProgress(jobs []model.Job) {
	for i := range jobs {
		jobs[i].Transfer = a.transfers.Snapshot(jobs[i].ID)
	}
}
func (a *API) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.draining = true
	if a.schedules != nil {
		a.schedules.Store.Close()
		a.schedules = nil
	}
	if a.engine != nil {
		a.engine.Stop()
		a.engine.Store.Close()
	}
	if a.dir != nil {
		a.dir.Close()
	}
}
func (a *API) ensure() error {
	if a.draining {
		return errors.New("service is stopping")
	}
	s := a.Settings.Get()
	if !s.Enabled {
		return errors.New("service is disabled")
	}
	if !a.Compatible {
		return errors.New("a supported Unraid 7.2+ host is required")
	}
	if s.StateDirectory == "" {
		return errors.New("select a mounted pool directory in Settings")
	}
	if a.engine != nil && a.pool == s.StateDirectory {
		return a.guard.Check()
	}
	if a.engine != nil && a.engine.Busy() {
		return errors.New("cannot change pool while jobs are active")
	}
	g, e := storage.Open(s.StateDirectory)
	if e != nil {
		return e
	}
	dir, e := g.Pin()
	if e != nil {
		return e
	}
	pinned := fmt.Sprintf("/proc/self/fd/%d", dir.Fd())
	store, e := journal.Open(filepath.Join(pinned, "operations.sqlite"), g.Check)
	if e != nil {
		dir.Close()
		return e
	}
	engine := jobs.New(store, &protection.Coordinator{MaintenanceJob: store.Get, ChainPolicy: func(id string) incremental.Retention {
		s := a.Settings.Get()
		if !s.Enabled || !s.AllowChanges {
			return incremental.Retention{}
		}
		return s.IncrementalRetention[id]
	}, CloudRetentionEnabled: func() bool { s := a.Settings.Get(); return s.Enabled && s.AllowChanges }, Transfers: &a.transfers, CopyTargets: func() []backupcopy.Target { return a.Settings.Get().BackupTargets }, MoveHost: host.ID(), MovePeers: func() []fleet.Peer { return a.Settings.Get().Hosts }, TransferDirectory: func() string { return a.Settings.Get().TransferDirectory }, MaintenanceEnabled: func() bool { s := a.Settings.Get(); return s.Enabled && s.AllowChanges }, StartupRules: func() startup.Rules { return a.Settings.Get().StartupRules }, TemplateDirectory: func() string { return a.Settings.Get().TemplateDirectory }, InstanceDirectory: func() string { return a.Settings.Get().InstanceDirectory }, SnapshotKeep: func(id string) int { return a.Settings.Get().SnapshotKeep(id) }, SnapshotWritable: a.snapshotWritable(), StateDirectory: func() string { return a.Settings.Get().StateDirectory }, Virt: a.Virt, CheckIdle: store.RetentionIdle, Unused: a.Virt.UnreferencedBackupFiles,
		BackupShutdownSeconds: func(id string) int {
			settings := a.Settings.Get()
			if !settings.Enabled || !settings.AllowChanges {
				return 0
			}
			return settings.BackupShutdownSeconds[strings.ToLower(id)]
		},
		Retention: func(id string) protection.RetentionPolicy { return retentionPolicy(a.Settings.Get(), host.ID(), id) }, BackupDirectory: func() string { return a.Settings.Get().BackupDirectory }, RestoreDirectory: func() string { return a.Settings.Get().RestoreDirectory }})
	engine.OnOutcome = func(j model.Job) {
		if n, ok := host.TaskNotice(j); ok {
			a.notices.Offer(n)
		}
	}
	if e = engine.Start(a.ctx); e != nil {
		store.Close()
		dir.Close()
		return e
	}
	if a.engine != nil {
		a.engine.Stop()
		a.engine.Store.Close()
	}
	if a.dir != nil {
		a.dir.Close()
	}
	a.guard = g
	a.dir = dir
	a.pool = s.StateDirectory
	a.engine = engine
	return nil
}

type settingsInput struct {
	config.Settings
	// Omission from an older client preserves the separate destination. An empty string restores the state directory.
	HistoryOverride *string `json:"historyDirectory"`
	// Older tabs must not erase external destinations when applying unrelated settings.
	BackupTargetsOverride *[]backupcopy.Target `json:"backupTargets"`
	RestoreTestsOverride  *[]scheduler.Spec    `json:"restoreTestSchedules"`
	CopySchedulesOverride *[]scheduler.Spec    `json:"copySchedules"`
}

type request struct {
	TargetID    string                  `json:"targetId"`
	Credentials *backupcopy.Credentials `json:"credentials,omitempty"`
	Enabled     bool                    `json:"enabled"`
	Action      string                  `json:"action"`
	Change      model.Change            `json:"change"`
	PlanID      string                  `json:"planId"`
	Key         string                  `json:"key"`
	JobID       string                  `json:"jobId"`
	Revision    string                  `json:"revision"`
	Recovery    string                  `json:"recovery"`
	Settings    *settingsInput          `json:"settings,omitempty"`
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" && r.URL.Path == "/v1/backup-target-test" {
		a.testBackupTarget(w, r)
		return
	}
	// Selection checks can traverse host metadata. Keep them out of the job/settings mutex.
	deviceCheck := r.Method == "POST" && r.URL.Path == "/v1/disk-device"
	if deviceCheck || (r.Method == "GET" && r.URL.Path == "/v1" && r.URL.Query().Get("resource") == "disk-growth") {
		select {
		case a.growthSlots <- struct{}{}:
			defer func() { <-a.growthSlots }()
		default:
			respond(w, 429, map[string]string{"error": "Another disk check is in progress. Try again shortly."})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		if deviceCheck {
			var ch model.Change
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
			dec.DisallowUnknownFields()
			if dec.Decode(&ch) != nil || dec.Decode(new(any)) != io.EOF || (ch.Kind != "disk.attach" && ch.Kind != "disk.detach" && !virt.StorageEdit(ch.Kind)) {
				respond(w, 400, map[string]string{"error": "Invalid disk selection"})
				return
			}
			// The observation is never registered with the engine and cannot be submitted.
			var p model.Plan
			var err error
			if virt.StorageEdit(ch.Kind) {
				p, err = a.Virt.ReviewResource(ctx, ch, "")
			} else {
				p, err = a.Virt.Preview(ctx, ch)
			}
			reason := ""
			if err != nil {
				reason = err.Error()
			}
			respond(w, 200, map[string]any{"change": ch, "revision": p.Revision, "available": err == nil, "reason": reason})
			return
		}
		result, err := a.Virt.GrowthGuidance(ctx, r.URL.Query().Get("vmId"), r.URL.Query().Get("target"))
		if err != nil {
			respond(w, 409, map[string]string{"error": err.Error()})
			return
		}
		respond(w, 200, result)
		return
	}
	if r.Method == "GET" && r.URL.Path == "/v1" && r.URL.Query().Get("resource") == "settings-storage" {
		respond(w, 200, a.settingsStorage(r.Context()))
		return
	}
	if r.Method == "GET" && r.URL.Path == "/v1" && r.URL.Query().Get("resource") == "hosts" {
		a.hostOverview(w, r)
		return
	}
	if r.Method == "GET" && r.URL.Path == "/v1" && (r.URL.Query().Get("resource") == "cloud-retention" || (r.URL.Query().Get("resource") == "external-backups" || r.URL.Query().Get("resource") == "external-chains") || r.URL.Query().Get("resource") == "backup-targets") {
		a.externalBackups(w, r)
		return
	}
	if r.Method == "GET" && r.URL.Path == "/v1" {
		q := r.URL.Query()
		resource := q.Get("resource")
		if resource == "overview-metrics" {
			s := a.Settings.Get()
			enabled := s.Enabled && s.Monitoring
			var samples []telemetry.Entry
			if enabled {
				// Two cached observations support rates. This read never starts a collection.
				samples = a.Collector.Metrics.Recent(2, 5<<20)
			}
			respond(w, 200, map[string]any{"enabled": enabled, "sampleSeconds": s.SampleSeconds, "samples": samples})
			return
		}
		if resource == "cloud-progress" {
			vmID := q.Get("vmId")
			if !virt.ValidUUID(vmID) {
				respond(w, 400, map[string]string{"error": "Invalid VM identity"})
				return
			}
			respond(w, 200, a.transfers.Active(strings.ToLower(vmID)))
			return
		}
		if resource == "disk-pools" {
			pools := map[string]uint64{}
			for _, p := range storage.HistoryPools() {
				pools[p] = storage.FreeBytes(p) >> 20
			}
			respond(w, 200, pools)
			return
		}
		if resource == "resource-overview" || resource == "usb" || resource == "metric-range" || resource == "guest-details" || resource == "guest-capacity" || resource == "hardware" || resource == "console" || resource == "history-status" {
			select {
			case a.readSlots <- struct{}{}:
				defer func() { <-a.readSlots }()
			default:
				respond(w, 429, map[string]string{"error": "Another VM read is in progress. Try again shortly."})
				return
			}
			var value any
			var err error
			if resource == "resource-overview" {
				ctx, cancel := context.WithTimeout(r.Context(), 28*time.Second)
				defer cancel()
				value, err = a.Virt.ResourceOverview(ctx)
			} else if resource == "usb" {
				value, err = a.Virt.USBInventory(r.Context())
			} else if resource == "history-status" {
				value = a.Collector.FlushStatus(r.Context())
			} else if resource == "console" {
				value, err = a.Virt.ConsoleView(r.Context(), q.Get("vmId"), q.Get("view"))
			} else if resource == "hardware" {
				value, err = host.InspectHardware(r.Context())
			} else if resource == "guest-capacity" {
				value, err = a.Virt.GuestCapacity(r.Context(), q.Get("vmId"))
			} else if resource == "guest-details" {
				value, err = a.Virt.GuestDetails(r.Context(), q.Get("vmId"))
			} else {
				value, err = a.Collector.Range(r.Context(), q.Get("vmId"), q.Get("window"), q.Get("source"))
			}
			if err != nil {
				respond(w, 400, map[string]string{"error": err.Error()})
				return
			}
			respond(w, 200, value)
			return
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	localEvent := r.URL.Path == "/v1/array-start" && r.Method == "POST"
	if r.URL.Path != "/v1" && !localEvent {
		respond(w, 404, map[string]string{"error": "Not found"})
		return
	}
	var value any
	var err error
	if r.Method == "GET" {
		switch r.URL.Query().Get("resource") {
		case "maintenance":
			value, err = a.maintenance(r.Context())
		case "schedules":
			value, err = a.scheduleStatus()
		case "status":
			value = map[string]any{"version": BuildVersion, "hostId": host.ID(), "osVersion": a.OSVersion, "compatible": a.Compatible, "platform": a.Platform, "stage": "beta", "metricsBytes": a.Collector.Metrics.Bytes(), "logsBytes": a.Collector.Logs.Bytes(), "externalTelemetry": false, "notificationStatus": a.notices.Status(), "debugUntil": a.Collector.DebugUntil(), "poolConfigured": a.Settings.Get().StateDirectory != "", "tasksBusy": a.engine != nil && a.engine.Busy()}
		case "transfers":
			value, err = protection.TransferInventory(r.Context(), a.Settings.Get().TransferDirectory)
		case "templates":
			value, err = protection.ReadInventory(r.Context(), a.Settings.Get().TemplateDirectory, "")
		case "backup-files":
			if err = a.ensure(); err == nil {
				var j model.Job
				j, err = a.engine.Store.Get(r.URL.Query().Get("taskId"))
				if err == nil && j.State != "succeeded" {
					err = errors.New("File recovery has not completed. Follow its status in Tasks.")
				}
				if err == nil {
					value, err = (&protection.Coordinator{}).ReadFileReport(j.Plan)
				}
			}
		case "backups":
			ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
			defer cancel()
			s := a.Settings.Get()
			var inventory protection.Inventory
			inventory, err = protection.ReadInventory(ctx, s.BackupDirectory, r.URL.Query().Get("vmId"))
			if err == nil {
				identity := host.ID()
				inventory.DescribeRetention(func(id string) protection.RetentionPolicy { return retentionPolicy(s, identity, id) })
			}
			value = inventory
		case "host-pairing":
			value, err = fleet.Pairing(a.Settings.Get().StateDirectory, false)

		case "snapshots":
			var timeline model.SnapshotInventory
			id := r.URL.Query().Get("vmId")
			timeline, err = a.Virt.Snapshots(r.Context(), id)
			if err != nil && virt.ValidUUID(id) {
				// An unreadable domain or service outage does not prove removal.
				ids, listErr := a.Virt.RegisteredIDs(r.Context())
				if listErr == nil && !slices.Contains(ids, strings.ToLower(id)) {
					timeline = model.SnapshotInventory{VMID: id, VMMissing: true, ObservedAt: time.Now().UTC(), Entries: []model.Snapshot{}, Warnings: []string{}}
					err = nil
				}
			}
			timeline.Writable = !timeline.VMMissing && a.snapshotWritable()
			if err == nil && timeline.Writable {
				points, e := protection.ManagedCheckpoints(a.Settings.Get().StateDirectory, timeline.VMID, a.Virt)
				if e != nil {
					timeline.Complete = false
					timeline.Warnings = append(timeline.Warnings, "Managed snapshot records require inspection.")
				} else if len(points) > 0 {
					timeline.OwnedName = points[0].Name
					for _, point := range points {
						timeline.ManagedNames = append(timeline.ManagedNames, point.Name)
						for i, row := range timeline.Entries {
							if point.MatchesSnapshot(row) {
								timeline.Entries[i].ManagedID = point.ID
							}
						}
					}
				}
			}
			value = timeline
		case "networks":
			value, err = a.Virt.Networks(r.Context())
		case "diagnostics":
			value = host.Inspect(r.Context(), a.Virt.Runner)
		case "settings":
			s := a.Settings.Get()
			value = struct {
				config.Settings
				Revision string `json:"revision"`
			}{s, config.Revision(s)}
		case "vm-ids":
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			value, err = a.Virt.RegisteredIDs(ctx)
		case "vms":
			ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
			defer cancel()
			value, err = a.Virt.List(ctx)
		case "protection-evidence":
			if a.Settings.Get().StateDirectory == "" {
				err = errors.New("Select an operation state directory first.")
			} else if err = a.ensure(); err == nil {
				ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
				defer cancel()
				value, err = a.engine.Store.ProtectionEvidence(ctx)
			}
		case "tasks", "task-history":
			q := r.URL.Query()
			vmID, taskID := q.Get("vmId"), q.Get("taskId")
			history := q.Get("resource") == "task-history"
			var before int64
			if vmID != "" && !virt.ValidUUID(vmID) {
				err = errors.New("invalid VM identity")
				break
			}
			if cursor := q.Get("before"); cursor != "" {
				before, err = strconv.ParseInt(cursor, 10, 64)
				if !history || err != nil || before < 1 || strconv.FormatInt(before, 10) != cursor {
					err = errors.New("invalid task history cursor")
					break
				}
			}
			if taskID != "" {
				if _, e := hex.DecodeString(taskID); !history || len(taskID) != 32 || e != nil || before != 0 {
					err = errors.New("invalid task identity")
					break
				}
			}
			if a.Settings.Get().StateDirectory == "" {
				if history {
					value = journal.HistoryPage{Jobs: []model.Job{}}
				} else {
					value = []model.Job{}
				}
			} else if err = a.ensure(); err == nil {
				ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
				defer cancel()
				if history {
					page, e := a.engine.Store.History(ctx, vmID, strings.ToLower(taskID), before)
					a.addTransferProgress(page.Jobs)
					value, err = page, e
				} else {
					jobs, e := a.engine.Store.Recent(ctx, vmID)
					a.addTransferProgress(jobs)
					value, err = jobs, e
				}
			}
		case "metrics":
			value = map[string]any{"enabled": a.Settings.Get().Monitoring, "samples": a.Collector.Metrics.Recent(120, 2<<20)}
		case "history":
			value, err = telemetry.ReadHistory(r.Context(), a.Settings.Get().HistoryPath(), r.URL.Query().Get("vmId"), r.URL.Query().Get("before"))
		case "logs":
			value = map[string]any{"enabled": a.Settings.Get().Logging, "entries": a.Collector.Logs.Recent(500, 1<<20)}
		default:
			respond(w, 404, map[string]string{"error": "Unknown resource"})
			return
		}
	} else if r.Method == "POST" {
		var req request
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
		d.DisallowUnknownFields()
		err = d.Decode(&req)
		if err == nil {
			var extra any
			if d.Decode(&extra) != io.EOF {
				err = errors.New("expected one JSON request")
			}
		}
		if err == nil {
			if (req.Action == "startup.array") != localEvent || (req.Action == "plan" && req.Change.Kind == "startup.start" && req.Change.Mode != "dependencies") {
				respond(w, 403, map[string]string{"error": "Native lifecycle action"})
				return
			}
			switch req.Action {
			case "backup-target.credentials":
				target, findErr := backupcopy.Find(a.Settings.Get().BackupTargets, req.TargetID)
				if findErr != nil {
					err = findErr
				} else if req.Credentials == nil {
					err = errors.New("S3 credentials are required.")
				} else {
					err = backupcopy.SaveCredentials(a.Settings.Get().StateDirectory, target, *req.Credentials)
					value = map[string]bool{"saved": err == nil}
				}
			case "hosts.copy-key":
				value, err = fleet.CopyPairing(a.Settings.Get().StateDirectory, host.ID())
			case "hosts.move-key":
				value, err = fleet.MovePairing(a.Settings.Get().StateDirectory, host.ID())
			case "hosts.identity":
				value, err = fleet.Pairing(a.Settings.Get().StateDirectory, true)
			case "settings.apply":
				if req.Settings == nil {
					err = errors.New("settings required")
					break
				}
				old := a.Settings.Get()
				req.Settings.RestoreTestSchedules = old.RestoreTestSchedules
				if req.Settings.RestoreTestsOverride != nil {
					req.Settings.RestoreTestSchedules = *req.Settings.RestoreTestsOverride
				}
				req.Settings.CopySchedules = old.CopySchedules
				if req.Settings.CopySchedulesOverride != nil {
					req.Settings.CopySchedules = *req.Settings.CopySchedulesOverride
				}
				req.Settings.BackupTargets = old.BackupTargets
				if req.Settings.BackupTargetsOverride != nil {
					req.Settings.BackupTargets = *req.Settings.BackupTargetsOverride
				}
				req.Settings.HistoryDirectory = old.HistoryDirectory
				if req.Settings.HistoryOverride != nil {
					req.Settings.HistoryDirectory = *req.Settings.HistoryOverride
				}
				// A pre-upgrade client may omit the new interval.
				if req.Settings.HistoryFlushHours == 0 {
					req.Settings.HistoryFlushHours = old.HistoryFlushHours
				}
				if req.Revision != config.Revision(old) {
					err = errors.New("settings changed; refresh before applying")
					break
				}
				if err = req.Settings.Validate(); err != nil {
					break
				}
				startupChanged := !reflect.DeepEqual(old.StartupRules, req.Settings.StartupRules)
				if startupChanged && len(req.Settings.StartupRules) > 0 {
					err = protection.CheckStartupOwnership(r.Context(), a.Virt, req.Settings.StartupRules.Roots(false))
					if err != nil {
						break
					}
				}
				if a.engine != nil && a.engine.Busy() && (startupChanged || old.StateDirectory != req.Settings.StateDirectory || old.BackupDirectory != req.Settings.BackupDirectory || old.RestoreDirectory != req.Settings.RestoreDirectory || old.TemplateDirectory != req.Settings.TemplateDirectory || old.InstanceDirectory != req.Settings.InstanceDirectory || old.TransferDirectory != req.Settings.TransferDirectory || !req.Settings.Enabled) {
					err = errors.New("wait for active tasks before changing service storage")
					break
				}
				if old.StateDirectory != "" && old.StateDirectory != req.Settings.StateDirectory {
					var unresolved bool
					unresolved, err = a.stateHasUnresolved(r.Context(), old.StateDirectory)
					if err != nil {
						err = fmt.Errorf("cannot inspect current recovery records; restore access to the existing state directory before changing it: %w", err)
						break
					}
					if unresolved {
						err = errors.New("resolve active or uncertain tasks and retire managed snapshots before changing the state directory")
						break
					}
				}
				// Check newly selected destinations. An unavailable unchanged pool
				// must not prevent disabling monitoring or a no-op Apply. Every
				// storage consumer still validates its own mount before I/O.
				retentionChanged := !reflect.DeepEqual(old.IncrementalRetention, req.Settings.IncrementalRetention)
				for id, keep := range req.Settings.RetainBackups {
					if old.RetainBackups[id] != keep {
						retentionChanged = true
						break
					}
				}
				if retentionChanged && host.ID() == "" {
					err = errors.New("host identity unavailable for backup retention")
					break
				}
				if req.Settings.StateDirectory != "" && (retentionChanged || old.StateDirectory != req.Settings.StateDirectory) {
					_, err = storage.Open(req.Settings.StateDirectory)
				}
				if err == nil && req.Settings.BackupDirectory != "" && (retentionChanged || old.BackupDirectory != req.Settings.BackupDirectory) {
					if _, err = storage.Open(req.Settings.BackupDirectory); err != nil {
						err = fmt.Errorf("backup directory: %w", err)
					}
				}

				for _, pair := range [][2]string{{old.TemplateDirectory, req.Settings.TemplateDirectory}, {old.InstanceDirectory, req.Settings.InstanceDirectory}, {old.TransferDirectory, req.Settings.TransferDirectory}} {
					if err == nil && pair[1] != "" && pair[0] != pair[1] {
						_, err = storage.Open(pair[1])
					}
				}
				if err == nil && req.Settings.RestoreDirectory != "" && old.RestoreDirectory != req.Settings.RestoreDirectory {
					if _, err = storage.Open(req.Settings.RestoreDirectory); err != nil {
						err = fmt.Errorf("restore directory: %w", err)
					}
				}

				if err == nil {
					for _, next := range req.Settings.Schedules() {
						if !next.Enabled {
							continue
						}
						same := false
						for _, previous := range old.Schedules() {
							if previous.Slot() == next.Slot() {
								a, _ := json.Marshal(previous)
								b, _ := json.Marshal(next)
								same = string(a) == string(b)
								break
							}
						}
						if !same {
							if _, err = storage.Open(req.Settings.StateDirectory); err != nil {
								break
							}
							if next.IsSnapshot() {
								if !a.snapshotWritable() {
									err = errors.New("snapshot schedules require a validated native catalogue adapter")
									break
								}
								continue
							}
							if _, err = storage.Open(req.Settings.BackupDirectory); err != nil {
								break
							}
						}
					}
				}
				if err == nil {
					var changed bool
					if path := req.Settings.HistoryPath(); path != "" && (path != old.HistoryPath() || !old.History && req.Settings.History) {
						if req.Settings.HistoryDirectory != "" && path != old.HistoryPath() {
							err = storage.PrepareHistoryDirectory(path)
						} else {
							_, err = storage.Open(path)
						}
					}
					if err == nil {
						changed, err = a.Settings.Apply(req.Settings.Settings)
					}
					value = map[string]bool{"changed": changed}
					if err == nil && changed {
						a.configureBandwidth(req.Settings.Settings)
						if !req.Settings.Notifications || !req.Settings.Enabled {
							a.notices.Clear()
						}
						a.Collector.Changed()
					}
				}
			case "startup.array":
				value, err = a.arrayStartup(r.Context(), req.Key)
			case "logging.debug":
				value = map[string]any{"until": a.Collector.Debug(req.Enabled)}
			case "service.drain":
				if a.engine != nil && a.engine.Busy() {
					err = errors.New("active tasks prevent stopping the service")
				} else {
					a.draining = true
					value = map[string]bool{"ready": true}
				}
			case "metrics.refresh":
				value, err = a.Collector.Read(r.Context())
			case "plan", "submit", "cancel", "resolve", "rollback.reconcile", "move.reconcile", "inspect", "backup.verify.plan", "backup.verify.submit":
				if strings.HasPrefix(req.Key, "schedule:") {
					err = errors.New("This task key is reserved for the scheduler.")
					break
				}
				if (req.Action == "plan" || req.Action == "submit" || req.Action == "rollback.reconcile" || req.Action == "move.reconcile") && !a.Settings.Get().AllowChanges {
					err = errors.New("VM changes are disabled in Settings")
					break
				}
				if err = a.ensure(); err != nil {
					break
				}
				switch req.Action {
				case "backup.verify.plan":
					if req.Change.Kind != "backup.verify" {
						err = errors.New("only backup integrity verification is accepted")
						break
					}
					value, err = a.engine.Preview(r.Context(), req.Change)
				case "backup.verify.submit":
					value, err = a.engine.SubmitReadOnly(r.Context(), req.PlanID, req.Key)
				case "plan":
					value, err = a.engine.Preview(r.Context(), req.Change)
				case "submit":
					value, err = a.engine.Submit(r.Context(), req.PlanID, req.Key)
				case "cancel":
					err = a.engine.Cancel(req.JobID)
					value = map[string]bool{"cancelled": err == nil}
				case "inspect":
					value, err = a.engine.Inspect(r.Context(), req.JobID)
				case "move.reconcile":
					err = a.engine.ReconcileMove(r.Context(), req.JobID, req.Revision, req.Recovery)
					value = map[string]bool{"resolved": err == nil}
				case "rollback.reconcile":
					err = a.engine.ReconcileRollback(r.Context(), req.JobID, req.Revision)
					value = map[string]bool{"resolved": err == nil}
				case "resolve":
					err = a.engine.Resolve(r.Context(), req.JobID, req.Revision)
					value = map[string]bool{"resolved": err == nil}
				}
			default:
				err = errors.New("unknown operation")
			}
		}
	} else {
		respond(w, 405, map[string]string{"error": "Method not allowed"})
		return
	}
	if err != nil {
		respond(w, 409, map[string]string{"error": err.Error()})
		return
	}
	respond(w, 200, value)
}

func retentionPolicy(s config.Settings, identity, id string) protection.RetentionPolicy {

	n := s.RetainBackups[strings.ToLower(id)]
	if !s.Enabled || !s.AllowChanges || n == 0 {
		return protection.RetentionPolicy{}
	}

	if identity == "" {
		return protection.RetentionPolicy{Keep: n}
	}
	return protection.RetentionPolicy{Keep: n, Owner: model.Revision("retention-v1", identity, s.StateDirectory, s.BackupDirectory, strings.ToLower(id))}
}

func (a *API) snapshotWritable() bool {
	return a.OSVersion == `version="7.3.4"` || a.OSVersion == "version=7.3.4"
}
