// SPDX-License-Identifier: GPL-2.0-only
package incremental

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

type memorySource struct {
	data    []byte
	dirty   map[int64]bool
	reads   int
	failure bool
}

func (s *memorySource) Dirty(off int64) (int64, bool, error) { return 512, s.dirty[off], nil }
func (s *memorySource) ReadAt(b []byte, off int64) (int, error) {
	s.reads++
	if s.failure {
		return 0, io.ErrUnexpectedEOF
	}
	return copy(b, s.data[off:]), nil
}
func sha(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func header(parent []byte) Header {
	return Header{2, strings.Repeat("b", 32), strings.Repeat("a", 32), strings.Repeat("c", 64), sha(parent), "avm-" + strings.Repeat("a", 32), "vda", int64(len(parent))}
}
func temp(t *testing.T, content []byte) *os.File {
	t.Helper()
	f, e := os.CreateTemp(t.TempDir(), "disk")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { f.Close() })
	if _, e = f.Write(content); e != nil {
		t.Fatal(e)
	}
	return f
}

func TestTwoGenerationsAndExplicitZero(t *testing.T) {
	ctx := context.Background()
	parent := bytes.Repeat([]byte{7}, 4096)
	h := header(parent)
	for generation := 0; generation < 2; generation++ {
		current := append([]byte{}, parent...)
		clear(current[512:1024])
		copy(current[2048:2560], bytes.Repeat([]byte{byte(23 + generation)}, 512))
		s := &memorySource{data: current, dirty: map[int64]bool{512: true, 2048: true}}
		var delta bytes.Buffer
		seal, e := Capture(ctx, s, &delta, h)
		if e != nil {
			t.Fatal(e)
		}
		if s.reads != 2 || seal.ChangedBytes != 1024 || seal.ZeroBytes != 512 || seal.Bytes >= int64(len(parent)) {
			t.Fatalf("not incremental: %+v reads %d", seal, s.reads)
		}
		out := temp(t, nil)
		got, e := Apply(ctx, temp(t, parent), bytes.NewReader(delta.Bytes()), out, h, seal)
		if e != nil {
			t.Fatal(e)
		}
		if got != sha(current) {
			t.Fatal("wrong reconstructed digest")
		}
		actual := make([]byte, len(current))
		if _, e = out.ReadAt(actual, 0); e != nil || !bytes.Equal(actual, current) {
			t.Fatal("wrong reconstructed bytes", e)
		}
		parent = current
		h.ParentSet = h.Boundary
		h.Checkpoint = "avm-" + h.ParentSet
		h.Boundary = strings.Repeat("d", 32)
		h.ParentDiskSHA256 = got
	}
}
func TestDeltaFailureBoundaries(t *testing.T) {
	parent := bytes.Repeat([]byte{7}, 4096)
	h := header(parent)
	s := &memorySource{data: make([]byte, len(parent)), dirty: map[int64]bool{0: true}}
	var out bytes.Buffer
	seal, e := Capture(context.Background(), s, &out, h)
	if e != nil {
		t.Fatal(e)
	}
	good := append([]byte{}, out.Bytes()...)
	for _, mode := range []string{"truncated", "corrupt", "trailing", "parent", "wrong-dependency", "unsupported-version", "overlap", "oversized", "duplicate-header", "same-output", "nonempty-output"} {
		t.Run(mode, func(t *testing.T) {
			data := append([]byte{}, good...)
			base := append([]byte{}, parent...)
			want := h
			expected := seal
			target := temp(t, nil)
			switch mode {
			case "truncated":
				data = data[:len(data)-1]
			case "corrupt":
				data[15] ^= 1
			case "trailing":
				data = append(data, 1)
			case "parent":
				base[0] ^= 1
			case "wrong-dependency":
				want.ParentManifest = strings.Repeat("e", 64)
			case "unsupported-version":
				data[7] = '3'
			case "overlap":
				n := int(be.Uint32(data[8:12]))
				record := append([]byte{}, data[12+n:25+n]...)
				data = append(data[:len(data)-13], append(record, data[len(data)-13:]...)...)
				expected.Bytes = int64(len(data))
				expected.SHA256 = sha(data)
				expected.Records++
				expected.ChangedBytes += 512
				expected.ZeroBytes += 512
			case "oversized":
				be.PutUint32(data[8:], 4097)
			case "duplicate-header":
				n := int(be.Uint32(data[8:]))
				payload := append([]byte(`{"version":2,`), data[13:12+n]...)
				data = append(append(data[:12:12], payload...), data[12+n:]...)
				be.PutUint32(data[8:], uint32(len(payload)))
				expected.Bytes = int64(len(data))
				expected.SHA256 = sha(data)
			case "nonempty-output":
				target.Write([]byte{1})
			}
			p := temp(t, base)
			if mode == "same-output" {
				target = p
			}
			if _, e := Apply(context.Background(), p, bytes.NewReader(data), target, want, expected); e == nil {
				t.Fatal("unsafe stream accepted")
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = Capture(ctx, s, io.Discard, h); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	s.failure = true
	if _, e = Capture(context.Background(), s, io.Discard, h); e == nil {
		t.Fatal("short read published")
	}
}

func TestCleanPointReadsNoGuestData(t *testing.T) {
	parent := make([]byte, 4096)
	s := &memorySource{data: parent}
	var delta bytes.Buffer
	seal, e := Capture(context.Background(), s, &delta, header(parent))
	if e != nil || s.reads != 0 || seal.ChangedBytes != 0 || seal.Records != 0 {
		t.Fatal(seal, e)
	}
	if got, e := Apply(context.Background(), temp(t, parent), &delta, temp(t, nil), header(parent), seal); e != nil || got != sha(parent) {
		t.Fatal(got, e)
	}
}
