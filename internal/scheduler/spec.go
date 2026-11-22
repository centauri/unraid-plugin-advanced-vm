// SPDX-License-Identifier: GPL-2.0-only
package scheduler

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"unraid-advanced-vm/internal/model"
)

type Spec struct {
	WindowMinutes int    `json:"windowMinutes,omitempty"`
	MaxAgeDays    int    `json:"maxAgeDays,omitempty"`
	Check         string `json:"check,omitempty"`
	Destination   string `json:"destination,omitempty"`
	GroupID       string `json:"groupId,omitempty"`
	Group         string `json:"group,omitempty"`
	Keep          int    `json:"keep,omitempty"`
	Capture       string `json:"capture,omitempty"`
	VMID          string `json:"vmId"`
	Enabled       bool   `json:"enabled"`
	Time          string `json:"time"`
	Timezone      string `json:"timezone"`
	Weekdays      []int  `json:"weekdays"`
}

var sharedScheduleID = regexp.MustCompile(`^shared:[0-9a-f]{32}$`)

func validGroupName(name string) bool {
	return name != "" && strings.TrimSpace(name) == name && utf8.RuneCountInString(name) <= 64 && strings.IndexFunc(name, unicode.IsControl) < 0
}

func Validate(specs []Spec) error {
	if len(specs) > 400 {
		return errors.New("at most 400 schedules are supported")
	}
	seen := map[string]bool{}
	groups := map[string]Spec{}
	identities := map[string]string{}
	for _, s := range specs {
		if !regexp.MustCompile(`^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$`).MatchString(s.VMID) || seen[s.Slot()] {
			return errors.New("each schedule type requires a unique VM UUID")
		}
		seen[s.Slot()] = true
		if s.IsRestoreTest() {
			if s.WindowMinutes < 1 || s.WindowMinutes > 720 || s.MaxAgeDays < 1 || s.MaxAgeDays > 365 || (s.Check != "" && s.Check != "windows-secure") {
				return errors.New("Select a restore window of 1 to 720 minutes, a backup age of 1 to 365 days and a supported guest check.")
			}
		} else if s.WindowMinutes != 0 || s.MaxAgeDays != 0 || s.Check != "" {
			return errors.New("Unexpected restore test settings.")
		}
		if s.IsCopy() || s.IsRestoreTest() {
			if s.Destination == "" || len(s.Destination) > 100 || strings.IndexFunc(s.Destination, unicode.IsControl) >= 0 || s.Group != "" {
				return errors.New("Select a destination for the individual copy schedule.")
			}
		} else if s.Destination != "" {
			return errors.New("Unexpected destination on a capture schedule.")
		}
		if s.GroupID != "" && (s.Group == "" || !(sharedScheduleID.MatchString(s.GroupID) || (strings.HasPrefix(s.GroupID, "group:") && validGroupName(strings.TrimPrefix(s.GroupID, "group:"))))) {
			return errors.New("invalid shared backup schedule ID")
		}
		if s.Group != "" {
			if s.IsSnapshot() || !validGroupName(s.Group) {
				return errors.New("invalid shared backup schedule name")
			}
			id := s.GroupID
			if id == "" {
				id = "group:" + s.Group
			}
			if name, ok := identities[id]; ok && name != s.Group {
				return errors.New("each shared backup schedule requires a unique ID")
			}
			identities[id] = s.Group
			key := strings.ToLower(s.Group)
			if first, ok := groups[key]; ok && (first.Group != s.Group || first.GroupID != s.GroupID || first.Time != s.Time || first.Timezone != s.Timezone || first.Enabled != s.Enabled || first.Capture != s.Capture || !slices.Equal(first.Weekdays, s.Weekdays)) {
				return errors.New("members of a shared backup schedule must use the same settings")
			}
			groups[key] = s
		}
		if s.IsSnapshot() {
			if s.Keep < 1 || s.Keep > model.MaxSnapshotKeep {
				return errors.New("retain between 1 and 62 managed snapshots")
			}
		} else if s.Keep != 0 {
			return errors.New("unexpected snapshot retention on backup schedule")
		}
		if _, e := s.Change(); e != nil {
			return e
		}
		if !regexp.MustCompile(`^(?:[01][0-9]|2[0-3]):[0-5][0-9]$`).MatchString(s.Time) {
			return errors.New("schedule time must use HH:MM")
		}
		if s.Timezone == "" || s.Timezone == "Local" || len(s.Timezone) > 100 {
			return errors.New("select an explicit IANA timezone")
		}
		if _, e := time.LoadLocation(s.Timezone); e != nil {
			return errors.New("unknown schedule timezone")
		}
		days := map[int]bool{}
		if len(s.Weekdays) == 0 || len(s.Weekdays) > 7 {
			return errors.New("select at least one schedule weekday")
		}
		for _, day := range s.Weekdays {
			if day < 0 || day > 6 || days[day] {
				return errors.New("invalid schedule weekday")
			}
			days[day] = true
		}
	}
	return nil
}
func (s Spec) revision() string {
	rev := model.Revision(s.VMID, s.Time, s.Timezone, strconv.FormatBool(s.Enabled), fmtDays(s.Weekdays))
	if s.Group != "" {
		rev = model.Revision(rev, "group", s.Group)
	}
	if s.IsRestoreTest() {
		rev = model.Revision(rev, s.Check, s.Destination, strconv.Itoa(s.WindowMinutes), strconv.Itoa(s.MaxAgeDays))
	}
	if s.IsCopy() {
		rev = model.Revision(rev, s.Destination)
	}
	if s.Capture != "" {
		rev = model.Revision(rev, s.Capture)
	}
	if s.IsSnapshot() {
		rev = model.Revision(rev, strconv.Itoa(s.Keep))
	}
	return rev
}
func fmtDays(days []int) string {
	v := ""
	for _, d := range days {
		v += strconv.Itoa(d)
	}
	return v
}

// Resolve each UTC offset interval, choosing the FIRST occurrence of an ambiguous
// local time. Nonexistent local times have no candidate. No 24-hour local-day math.
func wallTime(day time.Time, hour, minute int, loc *time.Location) (time.Time, bool) {
	wall := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, time.UTC)
	end := wall.Add(26 * time.Hour)
	best := time.Time{}
	for at, n := wall.Add(-26*time.Hour), 0; at.Before(end) && n < 16; n++ {
		local := at.In(loc)
		_, offset := local.Zone()
		candidate := wall.Add(-time.Duration(offset) * time.Second)
		c := candidate.In(loc)
		if c.Year() == day.Year() && c.Month() == day.Month() && c.Day() == day.Day() && c.Hour() == hour && c.Minute() == minute {
			if best.IsZero() || candidate.Before(best) {
				best = candidate
			}
		}
		_, until := local.ZoneBounds()
		if until.IsZero() || !until.After(at) {
			break
		}
		at = until
	}
	return best, !best.IsZero()
}
func Next(s Spec, after time.Time, highDay string) (time.Time, error) {
	if e := Validate([]Spec{s}); e != nil {
		return time.Time{}, e
	}
	loc, _ := time.LoadLocation(s.Timezone)
	h, _ := strconv.Atoi(s.Time[:2])
	m, _ := strconv.Atoi(s.Time[3:])
	local := after.In(loc)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	// Clock rollback can leave a high watermark in the future. Never replay a day.
	if highDay != "" && day.Format("2006-01-02") < highDay {
		var e error
		day, e = time.Parse("2006-01-02", highDay)
		if e != nil {
			return time.Time{}, e
		}
	}
	for i := 0; i < 16; i++ {
		d := day.AddDate(0, 0, i)
		allowed := false
		for _, w := range s.Weekdays {
			if int(d.Weekday()) == w {
				allowed = true
			}
		}
		if !allowed || d.Format("2006-01-02") <= highDay {
			continue
		}
		if candidate, ok := wallTime(d, h, m, loc); ok && candidate.After(after) {
			return candidate, nil
		}
	}
	return time.Time{}, errors.New("no supported schedule occurrence found")
}
func Day(s Spec, at time.Time) string {
	loc, _ := time.LoadLocation(s.Timezone)
	return at.In(loc).Format("2006-01-02")
}

func (s Spec) Change() (model.Change, error) {
	ch := model.Change{VMID: s.VMID, Kind: "backup.complete", Mode: "stopped-full"}
	switch s.Capture {
	case "":
		return ch, nil
	case "restore-external":
		return model.Change{VMID: s.VMID, Kind: "restore.external-test", Mode: "external", Value: s.Destination, Extra: s.Check}, nil
	case "copy-external", "copy-remote":
		return model.Change{VMID: s.VMID, Kind: "backup.copy", Mode: strings.TrimPrefix(s.Capture, "copy-"), Value: s.Destination}, nil
	case "snapshot":
		return model.Change{VMID: s.VMID, Kind: "snapshot.create", Mode: "external"}, nil
	case "live-crash":
		ch.Value = "crash"
	case "live-filesystem":
		ch.Value = "filesystem"
	case "incremental-crash", "incremental-filesystem":
		ch.Kind = "backup.incremental"
		ch.Mode = "auto"
		ch.Value = strings.TrimPrefix(s.Capture, "incremental-")
		return ch, nil
	default:
		return model.Change{}, errors.New("unknown scheduled capture policy")
	}
	ch.Kind = "backup.live"
	ch.Mode = "live-disks"
	return ch, nil
}

func (s Spec) IsSnapshot() bool    { return s.Capture == "snapshot" }
func (s Spec) IsCopy() bool        { return s.Capture == "copy-external" || s.Capture == "copy-remote" }
func (s Spec) IsRestoreTest() bool { return s.Capture == "restore-external" }
func (s Spec) Slot() string {
	if s.IsRestoreTest() {
		return "restore:" + s.VMID
	}
	if s.IsCopy() {
		return "copy:" + s.VMID
	}
	if s.IsSnapshot() {
		return "snapshot:" + s.VMID
	}
	return s.VMID
}
func (s Spec) Occurrence(due time.Time) (model.Change, error) {
	ch, e := s.Change()
	if e == nil && s.IsSnapshot() {
		ch.Target = "Auto-" + due.UTC().Format("20060102T1504Z")
	}
	return ch, e
}
