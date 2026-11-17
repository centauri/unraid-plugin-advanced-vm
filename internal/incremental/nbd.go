// SPDX-License-Identifier: GPL-2.0-only
// Package incremental implements a read-only, bounded incremental data plane.
// It is not yet connected to the production job admission or retention paths.
package incremental

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"regexp"
	"time"
)

var be = binary.BigEndian
var token = regexp.MustCompile(`^avm-[a-f0-9]{32}(-(hd|sd|vd)[a-z]{1,3})?$`)

const maxRead = 1 << 20
const optionMagic uint64 = 0x49484156454f5054
const optionReplyMagic uint64 = 0x3e889045565a9

// Export is a single-connection reader. No write, trim or bitmap mutation is
// implemented. The caller must own and verify the libvirt backup boundary for
// the entire lifetime; a reconnect must never silently change that boundary.
type Export struct {
	conn      net.Conn
	ctx       context.Context
	stop      func() bool
	size      int64
	contextID uint32
	cookie    uint64
}

func Open(ctx context.Context, socket, name, bitmap string, size int64) (*Export, error) {
	if !filepath.IsAbs(socket) || filepath.Clean(socket) != socket || len(socket) > 100 || !token.MatchString(name) || !token.MatchString(bitmap) || size <= 0 || size > 1<<50 || size%512 != 0 {
		return nil, errors.New("invalid incremental export identity")
	}
	conn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, err
	}
	e := &Export{conn: conn, ctx: ctx, size: size}
	e.stop = context.AfterFunc(ctx, func() { conn.Close() })
	if err = e.negotiate(name, bitmap); err != nil {
		e.Close()
		return nil, err
	}
	return e, nil
}
func (e *Export) Close() error {
	if e.stop != nil {
		e.stop()
	}
	return e.conn.Close()
}
func (e *Export) deadline() error {
	if err := e.ctx.Err(); err != nil {
		return err
	}
	d := time.Now().Add(30 * time.Second)
	if end, ok := e.ctx.Deadline(); ok && end.Before(d) {
		d = end
	}
	return e.conn.SetDeadline(d)
}
func (e *Export) read(n int) ([]byte, error) {
	if n < 0 || n > maxRead+32 {
		return nil, errors.New("NBD payload exceeds bound")
	}
	b := make([]byte, n)
	_, err := io.ReadFull(e.conn, b)
	return b, err
}
func (e *Export) write(b []byte) error {
	for len(b) > 0 {
		n, err := e.conn.Write(b)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}
func field(s string) []byte {
	b := make([]byte, 4+len(s))
	be.PutUint32(b, uint32(len(s)))
	copy(b[4:], s)
	return b
}

func (e *Export) option(op uint32, payload []byte, accept func(uint32, []byte) error) error {
	if err := e.deadline(); err != nil {
		return err
	}
	h := make([]byte, 16)
	be.PutUint64(h, optionMagic)
	be.PutUint32(h[8:], op)
	be.PutUint32(h[12:], uint32(len(payload)))
	if err := e.write(append(h, payload...)); err != nil {
		return err
	}
	for i := 0; i < 8; i++ {
		h, err := e.read(20)
		if err != nil {
			return err
		}
		if be.Uint64(h) != optionReplyMagic || be.Uint32(h[8:]) != op {
			return errors.New("invalid NBD option reply")
		}
		kind, n := be.Uint32(h[12:]), be.Uint32(h[16:])
		if n > 8192 {
			return errors.New("NBD option reply exceeds bound")
		}
		b, err := e.read(int(n))
		if err != nil {
			return err
		}
		if kind == 1 {
			if n != 0 {
				return errors.New("invalid NBD acknowledgement")
			}
			return nil
		}
		if kind&0x80000000 != 0 {
			return fmt.Errorf("NBD option %d refused; a new full backup may be required", op)
		}
		if accept == nil {
			return errors.New("unexpected NBD option data")
		}
		if err = accept(kind, b); err != nil {
			return err
		}
	}
	return errors.New("too many NBD option replies")
}

func (e *Export) negotiate(name, bitmap string) error {
	if err := e.deadline(); err != nil {
		return err
	}
	h, err := e.read(18)
	if err != nil {
		return err
	}
	if string(h[:8]) != "NBDMAGIC" || be.Uint64(h[8:]) != optionMagic || be.Uint16(h[16:])&1 == 0 {
		return errors.New("fixed newstyle NBD is required")
	}
	flags := uint32(1)
	if be.Uint16(h[16:])&2 != 0 {
		flags |= 2
	}
	b := make([]byte, 4)
	be.PutUint32(b, flags)
	if err = e.write(b); err != nil {
		return err
	}
	if err = e.option(8, nil, nil); err != nil {
		return err
	}
	query := "qemu:dirty-bitmap:" + bitmap
	b = append(field(name), 0, 0, 0, 1)
	b = append(b, field(query)...)
	found := false
	if err = e.option(10, b, func(kind uint32, b []byte) error {
		if kind != 4 || len(b) < 4 || string(b[4:]) != query || found {
			return errors.New("unexpected dirty bitmap metadata")
		}
		e.contextID = be.Uint32(b)
		found = true
		return nil
	}); err != nil {
		return err
	}
	if !found {
		return errors.New("required dirty bitmap is unavailable; create a new full backup")
	}
	b = append(field(name), 0, 1, 0, 3) // Request block constraints as well as mandatory export info.
	gotSize, gotBlock := false, false
	err = e.option(7, b, func(kind uint32, b []byte) error {
		if kind != 3 || len(b) < 2 {
			return errors.New("invalid NBD export info")
		}
		switch be.Uint16(b) {
		case 0:
			if gotSize || len(b) != 12 || be.Uint64(b[2:]) != uint64(e.size) || be.Uint16(b[10:])&3 != 3 {
				return errors.New("NBD capacity changed or export is not read-only")
			}
			gotSize = true
		case 3:
			if gotBlock || len(b) != 14 {
				return errors.New("invalid NBD block constraints")
			}
			min, pref, max := be.Uint32(b[2:]), be.Uint32(b[6:]), be.Uint32(b[10:])
			if min == 0 || min > 512 || min&(min-1) != 0 || pref < min || max < maxRead {
				return errors.New("unsupported NBD block constraints")
			}
			gotBlock = true
		default:
			return errors.New("unexpected NBD export info")
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !gotSize || !gotBlock {
		return errors.New("NBD export constraints are missing")
	}
	return nil
}

func (e *Export) request(kind, flags uint16, offset int64, n uint32) error {
	if err := e.deadline(); err != nil {
		return err
	}
	e.cookie++
	b := make([]byte, 28)
	be.PutUint32(b, 0x25609513)
	be.PutUint16(b[4:], flags)
	be.PutUint16(b[6:], kind)
	be.PutUint64(b[8:], e.cookie)
	be.PutUint64(b[16:], uint64(offset))
	be.PutUint32(b[24:], n)
	return e.write(b)
}
func (e *Export) reply() (uint16, uint16, []byte, error) {
	h, err := e.read(20)
	if err != nil {
		return 0, 0, nil, err
	}
	flags, kind, n := be.Uint16(h[4:]), be.Uint16(h[6:]), be.Uint32(h[16:])
	if be.Uint32(h) != 0x668e33ef || be.Uint64(h[8:]) != e.cookie || flags&^uint16(1) != 0 || n > maxRead+16 {
		return 0, 0, nil, errors.New("invalid structured NBD reply")
	}
	b, err := e.read(int(n))
	if err != nil {
		return 0, 0, nil, err
	}
	if kind&0x8000 != 0 {
		return 0, 0, nil, errors.New("NBD backup export reported a read error")
	}
	return flags, kind, b, nil
}

// Dirty returns one bounded run, including clean runs. Even explicitly zeroed
// dirty blocks must be read; allocation holes do not mean "unchanged".
func (e *Export) Dirty(offset int64) (length int64, dirty bool, err error) {
	if offset < 0 || offset >= e.size || offset%512 != 0 {
		return 0, false, errors.New("invalid bitmap offset")
	}
	n := uint32(min(e.size-offset, 1<<30))
	if err = e.request(7, 8, offset, n); err != nil {
		return
	}
	found := false
	for i := 0; i < 2; i++ {
		flags, kind, b, er := e.reply()
		if er != nil {
			return 0, false, er
		}
		if kind == 5 {
			if found || len(b) != 12 || be.Uint32(b) != e.contextID {
				return 0, false, errors.New("wrong or duplicated bitmap context")
			}
			length = int64(be.Uint32(b[4:]))
			state := be.Uint32(b[8:])
			if length <= 0 || length > int64(n) || length%512 != 0 || state > 1 {
				return 0, false, errors.New("invalid dirty bitmap extent")
			}
			dirty = state == 1
			found = true
		} else if kind != 0 || len(b) != 0 || flags != 1 {
			return 0, false, errors.New("unexpected bitmap reply")
		}
		if flags == 1 {
			if !found {
				return 0, false, errors.New("missing bitmap extent")
			}
			return length, dirty, nil
		}
	}
	return 0, false, errors.New("unterminated bitmap reply")
}

func (e *Export) ReadAt(p []byte, offset int64) (int, error) {
	if len(p) == 0 || len(p) > maxRead || offset < 0 || offset > e.size-int64(len(p)) || offset%512 != 0 || len(p)%512 != 0 {
		return 0, errors.New("invalid incremental read range")
	}
	if err := e.request(0, 0, offset, uint32(len(p))); err != nil {
		return 0, err
	}
	// Sector coverage detects gaps/overlap even if the server reorders chunks.
	coverage := make([]bool, len(p)/512)
	filled := 0
	for chunks := 0; chunks <= len(coverage); chunks++ {
		flags, kind, b, err := e.reply()
		if err != nil {
			return 0, err
		}
		if kind == 0 {
			if len(b) != 0 || flags != 1 {
				return 0, errors.New("invalid read terminator")
			}
		} else {
			if (kind != 1 && kind != 2) || len(b) < 12 {
				return 0, errors.New("unexpected NBD read content")
			}
			start := be.Uint64(b)
			var data []byte
			length := len(b) - 8
			if kind == 1 {
				data = b[8:]
			} else {
				if len(b) != 12 {
					return 0, errors.New("invalid zero run")
				}
				length = int(be.Uint32(b[8:]))
			}
			if start < uint64(offset) || start > uint64(offset)+uint64(len(p)) || length <= 0 || uint64(length) > uint64(offset)+uint64(len(p))-start || start%512 != 0 || length%512 != 0 {
				return 0, errors.New("NBD read content outside requested range")
			}
			pos := int(start - uint64(offset))
			for s := pos / 512; s < (pos+length)/512; s++ {
				if coverage[s] {
					return 0, errors.New("overlapping NBD read content")
				}
				coverage[s] = true
			}
			if kind == 1 {
				copy(p[pos:pos+length], data)
			} else {
				clear(p[pos : pos+length])
			}
			filled += length
		}
		if flags == 1 {
			if filled != len(p) {
				return 0, errors.New("incomplete NBD read")
			}
			return len(p), nil
		}
	}
	return 0, errors.New("too many NBD read chunks")
}

func allZero(b []byte) bool { return bytes.Count(b, []byte{0}) == len(b) }
