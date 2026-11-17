// SPDX-License-Identifier: GPL-2.0-only
package startup

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

const parent = "00000000-0000-4000-a000-000000000001"
const child = "00000000-0000-4000-a000-000000000002"

func TestDependencyOrderAndReadiness(t *testing.T) {
	r := Rules{parent: {Ready: "tcp", Address: "192.0.2.1:443", Timeout: 2}, child: {Ready: "http", Address: "https://[2001:db8::1]/ready", Timeout: 1, After: []string{parent}, OnArrayStart: true}}
	if e := r.Validate(); e != nil {
		t.Fatal(e)
	}
	order, e := r.Order(r.Roots(true))
	if e != nil || !reflect.DeepEqual(order, []string{parent, child}) {
		t.Fatal(order, e)
	}
	p := r[parent]
	p.After = []string{child}
	r[parent] = p
	if e = r.Validate(); e == nil || !strings.Contains(e.Error(), "cycle") {
		t.Fatal("accepted cyclic startup policy", e)
	}
	delete(r, parent)
	if e = r.Validate(); e == nil {
		t.Fatal("accepted dangling dependency")
	}
	for _, address := range []string{"https://example.test/ready", "http://127.0.0.1/", "http://user@192.0.2.1/", "http://192.0.2.1/?secret=x", "http://192.0.2.1:90000/ready"} {
		if e = (Rules{child: {Ready: "http", Address: address, Timeout: 1}}).Validate(); e == nil {
			t.Fatal("invalid readiness address accepted", address)
		}
	}
}

type disappearing struct {
	reads   int
	started []string
}

func (d *disappearing) State(_ context.Context, id string) (string, error) {
	if id == parent {
		d.reads++
		if d.reads <= 2 {
			return "running", nil
		}
	}
	return "shut off", nil
}
func (d *disappearing) Start(_ context.Context, id string) error {
	d.started = append(d.started, id)
	return nil
}
func (d *disappearing) Owned(context.Context, []string) error { return nil }
func (d *disappearing) Agent(context.Context, string) error   { return nil }
func TestDependencyStopsDuringStartup(t *testing.T) {
	r := Rules{parent: {Ready: "running", Timeout: 1}, child: {After: []string{parent}, Ready: "running", Timeout: 1}}
	d := new(disappearing)
	e := r.Run(context.Background(), []string{parent, child}, d, func(string) error { return nil })
	if e == nil || !strings.Contains(e.Error(), "lost readiness") || len(d.started) > 0 {
		t.Fatal(e, d.started)
	}
}
