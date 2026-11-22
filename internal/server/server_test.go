package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/backupcopy"
	"unraid-advanced-vm/internal/config"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/scheduler"
	"unraid-advanced-vm/internal/virt"
)

type denyRunner struct{ calls int }

func (r *denyRunner) Run(context.Context, string, ...string) ([]byte, error) {
	r.calls++
	return nil, nil
}
func TestRequestBoundaryAndNoopSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, _ := config.Open(path)
	r := &denyRunner{}
	api := New(context.Background(), s, &virt.Client{Runner: r})
	defer api.Close()
	request := func(method, path, body string) int {
		w := httptest.NewRecorder()
		api.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w.Code
	}
	for _, body := range []string{`{"action":"execute","command":"rm -rf /"}`, `{"action":"settings.apply","settings":{}}`, `{"action":"plan","change":{"kind":"disk.grow"}}`, `{"action":"metrics.refresh"} {}`} {
		if code := request("POST", "/v1", body); code != 409 {
			t.Fatalf("unsafe request accepted: %s (%d)", body, code)
		}
	}
	if request("GET", "/v1?resource=disk-growth&vmId=invalid&target=hdc", "") != 409 {
		t.Fatal("invalid growth inspection identity accepted")
	}
	if request("GET", "/v1?resource=snapshots&vmId=invalid", "") != 409 {
		t.Fatal("invalid snapshot identity accepted")
	}
	if request("GET", "/v1?resource=backups&vmId=invalid", "") != 409 {
		t.Fatal("invalid backup identity accepted")
	}
	if request("GET", "/v1?resource=backups", "") != 200 {
		t.Fatal("unconfigured backup inventory failed")
	}
	for _, query := range []string{"vmId=invalid", "before=-1", "before=0001", "before=9223372036854775808", "taskId=bad", "taskId=" + strings.Repeat("a", 32) + "&before=1"} {
		if code := request("GET", "/v1?resource=task-history&"+query, ""); code == 200 {
			t.Fatalf("invalid task query accepted: %s", query)
		}
	}
	w := httptest.NewRecorder()
	api.ServeHTTP(w, httptest.NewRequest("GET", "/v1?resource=task-history", nil))
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"jobs":[]}` {
		t.Fatal(w.Code, w.Body.String())
	}
	if r.calls != 0 {
		t.Fatal("invalid requests executed a command")
	}
	if request("GET", "/v1?resource=execute", "") != 404 || request("DELETE", "/v1", "") != 405 {
		t.Fatal("method/resource boundary failed")
	}
	payload := map[string]any{"action": "settings.apply", "revision": config.Revision(s.Get()), "settings": s.Get()}
	b, _ := json.Marshal(payload)
	if request("POST", "/v1", string(b)) != 200 {
		t.Fatal("no-op Apply rejected")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("no-op Apply wrote configuration")
	}
	changed := s.Get()
	changed.Logging = false
	payload["settings"] = changed
	b, _ = json.Marshal(payload)
	if request("POST", "/v1", string(b)) != 200 {
		t.Fatal("changed Apply rejected")
	}
	if request("POST", "/v1", string(b)) != 409 {
		t.Fatal("stale browser settings overwrote current configuration")
	}
}

func TestUnavailableDestinationsDoNotBlockUnrelatedSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, _ := config.Open(path)
	v := s.Get()
	// Previously selected pools can be absent after restart. Loading this
	// configuration must not create directories or prevent disabling producers.
	v.StateDirectory = "/mnt/avm-missing-fixture/state"
	v.BackupDirectory = "/mnt/avm-missing-fixture/backups"
	if _, err := s.Apply(v); err != nil {
		t.Fatal(err)
	}
	runner := &denyRunner{}
	a := New(context.Background(), s, &virt.Client{Runner: runner})
	defer a.Close()
	apply := func(next config.Settings) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]any{"action": "settings.apply", "revision": config.Revision(s.Get()), "settings": next})
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("POST", "/v1", strings.NewReader(string(b))))
		return w
	}
	before, _ := os.Stat(path)
	w := apply(v)
	after, _ := os.Stat(path)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"changed":false`) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("unavailable unchanged pools blocked no-op", w.Body.String())
	}
	v.Monitoring = false
	if w := apply(v); w.Code != 200 {
		t.Fatal("cannot disable monitoring while pools absent", w.Body.String())
	}
	for _, invalid := range []string{t.TempDir(), "/boot/config/plugins/backups", "/mnt/avm-missing-fixture/new-backups"} {
		next := v
		next.BackupDirectory = invalid
		before, _ = os.Stat(path)
		w := apply(next)
		after, _ = os.Stat(path)
		if w.Code != 409 || !strings.Contains(w.Body.String(), "backup directory") || s.Get().BackupDirectory != v.BackupDirectory || !before.ModTime().Equal(after.ModTime()) {
			t.Fatal("invalid new destination affected configuration", w.Body.String())
		}
	}
	if runner.calls != 0 {
		t.Fatal("settings applied a hypervisor command")
	}
}

func TestStateDirectoryCannotAbandonRecoveryRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	settings, err := config.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	original := settings.Get()
	original.StateDirectory = "/mnt/avm-test-fixture/state"
	if _, err = settings.Apply(original); err != nil {
		t.Fatal(err)
	}
	runner := &denyRunner{}
	api := New(context.Background(), settings, &virt.Client{Runner: runner})
	defer api.Close()
	calls := 0
	pending := true
	var inspectErr error
	api.stateHasUnresolved = func(_ context.Context, directory string) (bool, error) {
		calls++
		if directory != original.StateDirectory {
			t.Fatal("inspected new directory instead of current recovery storage")
		}
		return pending, inspectErr
	}
	apply := func(next config.Settings) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"action": "settings.apply", "revision": config.Revision(settings.Get()), "settings": next})
		response := httptest.NewRecorder()
		api.ServeHTTP(response, httptest.NewRequest("POST", "/v1", strings.NewReader(string(body))))
		return response
	}
	for _, directory := range []string{"", "/mnt/avm-test-fixture/replacement"} {
		next := settings.Get()
		next.StateDirectory = directory
		before, _ := os.Stat(path)
		response := apply(next)
		after, _ := os.Stat(path)
		if response.Code != 409 || !strings.Contains(response.Body.String(), "resolve active or uncertain") || settings.Get().StateDirectory != original.StateDirectory || !before.ModTime().Equal(after.ModTime()) {
			t.Fatal("state switch abandoned unresolved tasks", response.Body.String())
		}
	}
	pending = false
	inspectErr = errors.New("pool unavailable")
	next := settings.Get()
	next.StateDirectory = ""
	if response := apply(next); response.Code != 409 || !strings.Contains(response.Body.String(), "cannot inspect current recovery records") {
		t.Fatal("unavailable journal was abandoned", response.Body.String())
	}
	// Storage failure must still allow no-op Apply and disabling producers/service.
	beforeCalls := calls
	if response := apply(settings.Get()); response.Code != 200 || !strings.Contains(response.Body.String(), `"changed":false`) {
		t.Fatal("no-op Apply blocked")
	}
	next = settings.Get()
	next.Monitoring = false
	next.Enabled = false
	if response := apply(next); response.Code != 200 || calls != beforeCalls {
		t.Fatal("unavailable journal blocked disabling producers", response.Body.String())
	}
	next.StateDirectory = ""
	if response := apply(next); response.Code != 409 {
		t.Fatal("disabling service bypassed recovery check")
	}
	inspectErr = nil
	if response := apply(next); response.Code != 200 || settings.Get().StateDirectory != "" {
		t.Fatal("resolved journal blocked an explicit switch", response.Body.String())
	}
	if runner.calls != 0 {
		t.Fatal("settings check sent a VM command")
	}
}

func TestHardwareDoesNotExecuteCommandsOrPersistSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := config.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	runner := &denyRunner{}
	a := New(context.Background(), s, &virt.Client{Runner: runner})
	defer a.Close()
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("GET", "/v1?resource=hardware", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"cpus":[`) || !strings.Contains(w.Body.String(), `"pci":[`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if runner.calls != 0 {
		t.Fatal("hardware request invoked a virtualization command")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("hardware request wrote configuration")
	}
	if c := a.Collector.Metrics.Bytes(); c != 0 {
		t.Fatal("hardware request collected statistics")
	}
}

func TestNetworksDoesNotCollectMetricsOrPersistSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	settings, err := config.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	runner := &denyRunner{}
	reads := 0
	client := &virt.Client{Runner: runner, NetworkReader: func(context.Context) (model.Networks, error) {
		reads++
		return model.Networks{Interfaces: []model.NetworkInterface{{Name: "br0", Index: 5, Bridge: true}}}, nil
	}}
	a := New(context.Background(), settings, client)
	defer a.Close()
	if reads != 0 {
		t.Fatal("network inventory ran in background")
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("GET", "/v1?resource=networks", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"br0"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if reads != 1 || runner.calls != 0 || a.Collector.Metrics.Bytes() != 0 {
		t.Fatal("explicit inventory collected unrelated state")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("network inventory wrote settings")
	}
}

func TestScheduleStatusWithoutConfigurationHasNoSideEffects(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	settings, _ := config.Open(path)
	runner := &denyRunner{}
	a := New(context.Background(), settings, &virt.Client{Runner: runner})
	defer a.Close()
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("GET", "/v1?resource=schedules", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"initialized":false`) {
		t.Fatal(w.Body.String())
	}
	if e := a.tickSchedules(context.Background(), time.Now()); e != nil {
		t.Fatal(e)
	}
	if runner.calls != 0 {
		t.Fatal("unconfigured scheduler ran commands")
	}
	if _, e := os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("status wrote settings")
	}
}

func TestScheduleEnableValidatesUnavailablePoolsButDisableStillWorks(t *testing.T) {
	settings, _ := config.Open(filepath.Join(t.TempDir(), "settings.json"))
	old := settings.Get()
	old.StateDirectory = "/mnt/avm-missing-fixture/state"
	old.BackupDirectory = "/mnt/avm-missing-fixture/backups"
	if _, e := settings.Apply(old); e != nil {
		t.Fatal(e)
	}
	runner := &denyRunner{}
	a := New(context.Background(), settings, &virt.Client{Runner: runner})
	defer a.Close()
	spec := scheduler.Spec{VMID: "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", Enabled: true, Time: "03:00", Timezone: "UTC", Weekdays: []int{1}}
	next := settings.Get()
	next.BackupSchedules = []scheduler.Spec{spec}
	apply := func(v config.Settings) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]any{"action": "settings.apply", "revision": config.Revision(settings.Get()), "settings": v})
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("POST", "/v1", strings.NewReader(string(b))))
		return w
	}
	if w := apply(next); w.Code != 409 {
		t.Fatal("unavailable pool enabled", w.Body.String())
	}
	// Simulate a previously valid saved schedule whose pool is currently gone.
	if _, e := settings.Apply(next); e != nil {
		t.Fatal(e)
	}
	next.BackupSchedules[0].Enabled = false
	if w := apply(next); w.Code != 200 {
		t.Fatal("pool loss prevented disabling", w.Body.String())
	}
	if runner.calls != 0 {
		t.Fatal("settings executed VM commands")
	}
}

func TestArrayStartupHasPrivateRouteAndDefaultsOff(t *testing.T) {
	s, _ := config.Open(filepath.Join(t.TempDir(), "settings.json"))
	r := &denyRunner{}
	a := New(context.Background(), s, &virt.Client{Runner: r})
	defer a.Close()
	for _, tc := range []struct {
		path, body string
		status     int
	}{
		{"/v1", `{"Action":"startup.array"}`, 403},
		{"/v1", `{"action":"plan","change":{"kind":"startup.start","mode":"array-start"}}`, 403},
		{"/v1/array-start", `{"action":"submit"}`, 403},
		{"/v1/array-start", `{"action":"startup.array","key":"fixture"}`, 200},
	} {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body)))
		if w.Code != tc.status || r.calls != 0 {
			t.Fatal(tc, w.Code, r.calls)
		}
		if tc.status == 200 && !strings.Contains(w.Body.String(), `"scheduled":false`) {
			t.Fatal(w.Body.String())
		}
	}
}

type schedulePowerProbe struct{ state, uuid string }

func (p schedulePowerProbe) Run(_ context.Context, exe string, args ...string) ([]byte, error) {
	if exe != "virsh" || strings.Join(args, " ") != "--connect qemu:///system --quiet --readonly domstate "+p.uuid {
		return nil, errors.New("unexpected scheduled power command")
	}
	return []byte(p.state), nil
}
func TestScheduledBackupHonorsOnlyThisVMsPowerPolicy(t *testing.T) {
	const allowed = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	const denied = "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee"
	store, err := config.Open(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	v := store.Get()
	v.BackupShutdownSeconds = map[string]int{allowed: 120}
	if _, err = store.Apply(v); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ uuid, state, capture, want string }{
		{allowed, "running", "", "graceful-full"}, {allowed, "shut off", "", "stopped-full"}, {denied, "running", "", "stopped-full"},
		{allowed, "running", "incremental-filesystem", "auto"}, {allowed, "running", "incremental-crash", "auto"}, {denied, "running", "incremental-crash", "auto"},
		{allowed, "running", "live-filesystem", "live-disks"}, {allowed, "running", "snapshot", "external"},
	} {
		a := API{Settings: store, Virt: &virt.Client{Runner: schedulePowerProbe{test.state, allowed}}}
		got, err := a.scheduledChange(context.Background(), scheduler.Spec{VMID: test.uuid, Capture: test.capture}, time.Now())
		if err != nil || got.Mode != test.want || got.VMID != test.uuid {
			t.Fatal(test, got, err)
		}
	}
}

func TestSettingsStorageOnlyInspectsConfiguredPaths(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "settings.json")
	settings, err := config.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s := settings.Get()
	s.StateDirectory = filepath.Join(root, "missing-state")
	s.TemplateDirectory = filepath.Join(root, "missing-templates")
	if _, err = settings.Apply(s); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	runner := &denyRunner{}
	a := New(context.Background(), settings, &virt.Client{Runner: runner})
	defer a.Close()
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("GET", "/v1?resource=settings-storage&path=/boot", nil))
	var got struct {
		Revision           string
		Failures           map[string]string
		StateChangeBlocked string
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || got.Revision != config.Revision(s) || len(got.Failures) != 2 || got.Failures["stateDirectory"] == "" || got.Failures["templateDirectory"] == "" || got.StateChangeBlocked != "state_unavailable" {
		t.Fatal(w.Code, got)
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || before.ModTime() != after.ModTime() || runner.calls != 0 || a.engine != nil {
		t.Fatal("Inspection changed service or settings", err)
	}
	for _, p := range []string{s.StateDirectory, s.TemplateDirectory} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatal("Inspection created storage", p)
		}
	}
}

// Settings from old cached tabs distinguish omission from an explicit empty list.
func TestExternalTargetSettingsPresence(t *testing.T) {
	for _, tc := range []struct {
		raw     string
		present bool
		length  int
	}{
		{`{"version":1}`, false, 0},
		{`{"backupTargets":[]}`, true, 0},
		{`{"backupTargets":[{"id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","kind":"nas","name":"NAS","path":"/mnt/remotes/nas"}]}`, true, 1},
	} {
		var input settingsInput
		if e := json.Unmarshal([]byte(tc.raw), &input); e != nil {
			t.Fatal(e)
		}
		if (input.BackupTargetsOverride != nil) != tc.present {
			t.Fatal("settings presence lost", tc.raw)
		}
		if tc.present && len(*input.BackupTargetsOverride) != tc.length {
			t.Fatal("settings lost")
		}
	}
	path := filepath.Join(t.TempDir(), "settings.json")
	cfg, _ := config.Open(path)
	a := New(context.Background(), cfg, &virt.Client{Runner: &denyRunner{}})
	defer a.Close()
	// Secret writes require a configured target and pool. Error responses contain no submitted secret.
	b, _ := json.Marshal(request{Action: "backup-target.credentials", TargetID: strings.Repeat("a", 32), Credentials: &backupcopy.Credentials{SecretKey: "private-test-secret"}})
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("POST", "/v1", strings.NewReader(string(b))))
	if w.Code != 409 || strings.Contains(w.Body.String(), "private-test-secret") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestOverviewReadsOnlyTwoRAMSamples(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := config.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	runner := &denyRunner{}
	a := New(context.Background(), s, &virt.Client{Runner: runner})
	defer a.Close()
	end := time.Now().UTC()
	for i := 0; i < 3; i++ {
		a.Collector.Metrics.Add(end.Add(time.Duration(i-2)*time.Minute), map[string]int{"sequence": i})
	}
	read := func() (bool, []struct{ Data map[string]int }) {
		t.Helper()
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("GET", "/v1?resource=overview-metrics", nil))
		var reply struct {
			Enabled bool
			Samples []struct{ Data map[string]int }
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		return reply.Enabled, reply.Samples
	}
	enabled, samples := read()
	if !enabled || len(samples) != 2 || samples[0].Data["sequence"] != 1 || samples[1].Data["sequence"] != 2 {
		t.Fatal("expected the newest pair", samples)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("reading telemetry wrote a settings file", err)
	}
	cfg := s.Get()
	cfg.Monitoring = false
	if _, err := s.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	if enabled, samples = read(); enabled || len(samples) != 0 || runner.calls != 0 {
		t.Fatal("reading the overview triggered collection or returned disabled measurements")
	}
}

type unreadableSnapshotDomain struct {
	list      string
	listError error
}

func (r unreadableSnapshotDomain) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	if strings.HasSuffix(strings.Join(args, " "), "--readonly list --all --uuid") {
		return []byte(r.list), r.listError
	}
	return nil, errors.New("cannot read domain")
}

func TestSnapshotRemovalRequiresConfirmedAbsentUUID(t *testing.T) {
	const uuid = "dc2915b8-d453-43c7-a27c-6565bb0d2282"
	for _, tc := range []struct {
		name    string
		runner  unreadableSnapshotDomain
		missing bool
	}{
		{"empty inventory", unreadableSnapshotDomain{}, true},
		{"other VM", unreadableSnapshotDomain{list: "9993b316-ec4f-4f4e-a723-66b0263f83f0\n"}, true},
		{"VM still registered", unreadableSnapshotDomain{list: strings.ToUpper(uuid)}, false},
		{"invalid inventory", unreadableSnapshotDomain{list: "incomplete"}, false},
		{"service offline", unreadableSnapshotDomain{listError: errors.New("offline")}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings, err := config.Open(filepath.Join(t.TempDir(), "settings.json"))
			if err != nil {
				t.Fatal(err)
			}
			a := New(context.Background(), settings, &virt.Client{Runner: tc.runner})
			defer a.Close()
			resp := httptest.NewRecorder()
			a.ServeHTTP(resp, httptest.NewRequest("GET", "/v1?resource=snapshots&vmId="+uuid, nil))
			if !tc.missing {
				if resp.Code != 409 {
					t.Fatalf("unexpected response: %d %s", resp.Code, resp.Body.String())
				}
				return
			}
			var result model.SnapshotInventory
			if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &result) != nil ||
				!result.VMMissing || result.VMID != uuid || result.Writable || result.Complete || len(result.Entries) != 0 {
				t.Fatalf("unexpected absence response: %d %s", resp.Code, resp.Body.String())
			}
		})
	}
}

func TestRegisteredVMIDsResponse(t *testing.T) {
	const id = "dc2915b8-d453-43c7-a27c-6565bb0d2282"
	for _, tc := range []struct {
		name   string
		output string
		want   string
	}{
		{"empty host", "", "[]"},
		{"same UUID in different cases", id + "\n" + strings.ToUpper(id), `["` + id + `"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings, err := config.Open(filepath.Join(t.TempDir(), "settings.json"))
			if err != nil {
				t.Fatal(err)
			}
			a := New(context.Background(), settings, &virt.Client{Runner: unreadableSnapshotDomain{list: tc.output}})
			defer a.Close()
			resp := httptest.NewRecorder()
			a.ServeHTTP(resp, httptest.NewRequest("GET", "/v1?resource=vm-ids", nil))
			if resp.Code != 200 || strings.TrimSpace(resp.Body.String()) != tc.want {
				t.Fatalf("unexpected VM inventory %d %s", resp.Code, resp.Body.String())
			}
		})
	}
}
