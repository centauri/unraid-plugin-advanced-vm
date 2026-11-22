// SPDX-License-Identifier: GPL-2.0-only
package backupcopy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unraid-advanced-vm/internal/storage"
)

type Credentials struct {
	RecoveryKey    string `json:"recoveryKey,omitempty"`
	AccessKey      string `json:"accessKey"`
	SecretKey      string `json:"secretKey"`
	SessionToken   string `json:"sessionToken,omitempty"`
	TargetRevision string `json:"targetRevision"`
}

func credentialFile(t Target) string { return "s3-copy-" + t.ID + ".json" }
func ReadCredentials(path string, t Target) (Credentials, error) {
	var c Credentials
	g, e := storage.Open(path)
	if e != nil {
		return c, errors.New("The credential pool is unavailable.")
	}
	dir, e := g.Pin()
	if e != nil {
		return c, e
	}
	defer dir.Close()
	f, e := os.OpenFile(filepath.Join(fmt.Sprintf("/proc/self/fd/%d", dir.Fd()), credentialFile(t)), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return c, errors.New("Save S3 credentials for these destination settings first.")
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return c, e
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || s.Uid != 0 || s.Nlink != 1 || st.Size() > 32768 {
		return c, errors.New("S3 credential file is not a private regular file.")
	}
	d := json.NewDecoder(io.LimitReader(f, 32769))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || validateCredentials(t, c) != nil {
		return Credentials{}, errors.New("Save S3 credentials for these destination settings first.")
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return Credentials{}, errors.New("S3 credential file contains unexpected data.")
	}
	if e = g.Check(); e != nil {
		return Credentials{}, e
	}
	return c, nil
}
func validateCredentials(t Target, c Credentials) error {
	if t.Kind != "s3" || t.Validate() != nil || c.TargetRevision != Revision(t) || len(c.AccessKey) < 3 || len(c.AccessKey) > 256 || len(c.SecretKey) < 8 || len(c.SecretKey) > 1024 || len(c.SessionToken) > 16384 || strings.ContainsAny(c.AccessKey+c.SecretKey+c.SessionToken, "\x00\r\n") {
		return errors.New("Enter valid S3 credentials for the saved destination.")
	}
	if t.ClientKeyID != "" {
		_, err := objectCipher(t.ClientKeyID, c.RecoveryKey)
		return err
	}
	if c.RecoveryKey != "" {
		return errors.New("Enable client-side encryption before saving a recovery key.")
	}
	return nil
}
func SaveCredentials(path string, t Target, c Credentials) error {
	if e := validateCredentials(t, c); e != nil {
		return e
	}
	g, e := storage.Open(path)
	if e != nil {
		return e
	}
	dir, e := g.Pin()
	if e != nil {
		return e
	}
	defer dir.Close()
	root := fmt.Sprintf("/proc/self/fd/%d", dir.Fd())
	f, e := os.CreateTemp(root, ".s3-copy-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	b, _ := json.Marshal(c)
	if _, e = f.Write(b); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = g.Check(); e != nil {
		return e
	}
	if e = os.Rename(f.Name(), filepath.Join(root, credentialFile(t))); e != nil {
		return e
	}
	return dir.Sync()
}
