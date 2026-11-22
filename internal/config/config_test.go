package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/backupcopy"
	"unraid-advanced-vm/internal/incremental"
	"unraid-advanced-vm/internal/scheduler"
)

func TestExplicitWritesOnly(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	s, e := Open(p)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(p); !os.IsNotExist(e) {
		t.Fatal("opening defaults wrote a file")
	}
	changed, e := s.Apply(s.Get())
	if e != nil || changed {
		t.Fatal("default Apply must be a no-op", e)
	}
	v := s.Get()
	v.Monitoring = false
	changed, e = s.Apply(v)
	if e != nil || !changed {
		t.Fatal(e)
	}
	before, _ := os.Stat(p)
	time.Sleep(time.Millisecond)
	changed, e = s.Apply(v)
	after, _ := os.Stat(p)
	if e != nil || changed || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("unchanged settings were written")
	}
	reopened, e := Open(p)
	if e != nil || reopened.Get().Monitoring {
		t.Fatal("settings did not survive reopening")
	}
}
func TestRejectInvalidAndSymlink(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	s, _ := Open(p)
	v := s.Get()
	v.SampleSeconds = 0
	if _, e := s.Apply(v); e == nil {
		t.Fatal("invalid interval accepted")
	}
	target := filepath.Join(t.TempDir(), "target")
	os.WriteFile(target, []byte("safe"), 0600)
	os.Symlink(target, p)
	if e := AtomicWrite(p, []byte("bad"), 0600); e == nil {
		t.Fatal("symlink accepted")
	}
	b, _ := os.ReadFile(target)
	if string(b) != "safe" {
		t.Fatal("symlink target changed")
	}
}

func TestIndependentBackupDestinationAndLegacySettings(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	legacy := []byte(`{"version":1,"enabled":true,"allowChanges":false,"stateDirectory":"/mnt/fast/avm/state","monitoring":false,"sampleSeconds":60,"logging":true,"history":false,"notifications":false,"organization":{}}`)
	if err := os.WriteFile(p, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(p)
	if s.Get().BackupDirectory != "" {
		t.Fatal("old settings gained an implicit backup destination")
	}
	if changed, err := s.Apply(s.Get()); err != nil || changed {
		t.Fatal("legacy no-op changed settings", err)
	}
	content, _ := os.ReadFile(p)
	after, _ := os.Stat(p)
	if string(content) != string(legacy) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("legacy settings were rewritten")
	}
	v := s.Get()
	v.BackupDirectory = "/mnt/bulk/avm/backups"
	if changed, err := s.Apply(v); err != nil || !changed {
		t.Fatal("backup selection not saved", err)
	}
	reopened, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.Get()
	if got.BackupDirectory != v.BackupDirectory || got.StateDirectory != "/mnt/fast/avm/state" || got.History {
		t.Fatal("backup selection changed state or enabled history")
	}
	before, _ = os.Stat(p)
	if changed, err := reopened.Apply(got); err != nil || changed {
		t.Fatal("unchanged backup selection wrote settings", err)
	}
	after, _ = os.Stat(p)
	if !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("no-op changed timestamp")
	}
	got.BackupDirectory = ""
	if changed, err := reopened.Apply(got); err != nil || !changed {
		t.Fatal("could not clear backup destination", err)
	}
	if reopened.Get().StateDirectory != v.StateDirectory {
		t.Fatal("clearing backups changed state destination")
	}
}

func TestStorageDestinationsCannotOverlap(t *testing.T) {
	for _, path := range []string{"relative/backups", "/mnt/bulk/../backups", "/mnt/fast/avm/state", "/mnt/fast/avm/state/backups", "/mnt/fast/avm", "/mnt/bulk/bad\x00path"} {
		t.Run(path, func(t *testing.T) {
			v := Defaults()
			v.StateDirectory = "/mnt/fast/avm/state"
			v.BackupDirectory = path
			if err := v.Validate(); err == nil {
				t.Fatal("unsafe destination accepted")
			}
		})
	}
	v := Defaults()
	v.StateDirectory = "/mnt/fast/avm/state"
	v.BackupDirectory = "/mnt/fast/avm/state-backups"
	if err := v.Validate(); err != nil {
		t.Fatal("separate sibling directory rejected", err)
	}
}

func TestRestoreDestinationCannotOverlapStateOrBackups(t *testing.T) {
	for _, restore := range []string{"/mnt/pool/state", "/mnt/pool/state/nested", "/mnt/pool/backups", "/mnt/pool"} {
		s := Defaults()
		s.StateDirectory = "/mnt/pool/state"
		s.BackupDirectory = "/mnt/pool/backups"
		s.RestoreDirectory = restore
		if s.Validate() == nil {
			t.Fatal("overlapping restore path admitted", restore)
		}
	}
	s := Defaults()
	s.StateDirectory = "/mnt/fast/state"
	s.BackupDirectory = "/mnt/bulk/backups"
	s.RestoreDirectory = "/mnt/fast/restore"
	if e := s.Validate(); e != nil {
		t.Fatal(e)
	}
}

func TestRetentionPolicyValidationAndExplicitNoop(t *testing.T) {
	const id = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	v := s.Get()
	v.StateDirectory = "/mnt/ssd/state"
	v.BackupDirectory = "/mnt/bulk/backups"
	for _, k := range []int{-1, 0, 101} {
		v.RetainBackups = map[string]int{id: k}
		if _, err = s.Apply(v); err == nil {
			t.Fatal(k)
		}
	}
	v.RetainBackups = map[string]int{id: 7}
	if changed, err := s.Apply(v); err != nil || !changed {
		t.Fatal(changed, err)
	}
	st, _ := os.Stat(path)
	v = s.Get()
	if changed, err := s.Apply(v); err != nil || changed {
		t.Fatal(changed, err)
	}
	now, _ := os.Stat(path)
	if !st.ModTime().Equal(now.ModTime()) || !os.SameFile(st, now) {
		t.Fatal("unchanged policy rewrote configuration")
	}
	delete(v.RetainBackups, id)
	if changed, err := s.Apply(v); err != nil || !changed {
		t.Fatal(changed, err)
	}
}

func TestSnapshotPoliciesArePerVMAndNeedOnlyStatePool(t *testing.T) {
	store, e := Open(filepath.Join(t.TempDir(), "settings.json"))
	if e != nil {
		t.Fatal(e)
	}
	s := store.Get()
	s.AllowChanges, s.Enabled = true, true
	s.StateDirectory = "/mnt/fast/state"
	one := scheduler.Spec{VMID: "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", Enabled: false, Capture: "snapshot", Time: "04:00", Timezone: "UTC", Weekdays: []int{1}, Keep: 3}
	two := one
	two.VMID, two.Keep, two.Enabled = "bbbbbbbb-cccc-dddd-eeee-ffffffffffff", 7, true
	s.SnapshotSchedules = []scheduler.Spec{one, two}
	if changed, e := store.Apply(s); e != nil || !changed {
		t.Fatal(e, changed)
	}
	got := store.Get()
	if got.SnapshotKeep(one.VMID) != 3 || got.SnapshotKeep(two.VMID) != 7 || got.SnapshotKeep("absent") != 0 {
		t.Fatal(got.SnapshotSchedules)
	}
	before, _ := os.Stat(store.path)
	if changed, e := store.Apply(got); e != nil || changed {
		t.Fatal(e, changed)
	}
	after, _ := os.Stat(store.path)
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("no-op snapshot policy rewrote boot configuration")
	}
	for _, count := range []int{-1, 0, 63} {
		got.SnapshotSchedules[0].Keep = count
		if got.Validate() == nil {
			t.Fatal(count)
		}
	}
	got.SnapshotSchedules[0] = one
	got.SnapshotSchedules[1] = one
	if got.Validate() == nil {
		t.Fatal("duplicate snapshot policy")
	}
	got.SnapshotSchedules = []scheduler.Spec{one}
	got.BackupSchedules = []scheduler.Spec{one}
	if got.Validate() == nil {
		t.Fatal("snapshot policy accepted in backup settings")
	}
}

func TestBackupDowntimeIsExplicitPerVM(t *testing.T) {
	const first = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	const second = "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee"
	path := filepath.Join(t.TempDir(), "settings.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	value := store.Get()
	if value.BackupShutdownSeconds[first] != 0 {
		t.Fatal("implicit backup downtime")
	}
	for _, bad := range []map[string]int{{"bad": 120}, {first: 0}, {first: 1801}} {
		value.BackupShutdownSeconds = bad
		if _, err = store.Apply(value); err == nil {
			t.Fatal("invalid downtime accepted", bad)
		}
	}
	value.BackupShutdownSeconds = map[string]int{first: 120}
	if _, err = store.Apply(value); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	policies := reopened.Get().BackupShutdownSeconds
	if policies[first] != 120 || policies[second] != 0 {
		t.Fatal("unexpected downtime policies", policies)
	}
}

func TestExistingSettingsAdoptTwelveHourHistoryWithoutWriting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	previous := []byte(`{"version":1,"sampleSeconds":60,"organization":{}}`)
	if err := os.WriteFile(path, previous, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil || s.Get().HistoryFlushHours != 12 {
		t.Fatal(err)
	}
	if changed, err := s.Apply(s.Get()); err != nil || changed {
		t.Fatal(changed, err)
	}
	body, err := os.ReadFile(path)
	if err != nil || string(body) != string(previous) {
		t.Fatal("legacy file was rewritten", err)
	}
}

func TestPoolHistoryPreferencesAcrossUpgrade(t *testing.T) {
	for _, test := range []struct {
		name     string
		fields   string
		enabled  bool
		interval int
	}{
		{"legacy without preference", "", false, 12},
		{"explicit opt out", `,"history":false,"historyFlushHours":8`, false, 8},
		{"existing opt in", `,"history":true,"historyFlushHours":24`, true, 24},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "settings.json")
			original := `{"version":1,"stateDirectory":"/mnt/test/state","sampleSeconds":60` + test.fields + "}"
			if e := os.WriteFile(p, []byte(original), 0600); e != nil {
				t.Fatal(e)
			}
			s, e := Open(p)
			if e != nil {
				t.Fatal(e)
			}
			if s.Get().History != test.enabled || s.Get().HistoryFlushHours != float64(test.interval) {
				t.Fatal("upgrade changed saved preferences")
			}
			got, e := os.ReadFile(p)
			if e != nil || string(got) != original {
				t.Fatal("upgrade rewrote settings")
			}
		})
	}
}

func TestHistoryIntervalAcceptsWholeMinutesAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, minutes := range []int{1, 7, 15, 60, 720, 1440} {
		settings := store.Get()
		settings.HistoryFlushHours = float64(minutes) / 60
		if _, err = store.Apply(settings); err != nil {
			t.Fatalf("apply %d minutes: %v", minutes, err)
		}
		store, err = Open(path)
		if err != nil || store.Get().HistoryMinutes() != minutes {
			t.Fatalf("reload %d minutes: %v", minutes, err)
		}
	}
	for _, minutes := range []float64{0, 0.5, 15.5, 1441} {
		settings := store.Get()
		settings.HistoryFlushHours = minutes / 60
		if _, err := store.Apply(settings); err == nil {
			t.Errorf("accepted invalid interval %v minutes", minutes)
		}
	}
}

func TestIncrementalRetentionIsOptInBoundedAndRequiresPools(t *testing.T) {
	s := Defaults()
	if len(s.IncrementalRetention) != 0 {
		t.Fatal("retention enabled by default")
	}
	const id = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	s.IncrementalRetention = map[string]incremental.Retention{id: {Keep: 2, BaseEvery: 7}}
	if s.Validate() == nil {
		t.Fatal("retention enabled without durable pools")
	}
	s.StateDirectory = "/mnt/ssd/state"
	s.BackupDirectory = "/mnt/ssd/backups"
	if e := s.Validate(); e != nil {
		t.Fatal(e)
	}
	for _, policy := range []incremental.Retention{{Keep: 0, BaseEvery: 7}, {Keep: 17, BaseEvery: 2}, {Keep: 2, BaseEvery: 1}, {Keep: 2, BaseEvery: 33}, {Keep: 3, BaseEvery: 17}} {
		s.IncrementalRetention[id] = policy
		if s.Validate() == nil {
			t.Fatal("invalid retention accepted", policy)
		}
	}
}

func TestEncryptedDestinationRetainsRecoveryKeyIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	initial := store.Get()
	initial.StateDirectory = "/mnt/test/state"
	fingerprint := strings.Repeat("a", 64)
	target := backupcopy.Target{ID: strings.Repeat("b", 32), Kind: "s3", Name: "Cold recovery", Endpoint: "https://bucket.example", Bucket: "vm-backups", Prefix: "archive", Region: "test", ClientKeyID: fingerprint}
	initial.BackupTargets = []backupcopy.Target{target}
	if changed, err := store.Apply(initial); !changed || err != nil {
		t.Fatal(changed, err)
	}
	for _, replacement := range []string{"", strings.Repeat("c", 64)} {
		changed := store.Get()
		changed.BackupTargets[0].ClientKeyID = replacement
		if ok, err := store.Apply(changed); ok || err == nil {
			t.Fatal("saved destination accepted a different key")
		}
	}
	second := target
	second.ID = strings.Repeat("d", 32)
	second.Prefix = "second-archive"
	second.Name = "Second archive"
	changed := store.Get()
	changed.BackupTargets = append(changed.BackupTargets, second)
	if ok, err := store.Apply(changed); ok || err == nil || !strings.Contains(err.Error(), "own recovery key") {
		t.Fatalf("shared destination key: changed=%v err=%v", ok, err)
	}
	changed.BackupTargets[1].ClientKeyID = strings.Repeat("e", 64)
	if ok, err := store.Apply(changed); !ok || err != nil {
		t.Fatalf("distinct destination key: changed=%v err=%v", ok, err)
	}
	reopened, err := Open(path)
	if err != nil || reopened.Get().BackupTargets[0].ClientKeyID != fingerprint {
		t.Fatal("persisted fingerprint changed", err)
	}
}

func TestBitLockerPlanningConsentIsIndependent(t *testing.T) {
	const vm = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	path := filepath.Join(t.TempDir(), "settings.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s := store.Get()
	s.BitLockerVMs = map[string]bool{vm: true}
	if changed, err := store.Apply(s); err != nil || !changed {
		t.Fatal(changed, err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	persisted := reopened.Get()
	if !persisted.BitLockerVMs[vm] || len(persisted.BackupShutdownSeconds) != 0 || len(persisted.BackupSchedules) != 0 {
		t.Fatal("marking an encrypted guest must leave its downtime and schedule unchanged")
	}
	for _, invalid := range []map[string]bool{{vm: false}, {"invalid": true}} {
		s.BitLockerVMs = invalid
		if err := s.Validate(); err == nil {
			t.Fatal("accepted invalid planning declaration")
		}
	}
}
