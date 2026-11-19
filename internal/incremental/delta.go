// SPDX-License-Identifier: GPL-2.0-only
package incremental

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
	"regexp"
)

const streamMagic = "AVMDEL02"

var hexID = regexp.MustCompile(`^[a-f0-9]{32}$`)
var hexHash = regexp.MustCompile(`^[a-f0-9]{64}$`)
var diskTarget = regexp.MustCompile(`^(hd|sd|vd)[a-z]{1,3}$`)

// Header is a versioned dependent disk artifact, not a v1 independent backup.
// ParentSet and ParentManifest bind the dependency; ParentDiskSHA256 binds the
// exact reconstructed parent bytes. All disks in a point share one Boundary.
type Header struct {
	Version          int    `json:"version"`
	Boundary         string `json:"boundary"`
	ParentSet        string `json:"parentSet"`
	ParentManifest   string `json:"parentManifest"`
	ParentDiskSHA256 string `json:"parentDiskSHA256"`
	Checkpoint       string `json:"checkpoint"`
	Target           string `json:"target"`
	VirtualSize      int64  `json:"virtualSize"`
}

func (h Header) Validate() error {
	if h.Version != 2 || !hexID.MatchString(h.Boundary) || !hexID.MatchString(h.ParentSet) || h.ParentSet == h.Boundary || !hexHash.MatchString(h.ParentManifest) || !hexHash.MatchString(h.ParentDiskSHA256) || h.Checkpoint != "avm-"+h.ParentSet || !diskTarget.MatchString(h.Target) || h.VirtualSize <= 0 || h.VirtualSize > 1<<50 || h.VirtualSize%512 != 0 {
		return errors.New("invalid incremental disk contract")
	}
	return nil
}

type Source interface {
	Dirty(offset int64) (length int64, dirty bool, err error)
	ReadAt([]byte, int64) (int, error)
}
type Seal struct {
	SHA256       string `json:"sha256"`
	Bytes        int64  `json:"bytes"`
	ChangedBytes int64  `json:"changedBytes"`
	ZeroBytes    int64  `json:"zeroBytes"`
	Records      int64  `json:"records"`
}
type countingWriter struct {
	io.Writer
	n int64
}

func (w *countingWriter) Write(b []byte) (int, error) {
	n, e := w.Writer.Write(b)
	w.n += int64(n)
	if e == nil && n != len(b) {
		e = io.ErrShortWrite
	}
	return n, e
}

// Capture reads dirty ranges only, and encodes zeros explicitly. The stream is
// incomplete until its terminator and returned SHA256 seal have been persisted.
// It never opens or modifies the active guest image or its bitmap.
func Capture(ctx context.Context, source Source, out io.Writer, h Header) (Seal, error) {
	s := Seal{}
	if e := h.Validate(); e != nil {
		return s, e
	}
	hash := sha256.New()
	w := &countingWriter{Writer: io.MultiWriter(out, hash)}
	b, _ := json.Marshal(h)
	prefix := make([]byte, 12)
	copy(prefix, streamMagic)
	be.PutUint32(prefix[8:], uint32(len(b)))
	if _, e := w.Write(append(prefix, b...)); e != nil {
		return s, e
	}
	buffer := make([]byte, maxRead)
	record := make([]byte, 13)
	for offset := int64(0); offset < h.VirtualSize; {
		if e := ctx.Err(); e != nil {
			return s, e
		}
		length, dirty, e := source.Dirty(offset)
		if e != nil {
			return s, e
		}
		if length <= 0 || length > h.VirtualSize-offset || length%512 != 0 {
			return s, errors.New("invalid bitmap range")
		}
		if !dirty {
			offset += length
			continue
		}
		for length > 0 {
			if e := ctx.Err(); e != nil {
				return s, e
			}
			n := int(min(length, 64<<10-offset%(64<<10)))
			p := buffer[:n]
			if read, e := source.ReadAt(p, offset); e != nil || read != n {
				return s, errors.New("incremental disk read failed or was short")
			}
			be.PutUint64(record, uint64(offset))
			be.PutUint32(record[8:], uint32(n))
			record[12] = 1
			zero := allZero(p)
			if zero {
				record[12] = 2
				s.ZeroBytes += int64(n)
			}
			if _, e = w.Write(record); e != nil {
				return s, e
			}
			if !zero {
				if _, e = w.Write(p); e != nil {
					return s, e
				}
			}
			s.Records++
			s.ChangedBytes += int64(n)
			offset += int64(n)
			length -= int64(n)
		}
	}
	clear(record)
	record[12] = 255
	if _, e := w.Write(record); e != nil {
		return s, e
	}
	s.SHA256 = hex.EncodeToString(hash.Sum(nil))
	s.Bytes = w.n
	return s, nil
}

func readHeader(r io.Reader) (Header, error) {
	var h Header
	p := make([]byte, 12)
	if _, e := io.ReadFull(r, p); e != nil {
		return h, e
	}
	if string(p[:8]) != streamMagic {
		return h, errors.New("unsupported incremental stream version")
	}
	n := be.Uint32(p[8:])
	if n == 0 || n > 4096 {
		return h, errors.New("incremental header exceeds bound")
	}
	b := make([]byte, n)
	if _, e := io.ReadFull(r, b); e != nil {
		return h, e
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e := d.Decode(&h); e != nil {
		return h, e
	}
	// Canonical bytes also reject duplicates, trailing JSON and alternate keys.
	canonical, _ := json.Marshal(h)
	if !bytes.Equal(canonical, b) {
		return h, errors.New("non-canonical incremental header")
	}
	return h, h.Validate()
}

// Apply reconstructs into a NEW, empty regular file. On any failure the caller
// must keep it incomplete and must not publish or register a VM using it.
// The expected header and seal must come from a separately verified manifest.
func Apply(ctx context.Context, parent *os.File, delta io.Reader, target *os.File, want Header, seal Seal) (string, error) {
	if e := want.Validate(); e != nil {
		return "", e
	}
	if !hexHash.MatchString(seal.SHA256) || seal.Bytes < 26 || seal.Bytes > want.VirtualSize+want.VirtualSize/512*13+4108 || seal.Records < 0 || seal.Records > want.VirtualSize/512 || seal.ZeroBytes < 0 || seal.ZeroBytes > seal.ChangedBytes || seal.ChangedBytes > want.VirtualSize {
		return "", errors.New("invalid incremental seal")
	}
	if parent == nil || target == nil {
		return "", errors.New("missing reconstruction file")
	}
	ps, e := parent.Stat()
	if e != nil {
		return "", e
	}
	ts, e := target.Stat()
	if e != nil {
		return "", e
	}
	if !ps.Mode().IsRegular() || !ts.Mode().IsRegular() || os.SameFile(ps, ts) || ps.Size() != want.VirtualSize || ts.Size() != 0 {
		return "", errors.New("reconstruction needs a separate empty file and exact parent size")
	}
	hash := sha256.New()
	limited := &io.LimitedReader{R: delta, N: seal.Bytes}
	r := io.TeeReader(limited, hash)
	h, e := readHeader(r)
	if e != nil {
		return "", e
	}
	if h != want {
		return "", errors.New("incremental dependency does not match verified manifest")
	}
	parentHash := sha256.New()
	buffer := make([]byte, maxRead)
	for offset := int64(0); offset < h.VirtualSize; {
		if e = ctx.Err(); e != nil {
			return "", e
		}
		p := buffer[:min(int64(len(buffer)), h.VirtualSize-offset)]
		if _, e = parent.ReadAt(p, offset); e != nil {
			return "", e
		}
		parentHash.Write(p)
		if _, e = target.WriteAt(p, offset); e != nil {
			return "", e
		}
		offset += int64(len(p))
	}
	if hex.EncodeToString(parentHash.Sum(nil)) != h.ParentDiskSHA256 {
		return "", errors.New("parent disk checksum mismatch")
	}
	last, changed, zeros, records := int64(0), int64(0), int64(0), int64(0)
	record := make([]byte, 13)
	for {
		if e = ctx.Err(); e != nil {
			return "", e
		}
		if _, e = io.ReadFull(r, record); e != nil {
			return "", e
		}
		offset, n, kind := be.Uint64(record), int64(be.Uint32(record[8:])), record[12]
		if kind == 255 {
			if offset != 0 || n != 0 {
				return "", errors.New("invalid delta terminator")
			}
			break
		}
		if (kind != 1 && kind != 2) || offset > uint64(h.VirtualSize) || int64(offset) < last || n <= 0 || n > maxRead || n > h.VirtualSize-int64(offset) || offset%512 != 0 || n%512 != 0 {
			return "", errors.New("invalid or overlapping delta extent")
		}
		p := buffer[:n]
		if kind == 1 {
			if _, e = io.ReadFull(r, p); e != nil {
				return "", e
			}
		} else {
			clear(p)
			zeros += n
		}
		if _, e = target.WriteAt(p, int64(offset)); e != nil {
			return "", e
		}
		last = int64(offset) + n
		changed += n
		records++
		if records > seal.Records {
			return "", errors.New("delta record count exceeds manifest")
		}
	}
	if limited.N != 0 || changed != seal.ChangedBytes || zeros != seal.ZeroBytes || records != seal.Records || hex.EncodeToString(hash.Sum(nil)) != seal.SHA256 {
		return "", errors.New("incremental artifact checksum or counters mismatch")
	}
	var trailing [1]byte
	if n, e := delta.Read(trailing[:]); n != 0 || e != io.EOF {
		return "", errors.New("trailing incremental content")
	}
	if e = target.Sync(); e != nil {
		return "", e
	}
	result := sha256.New()
	if _, e = target.Seek(0, 0); e != nil {
		return "", e
	}
	for {
		if e = ctx.Err(); e != nil {
			return "", e
		}
		n, err := target.Read(buffer)
		if n > 0 {
			result.Write(buffer[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	end, e := target.Stat()
	if e != nil || end.Size() != h.VirtualSize {
		return "", errors.New("reconstructed capacity changed")
	}
	return fmt.Sprintf("%x", result.Sum(nil)), nil
}
