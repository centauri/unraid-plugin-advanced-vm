// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unraid-advanced-vm/internal/filerecovery"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

func fileAction(k string) bool { return k == "backup.files.browse" || k == "backup.files.export" }
func windowsDisk(ch model.Change) bool {
	return ch.Kind == "backup.files.export" && ch.Mode == "windows-vhdx"
}
func fileRequest(ch model.Change) filerecovery.Request {
	op := "list"
	if ch.Kind == "backup.files.export" {
		op = "export"
		if ch.Mode == "folder-archive" {
			op = "archive"
		}
	} else if ch.Format == "" {
		op = "volumes"
	}
	return filerecovery.Request{Version: 1, Operation: op, Volume: ch.Format, Path: ch.Extra}
}
func fileIdentity(st os.FileInfo) string {
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return model.Revision(fmt.Sprint(s.Dev, s.Ino, st.Size(), st.ModTime().UnixNano()), artifactCTime(st))
}
func selectedFileDisk(m Manifest, target string) (ArtifactSpec, error) {
	for _, a := range m.Artifacts {
		if a.Role == "disk" && a.Target == target && (a.Format == "raw" || a.Format == "qcow2") {
			return a, nil
		}
	}
	return ArtifactSpec{}, errors.New("Select a standalone RAW or QCOW2 backup disk.")
}
func (c *Coordinator) reviewFiles(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	if !fileAction(ch.Kind) || (!windowsDisk(ch) && ch.Mode != "read-only" && !(ch.Kind == "backup.files.export" && ch.Mode == "folder-archive")) || !vmID.MatchString(ch.VMID) || !setID.MatchString(ch.Target) || ch.NetworkType != "" || ch.AccessVLAN != 0 || ch.CapacityMiB != 0 {
		return p, errors.New("Invalid file recovery selection.")
	}
	if windowsDisk(ch) && (ch.Format != "" || ch.Extra != "") {
		return p, errors.New("Select a complete disk for Windows file recovery.")
	}
	if e := fileRequest(ch).Validate(); !windowsDisk(ch) && e != nil {
		return p, e
	}
	if c.fileRun == nil && !windowsDisk(ch) {
		if e := filerecovery.Preflight(); e != nil {
			return p, e
		}
	}
	r, set, rev, e := c.copySource(ctx, ch)
	if e != nil {
		return p, e
	}
	defer r.Close()
	a, e := selectedFileDisk(*set.Manifest, ch.Value)
	if e != nil {
		return p, e
	}
	root, e := r.openSet(ch.Target)
	if e != nil {
		return p, e
	}
	defer root.Close()
	f, e := regular(root, a.Name, a.Bytes)
	if e != nil {
		return p, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || st.Size() != a.Bytes {
		return p, errors.New("Backup disk size changed.")
	}
	if e = filerecovery.ValidateImage(f, a.Format); e != nil {
		return p, e
	}
	destination := ""
	if c.RestoreDirectory != nil {
		destination = c.RestoreDirectory()
	}
	if destination == "" || destination == c.BackupDirectory() {
		return p, errors.New("Choose a separate restore directory on a pool in Storage settings.")
	}
	dest, identity, pool, e := c.destination(destination)
	if e != nil {
		return p, e
	}
	defer dest.Close()
	reserve := int64(4 << 20)
	if windowsDisk(ch) {
		reserve, e = virt.WindowsRecoverySize(ctx, a.Format, f)
		if e != nil {
			return p, e
		}
	}
	if e = dest.space(uint64(reserve)); e != nil {
		return p, e
	}
	p = model.Plan{ID: id, Change: ch, Revision: model.Revision(rev, fileIdentity(st), destination, identity), Expires: time.Now().UTC().Add(2 * time.Minute), Summary: "Read the verified backup disk in a temporary networkless VM. Only ordinary unencrypted ext4 and NTFS files are supported. Recovery never changes the source VM or backup.", Resources: []string{scope(c.BackupDirectory(), ch.VMID), "storage-pool:" + pool, "file-recovery-helper"}, Before: map[string]string{"repository": c.BackupDirectory(), "sourceRevision": rev, "artifact": a.Name, "artifactIdentity": fileIdentity(st), "destination": destination, "destinationIdentity": identity, "output": filepath.Join(destination, "files-"+id)}, BeforeScopes: map[string]model.ScopeValue{}}
	if windowsDisk(ch) {
		p.Summary = "Create a verified VHDX for read-only recovery on a Windows workstation."
		p.Before["requiredBytes"] = strconv.FormatInt(reserve, 10)
	}
	return p, nil
}

type FileReport struct {
	Version      int                `json:"version"`
	Plan         string             `json:"plan"`
	Selection    model.Change       `json:"selection"`
	SourceSHA256 string             `json:"sourceSHA256"`
	Created      time.Time          `json:"created"`
	Output       string             `json:"output,omitempty"`
	Result       filerecovery.Reply `json:"result"`
}

type fileRecoveryFailure struct{ error }

func (e fileRecoveryFailure) ConfirmedFailure() (string, string) {
	message := e.Error()
	if len(message) > 512 {
		message = "The isolated helper could not complete this request."
	}
	return "FILE_RECOVERY_INCOMPLETE", message
}
func (c *Coordinator) runFiles(ctx context.Context, j model.Job, cp func(string) error) (code string, message string, resultErr error) {
	publishing := false
	defer func() {
		if resultErr != nil && !publishing {
			resultErr = fileRecoveryFailure{resultErr}
		}
	}()
	p := j.Plan
	ch := p.Change
	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()
	r, set, rev, e := c.copySource(ctx, ch)
	if e != nil {
		return "", "", e
	}
	defer r.Close()
	if rev != p.Before["sourceRevision"] || c.BackupDirectory() != p.Before["repository"] || c.RestoreDirectory() != p.Before["destination"] {
		return "", "", errors.New("File recovery source or destination changed.")
	}
	a, e := selectedFileDisk(*set.Manifest, ch.Value)
	if e != nil {
		return "", "", e
	}
	root, e := r.openSet(ch.Target)
	if e != nil {
		return "", "", e
	}
	defer root.Close()
	f, e := regular(root, a.Name, a.Bytes)
	if e != nil {
		return "", "", e
	}
	defer f.Close()
	checkSource := func() error {
		if e := r.checkSet(ch.Target, root); e != nil {
			return e
		}
		st, e := f.Stat()
		path, e2 := root.Lstat(a.Name)
		if e != nil || e2 != nil || !os.SameFile(st, path) || fileIdentity(st) != p.Before["artifactIdentity"] {
			return errors.New("The backup disk changed during file recovery.")
		}
		return nil
	}
	if e = checkSource(); e != nil {
		return "", "", e
	}
	if e = cp("files_verify_backup_disk"); e != nil {
		return "", "", e
	}
	hash, e := c.verifiedFileHash(ctx, root, a, set.Manifest.Checksums[a.Name], p.Before["artifactIdentity"], checkSource)
	if e != nil {
		return "", "", e
	}
	if hash != set.Manifest.Checksums[a.Name] {
		return "", "", errors.New("Backup disk checksum mismatch. File recovery was not started.")
	}
	dest, identity, _, e := c.destination(p.Before["destination"])
	if e != nil {
		return "", "", e
	}
	defer dest.Close()
	if identity != p.Before["destinationIdentity"] {
		return "", "", errors.New("Recovery destination changed.")
	}
	if e = cp("files_create_incomplete_result"); e != nil {
		return "", "", e
	}
	name := "files-" + p.ID
	if e = dest.root.Mkdir(name, 0700); e != nil {
		return "", "", e
	}
	if e = syncDirectory(dest.root); e != nil {
		return "", "", e
	}
	output, e := dest.root.OpenRoot(name)
	if e != nil {
		return "", "", e
	}
	defer output.Close()
	st, e := output.Stat(".")
	if e != nil {
		return "", "", e
	}
	checkOutput := func() error {
		if e := dest.check(); e != nil {
			return e
		}
		now, e := dest.root.Lstat(name)
		if e != nil || !os.SameFile(st, now) {
			return errors.New("Recovery output directory changed.")
		}
		return checkSource()
	}
	if e = writeDocument(output, "incomplete.json", p); e != nil {
		return "", "", e
	}
	var data *os.File
	var writer io.Writer
	outputName := filepath.Base(ch.Extra)
	if ch.Mode == "folder-archive" {
		outputName += ".tar"
	}
	export := ch.Kind == "backup.files.export"
	if windowsDisk(ch) {
		outputName = "recovery.vhdx"
	}
	if export {
		if e = output.Mkdir("files", 0700); e != nil {
			return "", "", e
		}
		data, e = output.OpenFile("files/"+outputName, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return "", "", e
		}
		defer data.Close()
		writer = &fileExportWriter{file: data, check: checkOutput, space: dest.space}
	}
	if e = cp("files_read_isolated_helper"); e != nil {
		return "", "", e
	}
	run := c.fileRun
	if run == nil {
		run = filerecovery.Run
	}
	var reply filerecovery.Reply
	if windowsDisk(ch) {
		reserve, err := virt.WindowsRecoverySize(ctx, a.Format, f)
		if err != nil {
			return "", "", err
		}
		if e = dest.space(uint64(reserve)); e != nil {
			return "", "", e
		}
		e = guardDuring(ctx, checkOutput, func(ctx context.Context) error {
			return virt.ExportWindowsRecoveryDisk(ctx, a.Format, f, data, reserve)
		})
		if e == nil {
			stat, err := data.Stat()
			if err != nil {
				return "", "", err
			}
			if stat.Size() <= 0 || stat.Size() > reserve {
				return "", "", errors.New("Unexpected Windows recovery disk size.")
			}
			h := sha256.New()
			if _, err = io.Copy(h, io.NewSectionReader(data, 0, stat.Size())); err != nil {
				return "", "", err
			}
			reply = filerecovery.Reply{Version: 1, File: &filerecovery.Entry{Name: outputName, Kind: "file", Bytes: stat.Size()}, SHA256: hex.EncodeToString(h.Sum(nil))}
		}
	} else {
		reply, e = run(ctx, f, a.Format, fileRequest(ch), writer)
	}
	if e != nil {
		return "", "", e
	}
	if e = checkOutput(); e != nil {
		return "", "", e
	}
	report := FileReport{Version: 1, Plan: p.ID, Selection: ch, SourceSHA256: hash, Created: time.Now().UTC(), Result: reply}
	if export {
		if reply.File == nil || reply.File.Name != outputName || !digest.MatchString(reply.SHA256) {
			return "", "", errors.New("Recovered file metadata does not match the selection.")
		}
		if e = data.Sync(); e != nil {
			return "", "", e
		}
		if e = data.Close(); e != nil {
			return "", "", e
		}
		check, e := output.Open("files/" + outputName)
		if e != nil {
			return "", "", e
		}
		h := sha256.New()
		n, e := io.Copy(h, check)
		check.Close()
		if e != nil || n != reply.File.Bytes || hex.EncodeToString(h.Sum(nil)) != reply.SHA256 {
			return "", "", errors.New("Recovered file content failed independent verification.")
		}
		child, e := output.OpenRoot("files")
		if e != nil {
			return "", "", e
		}
		e = syncDirectory(child)
		child.Close()
		if e != nil {
			return "", "", e
		}
		report.Output = filepath.Join(p.Before["output"], "files", outputName)
	}
	if e = cp("files_publish_verified_result"); e != nil {
		return "", "", e
	}
	if e = checkOutput(); e != nil {
		return "", "", e
	}
	publishing = true
	if e = writeFileReport(output, report); e != nil {
		return "", "", e
	}
	if e = checkOutput(); e != nil {
		return "", "", e
	}
	return "FILES_RECOVERED", "File recovery result verified. The source VM and backup were not changed.", nil
}

type fileExportWriter struct {
	file  *os.File
	check func() error
	space func(uint64) error
	bytes int64
	next  time.Time
}

func (w *fileExportWriter) Write(b []byte) (int, error) {
	if w.bytes+int64(len(b)) > filerecovery.MaxFile {
		return 0, errors.New("Recovered file exceeds limits.")
	}
	if time.Now().After(w.next) {
		if e := w.check(); e != nil {
			return 0, e
		}
		if e := w.space(uint64(len(b)) + (4 << 20)); e != nil {
			return 0, e
		}
		w.next = time.Now().Add(time.Second)
	}
	n, e := w.file.Write(b)
	w.bytes += int64(n)
	return n, e
}
func (c *Coordinator) ReadFileReport(p model.Plan) (FileReport, error) {
	var report FileReport
	if !fileAction(p.Change.Kind) || !setID.MatchString(p.ID) {
		return report, errors.New("Not a file recovery task.")
	}
	r, identity, _, e := c.destination(p.Before["destination"])
	if e != nil {
		return report, e
	}
	defer r.Close()
	if identity != p.Before["destinationIdentity"] {
		return report, errors.New("Recovery destination changed.")
	}
	name := "files-" + p.ID
	st, e := r.root.Lstat(name)
	if e != nil || !privateDirectory(st) {
		return report, errors.New("Recovery result directory is unavailable.")
	}
	root, e := r.root.OpenRoot(name)
	if e != nil {
		return report, e
	}
	defer root.Close()
	if e = readFileReport(root, &report); e != nil {
		return report, e
	}
	if report.Version != 1 || report.Plan != p.ID || report.Selection != p.Change {
		return report, errors.New("Recovery result identity mismatch.")
	}
	if e = r.check(); e != nil {
		return report, e
	}
	after, e := r.root.Lstat(name)
	if e != nil || !os.SameFile(st, after) {
		return report, errors.New("Recovery result directory changed.")
	}
	return report, nil
}
func (c *Coordinator) inspectFiles(p model.Plan) (map[string]any, error) {
	dest, identity, _, e := c.destination(p.Before["destination"])
	if e != nil {
		return nil, e
	}
	defer dest.Close()
	if identity != p.Before["destinationIdentity"] {
		return nil, errors.New("Recovery destination changed.")
	}
	r, e := c.ReadFileReport(p)
	if e == nil {
		return map[string]any{"revision": model.Revision(p.ID, identity, r.SourceSHA256, r.Result.SHA256), "result": r, "canResolve": true, "message": "A complete file recovery report is present. No VM was changed."}, nil
	}
	name := "files-" + p.ID
	st, err := dest.root.Lstat(name)
	stamp := "absent"
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err == nil {
		if !privateDirectory(st) {
			return nil, errors.New("Recovery result directory is unsafe.")
		}
		stamp = fileIdentity(st)
	}
	return map[string]any{"revision": model.Revision(p.ID, identity, stamp), "complete": false, "output": p.Before["output"], "canResolve": true, "message": "No complete result was verified. Incomplete output must not be used. A new request uses a new directory and does not replay this operation."}, nil
}

var verifiedFileCache = struct {
	mu      sync.Mutex
	entries map[string]time.Time
}{}

// The cache is bounded RAM only. A changed inode, ctime, size, mtime or manifest
// checksum invalidates it. Reboots always require a fresh full image read.
func (c *Coordinator) verifiedFileHash(ctx context.Context, root *os.Root, a ArtifactSpec, want, identity string, check func() error) (string, error) {
	key := model.Revision(want, identity)
	verifiedFileCache.mu.Lock()
	when, ok := verifiedFileCache.entries[key]
	verifiedFileCache.mu.Unlock()
	if ok && time.Since(when) < time.Hour {
		return want, check()
	}
	hash, e := hashArtifact(ctx, root, a, check)
	if e != nil || hash != want {
		return hash, e
	}
	verifiedFileCache.mu.Lock()
	defer verifiedFileCache.mu.Unlock()
	if len(verifiedFileCache.entries) >= 32 {
		verifiedFileCache.entries = nil
	}
	if verifiedFileCache.entries == nil {
		verifiedFileCache.entries = map[string]time.Time{}
	}
	verifiedFileCache.entries[key] = time.Now()
	return hash, nil
}

func (w *fileExportWriter) ReserveBytes(n int64) error {
	if n < 0 || n > filerecovery.MaxFile {
		return errors.New("Recovered file exceeds limits.")
	}
	if e := w.check(); e != nil {
		return e
	}
	return w.space(uint64(n) + (4 << 20))
}

const fileReportLimit = 4 << 20

func writeFileReport(root *os.Root, report FileReport) error {
	raw, e := json.Marshal(report)
	if e != nil {
		return e
	}
	if len(raw) > fileReportLimit {
		return errors.New("File recovery report exceeds limits.")
	}
	f, e := root.OpenFile("complete.json", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	if _, e = f.Write(raw); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	return syncDirectory(root)
}
func readFileReport(root *os.Root, report *FileReport) error {
	f, e := regular(root, "complete.json", fileReportLimit)
	if e != nil {
		return e
	}
	defer f.Close()
	before, e := f.Stat()
	if e != nil {
		return e
	}
	raw, e := io.ReadAll(io.LimitReader(f, fileReportLimit+1))
	if e != nil {
		return e
	}
	if len(raw) > fileReportLimit {
		return errors.New("File recovery report exceeds limits.")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if e = dec.Decode(report); e != nil {
		return e
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return errors.New("Invalid file recovery report.")
	}
	after, e := f.Stat()
	path, e2 := root.Lstat("complete.json")
	if e != nil || e2 != nil || !os.SameFile(before, path) || fileIdentity(before) != fileIdentity(after) {
		return errors.New("File recovery report changed.")
	}
	return nil
}
