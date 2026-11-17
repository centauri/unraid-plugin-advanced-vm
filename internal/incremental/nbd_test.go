// SPDX-License-Identifier: GPL-2.0-only
package incremental

import (
	"bytes"
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func chunk(cookie uint64, flags, kind uint16, p []byte) []byte {
	h := make([]byte, 20)
	be.PutUint32(h, 0x668e33ef)
	be.PutUint16(h[4:], flags)
	be.PutUint16(h[6:], kind)
	be.PutUint64(h[8:], cookie)
	be.PutUint32(h[16:], uint32(len(p)))
	return append(h, p...)
}
func fakeExport(t *testing.T, reply []byte) *Export {
	t.Helper()
	client, server := net.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	e := &Export{conn: client, ctx: ctx, size: 4096, contextID: 17}
	e.stop = context.AfterFunc(ctx, func() { client.Close() })
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		request := make([]byte, 28)
		if _, err := io.ReadFull(server, request); err == nil {
			server.Write(reply)
		}
	}()
	t.Cleanup(func() { e.Close(); cancel(); <-done })
	return e
}

func TestBitmapContextAndFraming(t *testing.T) {
	for _, mode := range []string{"clean", "dirty", "wrong-context", "unknown-flag", "oversized", "zero", "unbounded", "cookie", "duplicate", "no-status"} {
		t.Run(mode, func(t *testing.T) {
			p := make([]byte, 12)
			be.PutUint32(p, 17)
			be.PutUint32(p[4:], 512)
			cookie := uint64(1)
			switch mode {
			case "dirty":
				be.PutUint32(p[8:], 1)
			case "wrong-context":
				be.PutUint32(p, 18)
			case "unknown-flag":
				be.PutUint32(p[8:], 2)
			case "oversized":
				be.PutUint32(p[4:], 8192)
			case "zero":
				be.PutUint32(p[4:], 0)
			case "cookie":
				cookie = 2
			}
			r := chunk(cookie, 1, 5, p)
			if mode == "unbounded" {
				be.PutUint32(r[16:], 0xffffffff)
			}
			if mode == "duplicate" {
				r = append(chunk(1, 0, 5, p), r...)
			}
			if mode == "no-status" {
				r = chunk(1, 1, 0, nil)
			}
			n, dirty, e := fakeExport(t, r).Dirty(0)
			if mode == "clean" || mode == "dirty" {
				if e != nil || n != 512 || dirty != (mode == "dirty") {
					t.Fatal(n, dirty, e)
				}
			} else if e == nil {
				t.Fatal("invalid bitmap accepted")
			}
		})
	}
}
func TestReadChunksMustCoverExactlyTheRequestedRange(t *testing.T) {
	for _, mode := range []string{"reordered", "overlap", "gap", "outside", "short", "unknown", "cookie"} {
		t.Run(mode, func(t *testing.T) {
			data := make([]byte, 520)
			be.PutUint64(data, 512)
			copy(data[8:], bytes.Repeat([]byte{7}, 512))
			hole := make([]byte, 12)
			be.PutUint64(hole, 0)
			be.PutUint32(hole[8:], 512)
			cookie := uint64(1)
			switch mode {
			case "overlap":
				be.PutUint64(hole, 512)
			case "outside":
				be.PutUint64(hole, 1024)
			case "short":
				data = data[:519]
			case "cookie":
				cookie = 2
			}
			r := append(chunk(cookie, 0, 1, data), chunk(cookie, 1, 2, hole)...)
			if mode == "gap" {
				r = chunk(1, 1, 2, hole)
			}
			if mode == "unknown" {
				r = chunk(1, 1, 9, hole)
			}
			out := bytes.Repeat([]byte{99}, 1024)
			n, e := fakeExport(t, r).ReadAt(out, 0)
			if mode == "reordered" {
				if e != nil || n != 1024 || !bytes.Equal(out[:512], make([]byte, 512)) || !bytes.Equal(out[512:], bytes.Repeat([]byte{7}, 512)) {
					t.Fatal(n, e)
				}
			} else if e == nil {
				t.Fatal("invalid content accepted")
			}
		})
	}
}
func TestCancelledSocketStopsBlockedRead(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	e := &Export{conn: client, ctx: ctx, size: 4096}
	e.stop = context.AfterFunc(ctx, func() { client.Close() })
	defer e.Close()
	done := make(chan error, 1)
	go func() { _, _, err := e.Dirty(0); done <- err }()
	request := make([]byte, 28)
	if _, err := io.ReadFull(server, request); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled read succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled NBD read remained blocked")
	}
}
