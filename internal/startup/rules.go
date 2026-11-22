// SPDX-License-Identifier: GPL-2.0-only
package startup

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Rule struct {
	After        []string `json:"after"`
	Ready        string   `json:"ready"`
	Address      string   `json:"address,omitempty"`
	Timeout      int      `json:"timeout"`
	OnArrayStart bool     `json:"onArrayStart,omitempty"`
}
type Rules map[string]Rule

var uuid = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

func (r Rules) Order(roots []string) ([]string, error) {
	if len(r) > 64 {
		return nil, errors.New("up to 64 startup policies are supported")
	}
	seen := map[string]byte{}
	out := []string{}
	var visit func(string) error
	visit = func(id string) error {
		if seen[id] == 1 {
			return errors.New("startup dependency cycle at " + id)
		}
		if seen[id] == 2 {
			return nil
		}
		rule, ok := r[id]
		if !ok || !uuid.MatchString(id) {
			return errors.New("a dependency has no startup policy")
		}
		seen[id] = 1
		deps := slices.Clone(rule.After)
		slices.Sort(deps)
		for i, d := range deps {
			if i > 0 && d == deps[i-1] {
				return errors.New("duplicate dependency")
			}
			if e := visit(d); e != nil {
				return e
			}
		}
		seen[id] = 2
		out = append(out, id)
		return nil
	}
	roots = slices.Clone(roots)
	slices.Sort(roots)
	for _, id := range roots {
		if e := visit(id); e != nil {
			return nil, e
		}
	}
	return out, nil
}
func (r Rules) Roots(arrayOnly bool) []string {
	var out []string
	for id, rule := range r {
		if !arrayOnly || rule.OnArrayStart {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}
func (r Rules) Validate() error {
	if _, e := r.Order(r.Roots(false)); e != nil {
		return e
	}
	for _, v := range r {
		if v.Timeout < 1 || v.Timeout > 300 || len(v.After) > 63 || len(v.Address) > 1024 {
			return errors.New("startup timeout must be 1–300 seconds and the graph must fit within 64 VMs")
		}
		switch v.Ready {
		case "running", "agent":
			if v.Address != "" {
				return errors.New("this readiness check takes no address")
			}
		case "tcp":
			hp, e := netip.ParseAddrPort(v.Address)
			if e != nil || hp.Port() == 0 || !usableIP(hp.Addr()) {
				return errors.New("TCP readiness needs a guest IP and port")
			}
		case "http":
			u, e := url.Parse(v.Address)
			if e != nil || u.Scheme != "http" && u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				return errors.New("HTTP readiness needs a guest URL without credentials or query parameters")
			}
			ip, e := netip.ParseAddr(u.Hostname())
			if e != nil || !usableIP(ip) {
				return errors.New("HTTP readiness needs a literal guest IP address")
			}
			if u.Port() != "" {
				n, e := strconv.ParseUint(u.Port(), 10, 16)
				if e != nil || n == 0 {
					return errors.New("invalid readiness port")
				}
			}
		default:
			return errors.New("unknown startup readiness check")
		}
	}
	return nil
}
func usableIP(ip netip.Addr) bool {
	return ip.IsValid() && ip.IsGlobalUnicast() && !ip.IsLoopback() && ip.Zone() == ""
}

type Domain interface {
	State(context.Context, string) (string, error)
	Start(context.Context, string) error
	Agent(context.Context, string) error
	Owned(context.Context, []string) error
}
type Blocked struct{ Message string }

func (b *Blocked) Error() string                      { return b.Message }
func (b *Blocked) ConfirmedFailure() (string, string) { return "STARTUP_BLOCKED", b.Message }

// Probe checks the currently observed readiness once, within the caller's deadline.
func Probe(ctx context.Context, d Domain, id string, r Rule) bool {
	state, e := d.State(ctx, id)
	if e != nil || state != "running" {
		return false
	}
	switch r.Ready {
	case "running":
		return true
	case "agent":
		return d.Agent(ctx, id) == nil
	case "tcp":
		conn, e := (&net.Dialer{}).DialContext(ctx, "tcp", r.Address)
		if e != nil {
			return false
		}
		conn.Close()
		return true
	case "http":
		req, e := http.NewRequestWithContext(ctx, "GET", r.Address, nil)
		if e != nil {
			return false
		}
		client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, e := client.Do(req)
		if e != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode >= 200 && resp.StatusCode < 300
	}
	return false
}

// Check dependency readiness again before starting each dependent. A user stop
// during the run is respected. Service restarts never replay power commands.
func (r Rules) Run(ctx context.Context, order []string, d Domain, cp func(string) error) error {
	failed := map[string]string{}
	var reasons []string
	for _, id := range order {
		if e := ctx.Err(); e != nil {
			return e
		}
		rule := r[id]
		for _, dep := range rule.After {
			why := failed[dep]
			if why == "" {
				p, stop := context.WithTimeout(ctx, 3*time.Second)
				ok := Probe(p, d, dep, r[dep])
				stop()
				if !ok {
					why = "dependency lost readiness: " + dep
				}
			}
			if why != "" {
				failed[id] = id + " depends on " + why
				break
			}
		}
		if failed[id] != "" {
			reasons = append(reasons, failed[id])
			continue
		}
		if e := d.Owned(ctx, order); e != nil {
			return e
		}
		state, e := d.State(ctx, id)
		if e != nil {
			return e
		}
		if state == "shut off" {
			if e = cp("starting_" + id); e != nil {
				return e
			}
			if e = d.Start(ctx, id); e != nil {
				return fmt.Errorf("start outcome requires inspection for %s: %w", id, e)
			}
		} else if state != "running" {
			failed[id] = id + " is " + state
			reasons = append(reasons, failed[id])
			continue
		}
		if e = cp("waiting_" + id); e != nil {
			return e
		}
		ok := WaitReady(ctx, d, id, rule)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !ok {
			failed[id] = id + " timed out waiting for " + rule.Ready
			reasons = append(reasons, failed[id])
		}
	}
	if len(reasons) != 0 {
		return &Blocked{"Startup blocked: " + strings.Join(reasons, "; ")}
	}
	return nil
}

// WaitReady requires a running domain and its configured guest-level check
// within one shared deadline for all attempts.
func WaitReady(ctx context.Context, d Domain, id string, rule Rule) bool {
	wait, stop := context.WithTimeout(ctx, time.Duration(rule.Timeout)*time.Second)
	defer stop()
	ok := false
	for wait.Err() == nil {
		attempt, cancel := context.WithTimeout(wait, 3*time.Second)
		ok = Probe(attempt, d, id, rule)
		cancel()
		if ok {
			break
		}
		select {
		case <-wait.Done():
		case <-time.After(time.Second):
		}
	}
	return ok
}
