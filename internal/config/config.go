// SPDX-License-Identifier: GPL-2.0-only
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unraid-advanced-vm/internal/backupcopy"
	"unraid-advanced-vm/internal/fleet"
	"unraid-advanced-vm/internal/incremental"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/scheduler"
	"unraid-advanced-vm/internal/startup"
)

const Version = 1
const BootFile = "/boot/config/plugins/unraid-advanced-vm/settings.json"

type Organization struct {
	Notes string   `json:"notes,omitempty"`
	Group string   `json:"group"`
	Tags  []string `json:"tags"`
}
type Settings struct {
	IncrementalRetention  map[string]incremental.Retention `json:"incrementalRetention,omitempty"`
	BackupTargets         []backupcopy.Target              `json:"backupTargets,omitempty"`
	ReceiveBackupCopies   bool                             `json:"receiveBackupCopies,omitempty"`
	Hosts                 []fleet.Peer                     `json:"hosts,omitempty"`
	StartupRules          startup.Rules                    `json:"startupRules,omitempty"`
	TransferDirectory     string                           `json:"transferDirectory,omitempty"`
	TemplateDirectory     string                           `json:"templateDirectory,omitempty"`
	InstanceDirectory     string                           `json:"instanceDirectory,omitempty"`
	RestoreTestSchedules  []scheduler.Spec                 `json:"restoreTestSchedules,omitempty"`
	CopySchedules         []scheduler.Spec                 `json:"copySchedules,omitempty"`
	SnapshotSchedules     []scheduler.Spec                 `json:"snapshotSchedules,omitempty"`
	BitLockerVMs          map[string]bool                  `json:"bitLockerVMs,omitempty"`
	BackupShutdownSeconds map[string]int                   `json:"backupShutdownSeconds,omitempty"`
	RetainBackups         map[string]int                   `json:"retainBackups,omitempty"`
	BackupSchedules       []scheduler.Spec                 `json:"backupSchedules,omitempty"`
	Version               int                              `json:"version"`
	Enabled               bool                             `json:"enabled"`
	AllowChanges          bool                             `json:"allowChanges"`
	StateDirectory        string                           `json:"stateDirectory"`
	HistoryDirectory      string                           `json:"historyDirectory,omitempty"`
	RestoreDirectory      string                           `json:"restoreDirectory,omitempty"`
	BackupDirectory       string                           `json:"backupDirectory,omitempty"`
	Monitoring            bool                             `json:"monitoring"`
	HistoryFlushHours     float64                          `json:"historyFlushHours"`
	SampleSeconds         int                              `json:"sampleSeconds"`
	Logging               bool                             `json:"logging"`
	History               bool                             `json:"history"`
	Notifications         bool                             `json:"notifications"`
	Organization          map[string]Organization          `json:"organization"`
}

func Defaults() Settings {
	return Settings{Version: Version, Enabled: true, Monitoring: true, SampleSeconds: 60, History: true, HistoryFlushHours: 12, Logging: true, Organization: map[string]Organization{}}
}

var retentionID = regexp.MustCompile(`^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)

func (s Settings) HistoryMinutes() int { return int(math.Round(s.HistoryFlushHours * 60)) }

// HistoryPath keeps existing installations on their original database unless a separate destination is selected.
func (s Settings) HistoryPath() string {
	if s.HistoryDirectory != "" {
		return s.HistoryDirectory
	}
	return s.StateDirectory
}

func (s Settings) Validate() error {
	if e := backupcopy.Validate(s.BackupTargets); e != nil {
		return e
	}
	if len(s.BackupTargets) > 0 && s.StateDirectory == "" {
		return errors.New("External backup destinations require an operation state pool.")
	}
	if s.ReceiveBackupCopies && (s.BackupDirectory == "" || s.StateDirectory == "") {
		return errors.New("receiving backup copies requires state and backup pool directories")
	}
	if e := fleet.Validate(s.Hosts); e != nil {
		return e
	}
	if len(s.Hosts) > 0 && s.StateDirectory == "" {
		return errors.New("select a state pool for the pairing identity")
	}
	if e := s.StartupRules.Validate(); e != nil {
		return e
	}
	if len(s.StartupRules) > 0 && s.StateDirectory == "" {
		return errors.New("startup policies require a state pool")
	}
	if len(s.BitLockerVMs) > 1000 {
		return errors.New("Too many BitLocker planning declarations.")
	}
	for id, marked := range s.BitLockerVMs {
		if !marked || !retentionID.MatchString(id) {
			return errors.New("A BitLocker planning declaration requires a valid VM UUID.")
		}
	}
	if len(s.BackupShutdownSeconds) > 1000 {
		return errors.New("too many backup downtime policies")
	}
	for id, timeout := range s.BackupShutdownSeconds {
		if !retentionID.MatchString(id) || timeout < 1 || timeout > 1800 {
			return errors.New("backup shutdown requires a VM UUID and a timeout of 1 to 1800 seconds")
		}
	}
	if len(s.IncrementalRetention) > 1000 {
		return errors.New("Too many incremental retention policies.")
	}
	for id, p := range s.IncrementalRetention {
		if !retentionID.MatchString(id) || s.StateDirectory == "" || s.BackupDirectory == "" {
			return errors.New("Incremental retention requires a VM UUID and selected state and backup pools.")
		}
		if e := p.Validate(); e != nil {
			return e
		}
	}
	if len(s.RetainBackups) > 1000 {
		return errors.New("too many retention policies")
	}
	for id, k := range s.RetainBackups {
		if !retentionID.MatchString(id) || k < 1 || k > 100 || s.StateDirectory == "" || s.BackupDirectory == "" {
			return errors.New("retention requires a VM UUID, selected state and backup directories, and 1 to 100 successful sets")
		}
	}
	if len(s.BackupSchedules) > 100 || len(s.SnapshotSchedules) > 100 || len(s.CopySchedules) > 100 || len(s.RestoreTestSchedules) > 100 {
		return errors.New("at most 100 schedules of each type are supported")
	}
	for _, spec := range s.BackupSchedules {
		if spec.IsSnapshot() || spec.IsCopy() || spec.IsRestoreTest() {
			return errors.New("snapshot policy in backup schedules")
		}
	}
	for _, spec := range s.SnapshotSchedules {
		if !spec.IsSnapshot() || s.StateDirectory == "" {
			return errors.New("snapshot schedules require a state directory and snapshot policy")
		}
	}
	for _, spec := range s.CopySchedules {
		if !spec.IsCopy() || s.StateDirectory == "" || s.BackupDirectory == "" {
			return errors.New("Copy schedules require state and backup directories.")
		}
		found := false
		if spec.Capture == "copy-external" {
			for _, target := range s.BackupTargets {
				found = found || target.ID == spec.Destination
			}
		} else {
			for _, peer := range s.Hosts {
				found = found || peer.Label == spec.Destination
			}
		}
		if !found {
			return errors.New("Remove or update the copy schedule before removing its destination.")
		}
	}
	for _, spec := range s.RestoreTestSchedules {
		found := false
		for _, target := range s.BackupTargets {
			if target.Kind == "s3" && target.ID == spec.Destination {
				found = true
				break
			}
		}
		if !spec.IsRestoreTest() || !found || s.StateDirectory == "" || s.RestoreDirectory == "" {
			return errors.New("Restore test schedules require an S3 destination and configured operation and restore directories.")
		}
	}
	if err := scheduler.Validate(s.RestoreTestSchedules); err != nil {
		return err
	}
	if err := scheduler.Validate(s.CopySchedules); err != nil {
		return err
	}
	if err := scheduler.Validate(s.SnapshotSchedules); err != nil {
		return err
	}
	if err := scheduler.Validate(s.BackupSchedules); err != nil {
		return err
	}
	if len(s.BackupSchedules) > 0 && s.StateDirectory == "" {
		return errors.New("backup schedules require a selected state directory")
	}
	for _, schedule := range s.BackupSchedules {
		if schedule.Enabled && s.BackupDirectory == "" {
			return errors.New("enabled backup schedules require a backup directory")
		}
	}

	if s.Version != Version {
		return errors.New("unsupported settings version")
	}
	if minutes := s.HistoryMinutes(); minutes < 1 || minutes > 1440 || math.Abs(float64(minutes)-s.HistoryFlushHours*60) > 1e-8 {
		return errors.New("history flush interval must be a whole number of minutes between 1 and 1440")
	}
	if s.SampleSeconds < 10 || s.SampleSeconds > 3600 {
		return errors.New("sample interval must be between 10 and 3600 seconds")
	}
	for _, dir := range []struct{ name, path string }{{"state", s.StateDirectory}, {"history", s.HistoryDirectory}, {"backup", s.BackupDirectory}, {"restore", s.RestoreDirectory}, {"template", s.TemplateDirectory}, {"instance", s.InstanceDirectory}, {"transfer", s.TransferDirectory}} {
		if dir.path != "" && (!filepath.IsAbs(dir.path) || filepath.Clean(dir.path) != dir.path || len(dir.path) > 4096 || strings.ContainsAny(dir.path, "\x00\r\n")) {
			return fmt.Errorf("%s directory must be a clean absolute path", dir.name)
		}
	}
	directories := []string{s.StateDirectory, s.HistoryDirectory, s.BackupDirectory, s.RestoreDirectory, s.TemplateDirectory, s.InstanceDirectory, s.TransferDirectory}
	for i, a := range directories {
		for j, b := range directories {
			if i >= j || a == "" || b == "" {
				continue
			}
			contains := func(parent, child string) bool {
				rel, e := filepath.Rel(parent, child)
				return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
			}
			if contains(a, b) || contains(b, a) {
				return errors.New("configured storage directories must not overlap")
			}
		}
	}

	if len(s.Organization) > 1000 {
		return errors.New("too many organization entries")
	}
	for id, o := range s.Organization {
		if len([]rune(o.Notes)) > 2048 || strings.ContainsRune(o.Notes, 0) {
			return errors.New("VM notes exceed the supported text limit")
		}
		if !regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$`).MatchString(id) || len(o.Group) > 80 || len(o.Tags) > 20 {
			return errors.New("invalid organization entry")
		}
		for _, tag := range o.Tags {
			if len(tag) > 40 {
				return errors.New("tag too long")
			}
		}
	}
	return nil
}

func Revision(s Settings) string { b, _ := json.Marshal(s); return model.Revision(string(b)) }

type Store struct {
	mu    sync.RWMutex
	path  string
	value Settings
}

func Open(path string) (*Store, error) {
	s := &Store{path: path, value: Defaults()}
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return s, nil
	}
	if e != nil {
		return nil, e
	}
	if len(b) > 256<<10 {
		return nil, errors.New("settings exceed limit")
	}
	// A missing history preference in an existing configuration had the old off default.
	s.value.History = false
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e = d.Decode(&s.value); e != nil {
		return nil, e
	}
	var trailing any
	if d.Decode(&trailing) != io.EOF {
		return nil, errors.New("settings contain trailing data")
	}
	return s, s.value.Validate()
}
func (s *Store) Get() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, _ := json.Marshal(s.value)
	var v Settings
	_ = json.Unmarshal(b, &v)
	return v
}

// Apply is the only boot-settings writer. Merely opening defaults never writes.
func (s *Store) Apply(v Settings) (bool, error) {
	if e := v.Validate(); e != nil {
		return false, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	previousKeys := make(map[string]string)
	for _, previous := range s.value.BackupTargets {
		previousKeys[previous.ID] = previous.ClientKeyID
	}
	owners := make(map[string]string)
	for _, next := range v.BackupTargets {
		if old := previousKeys[next.ID]; old != "" && old != next.ClientKeyID {
			return false, errors.New("Use a new destination for a different encryption key.")
		}
		if next.ClientKeyID == "" {
			continue
		}
		// Preserve pre-existing assignments on upgrade, including shared keys.
		if owner, exists := owners[next.ClientKeyID]; exists &&
			(previousKeys[owner] != next.ClientKeyID || previousKeys[next.ID] != next.ClientKeyID) {
			return false, errors.New("Each encrypted destination needs its own recovery key.")
		}
		owners[next.ClientKeyID] = next.ID
	}
	old, _ := json.Marshal(s.value)
	b, _ := json.Marshal(v)
	if bytes.Equal(old, b) {
		return false, nil
	}
	b, _ = json.MarshalIndent(v, "", "  ")
	b = append(b, '\n')
	if len(b) > 256<<10 {
		return false, errors.New("settings exceed size limit")
	}
	if e := AtomicWrite(s.path, b, 0600); e != nil {
		return false, e
	}
	s.value = v
	return true, nil
}
func AtomicWrite(path string, b []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	if st, e := os.Lstat(path); e == nil && !st.Mode().IsRegular() {
		return errors.New("destination is not a regular file")
	}
	f, e := os.CreateTemp(dir, ".avm-*")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if e = f.Chmod(mode); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if e = os.Rename(name, path); e != nil {
		return e
	}
	d, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer d.Close()
	if e = d.Sync(); e != nil {
		return fmt.Errorf("directory sync: %w", e)
	}
	return nil
}

func (s Settings) Schedules() []scheduler.Spec {
	specs := make([]scheduler.Spec, 0, len(s.BackupSchedules)+len(s.SnapshotSchedules)+len(s.CopySchedules))
	specs = append(specs, s.CopySchedules...)
	specs = append(specs, s.RestoreTestSchedules...)
	specs = append(specs, s.BackupSchedules...)
	return append(specs, s.SnapshotSchedules...)
}
func (s Settings) SnapshotKeep(id string) int {
	if !s.Enabled || !s.AllowChanges {
		return 0
	}
	for _, spec := range s.SnapshotSchedules {
		if spec.VMID == id {
			return spec.Keep
		}
	}
	return 0
}
