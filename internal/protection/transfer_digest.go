// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var ovfDigest = regexp.MustCompile(`^(SHA256|SHA512)\s*\(([^()]+)\)\s*=\s*([0-9A-Fa-f]+)$`)

// Every byte of the descriptor and each referenced disk must be covered when
// a sidecar is supplied. Signatures require a separate publisher trust policy.
func (in *importInput) readSidecar(descriptor string) error {
	stem := strings.TrimSuffix(descriptor, filepath.Ext(descriptor))
	dir, err := in.src.root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(1001)
	if err != nil && err != io.EOF {
		return err
	}
	if len(names) > 1000 {
		return errors.New("transfer directory exceeds the inventory limit")
	}
	var mf string
	for _, n := range names {
		if strings.EqualFold(n, stem+".cert") {
			return errors.New("signed OVF packages are unsupported")
		}
		if strings.EqualFold(n, stem+".mf") {
			if mf != "" {
				return errors.New("ambiguous OVF manifest")
			}
			mf = n
		}
	}
	if mf == "" {
		return nil
	}
	f, err := in.pin(mf, 64<<10)
	if err != nil {
		return err
	}
	want := map[string]bool{descriptor: true}
	for _, disk := range in.app.Disks {
		want[disk.Source] = true
	}
	in.digests = map[string]string{}
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		if line == "" {
			continue
		}
		m := ovfDigest.FindStringSubmatch(line)
		if len(m) != 4 || !want[m[2]] || in.digests[m[2]] != "" || (m[1] == "SHA256" && len(m[3]) != 64) || (m[1] == "SHA512" && len(m[3]) != 128) {
			return errors.New("invalid or unsupported OVF manifest entry")
		}
		in.digests[m[2]] = strings.ToLower(m[3])
	}
	if err := scan.Err(); err != nil {
		return err
	}
	if len(want) != len(in.digests) {
		return errors.New("OVF manifest must cover the descriptor and every disk")
	}
	in.app.Notes = append(in.app.Notes, "All OVF manifest checksums will be verified before registration.")
	return nil
}

func verifyInputDigest(ctx context.Context, f *os.File, want string, check func() error) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	var h hash.Hash = sha256.New()
	if len(want) == 128 {
		h = sha512.New()
	}
	rd := io.NewSectionReader(f, 0, st.Size())
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := check(); err != nil {
			return err
		}
		n, e := io.CopyBuffer(h, io.LimitReader(rd, 16<<20), buf)
		if e != nil {
			return e
		}
		if n < 16<<20 {
			break
		}
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return errors.New("OVF manifest checksum mismatch")
	}
	return nil
}
