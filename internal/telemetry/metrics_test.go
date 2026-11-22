package telemetry

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unraid-advanced-vm/internal/virt"
)

type metricsRunner struct {
	names   atomic.Int32
	active  atomic.Int32
	maximum atomic.Int32
}

func (r *metricsRunner) Run(ctx context.Context, executable string, args ...string) ([]byte, error) {
	if executable != "virsh" || len(args) < 6 || args[3] != "--readonly" {
		return nil, fmt.Errorf("collector did not request read-only access")
	}
	switch args[4] {
	case "list":
		var rows []string
		for i := 0; i < 100; i++ {
			rows = append(rows, fmt.Sprintf("%08x-bbbb-cccc-dddd-eeeeeeeeeeee", i))
		}
		return []byte(strings.Join(rows, "\n")), nil
	case "domstats":
		current := r.active.Add(1)
		defer r.active.Add(-1)
		for old := r.maximum.Load(); current > old; old = r.maximum.Load() {
			if r.maximum.CompareAndSwap(old, current) {
				break
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Millisecond):
		}
		id := args[len(args)-1]
		if !virt.ValidUUID(id) {
			return nil, fmt.Errorf("not addressed by UUID")
		}
		var value uint64
		fmt.Sscanf(id[:8], "%x", &value)
		return []byte(fmt.Sprintf("Domain: 'name-%d'\n  cpu.time=%d\n  balloon.current=1048576\n  block.0.path='/must/not/be/stored'\n", r.names.Load(), value)), nil
	}
	return nil, fmt.Errorf("unexpected command")
}
func TestMetricsKeepUUIDAcrossRenameAndBoundConcurrency(t *testing.T) {
	runner := &metricsRunner{}
	c := &Collector{Client: &virt.Client{Runner: runner}}
	for rename := 0; rename < 2; rename++ {
		runner.names.Store(int32(rename))
		values, err := c.Read(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(values) != 100 {
			t.Fatal("incomplete simulated inventory")
		}
		for i := 0; i < 100; i++ {
			id := fmt.Sprintf("%08x-bbbb-cccc-dddd-eeeeeeeeeeee", i)
			if values[id]["cpu.time"] != uint64(i) || len(values[id]) != 2 {
				t.Fatal("identity changed or nonnumeric metadata retained")
			}
		}
	}
	if runner.maximum.Load() > 4 || runner.active.Load() != 0 {
		t.Fatal("collector exceeded its concurrency bound")
	}
}
func TestMetricParserRejectsAmbiguousAndOversizedRecords(t *testing.T) {
	for _, raw := range []string{"", "Domain: 'aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee'\ncpu.time=1", "Domain: 'one'\nDomain: 'two'", "Domain: 'one'\ncpu.time=1\ncpu.time=2"} {
		if _, _, err := parseMetrics([]byte(raw)); err == nil {
			t.Fatalf("accepted ambiguous output %q", raw)
		}
	}
	raw := "Domain: 'one'\n"
	for i := 0; i < 513; i++ {
		raw += fmt.Sprintf("block.%d.count=1\n", i)
	}
	if _, _, err := parseMetrics([]byte(raw)); err == nil {
		t.Fatal("accepted oversized statistics")
	}
	values, _, err := parseMetrics([]byte("Domain: 'one'\ncpu.time=123\ninvalid=-1\npath='/secret'\nquoted\"key=1\n"))
	if err != nil || len(values) != 1 || values["cpu.time"] != 123 {
		t.Fatal("invalid numeric fields were retained")
	}
}
func TestMetricCancellationDoesNotPublishPartialResult(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Millisecond)
	defer cancel()
	c := &Collector{Client: &virt.Client{Runner: &metricsRunner{}}}
	result, err := c.Read(ctx)
	if err == nil || result != nil {
		t.Fatal("cancelled collection returned a complete sample")
	}
}

func TestChartCountersAndDeviceReplacement(t *testing.T) {
	const base = "Domain: 'vm'\nvcpu.current=2\nvcpu.0.time=8\nvcpu.1.time=12\nblock.0.name=vdb\nblock.0.rd.bytes=5\nblock.0.path="
	a, _, err := parseMetrics([]byte(base + "/private/a"))
	if err != nil || a["vcpu.time.sum"] != 20 {
		t.Fatal(a, err)
	}
	b, _, err := parseMetrics([]byte(base + "/private/b"))
	if err != nil || a["block.0.identity"] == b["block.0.identity"] {
		t.Fatal("replacement not detected", err)
	}
	c, _, err := parseMetrics([]byte(strings.Replace(base, "vcpu.0.time=8", "", 1) + "/private/c"))
	if _, ok := c["vcpu.time.sum"]; err != nil || ok {
		t.Fatal("incomplete vCPU series", err)
	}
}

func TestGuestMemoryTimestampReachesTheCharts(t *testing.T) {
	for _, key := range []string{"balloon.last-update", "balloon.last_update"} {
		values, _, err := parseMetrics([]byte("Domain: 'workload'\n" + key + "=1795278300\nballoon.available=353476\nballoon.usable=296328\nunknown-field=42\n"))
		if err != nil || values["balloon.last-update"] != 1795278300 || len(values) != 3 {
			t.Fatal("incorrect guest memory observation", values, err)
		}
	}
}
