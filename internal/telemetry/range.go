// SPDX-License-Identifier: GPL-2.0-only
package telemetry

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unraid-advanced-vm/internal/storage"
	"unraid-advanced-vm/internal/virt"
)

var windows = map[string]time.Duration{"1h": time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour}

type RangePoint struct {
	Entry
	Prior *Entry `json:"prior"`
	Break bool   `json:"lineBreak,omitempty"`
}
type MetricRange struct {
	Start           time.Time    `json:"start"`
	End             time.Time    `json:"end"`
	BucketSeconds   int          `json:"bucketSeconds"`
	Samples         []RangePoint `json:"samples"`
	PoolUnavailable bool         `json:"poolUnavailable,omitempty"`
}

// UTC-aligned bins retain a real reading and its immediate neighbour. Rates must
// use that neighbour even when intermediate readings are omitted from the graph.
type rangeBuilder struct {
	start, end time.Time
	width      time.Duration
	id         string
	bins       map[int64]RangePoint
	prev       *Entry
	prevState  int
	cadence    int
	ram        []Entry
}

func (b *rangeBuilder) add(at time.Time, body json.RawMessage) error {
	if at.Before(b.start) || at.After(b.end) {
		return nil
	}
	if len(body) == 0 {
		b.prev = nil
		return nil
	}
	if len(body) > 64<<10 || !json.Valid(body) {
		return errors.New("invalid VM history observation")
	}
	var info struct {
		State    int `json:"state.state"`
		Interval int `json:"sample.interval"`
	}
	if err := json.Unmarshal(body, &info); err != nil {
		return err
	}
	data, err := json.Marshal(map[string]json.RawMessage{b.id: body})
	if err != nil {
		return err
	}
	current := Entry{At: at, Data: data}
	key := at.UnixNano() / int64(b.width)
	previous := b.bins[key]
	cadence := info.Interval
	if cadence <= 0 {
		cadence = b.cadence
	}
	gap := b.prev == nil || at.Sub(b.prev.At) > time.Duration(cadence)*time.Second*5/2 || info.State != b.prevState
	if !previous.At.After(at) && !(previous.At.Equal(at) && b.prev == nil) {
		b.bins[key] = RangePoint{Entry: current, Prior: b.prev, Break: gap || previous.Break}
	}
	b.prev = &current
	b.prevState = info.State
	return nil
}

func (b *rangeBuilder) readPool(ctx context.Context, directory string) error {
	g, err := storage.Open(directory)
	if err != nil {
		return err
	}
	dir, err := g.Pin()
	if err != nil {
		return err
	}
	defer dir.Close()
	path := filepath.Join(fmt.Sprintf("/proc/self/fd/%d", dir.Fd()), "history.sqlite")
	return withHistoryDB(ctx, path, g.Check, b.scan)
}

func (b *rangeBuilder) scan(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT at, json_extract(CAST(body AS TEXT), ?) FROM samples WHERE at>=? AND at<=? ORDER BY at`, `$."`+b.id+`"`, b.start.UnixNano(), b.end.UnixNano())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var nanos int64
		var body []byte
		if err = rows.Scan(&nanos, &body); err != nil {
			return err
		}
		at := time.Unix(0, nanos).UTC()
		if err = b.consumeRAM(ctx, at); err != nil {
			return err
		}
		if err = b.add(at, body); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Merge in timestamp order. A pool row is the same immutable observation
// as a RAM entry bearing the same timestamp, so consume that timestamp once.
func (b *rangeBuilder) consumeRAM(ctx context.Context, until time.Time) error {
	for len(b.ram) > 0 && !b.ram[0].At.After(until) {
		if err := ctx.Err(); err != nil {
			return err
		}
		sample := b.ram[0]
		b.ram = b.ram[1:]
		if sample.At.Equal(until) {
			continue
		}
		var host map[string]json.RawMessage
		if err := json.Unmarshal(sample.Data, &host); err != nil {
			return err
		}
		if err := b.add(sample.At, host[b.id]); err != nil {
			return err
		}
	}
	return nil
}
func (c *Collector) Range(ctx context.Context, id, window, source string) (MetricRange, error) {
	duration, ok := windows[window]
	if !ok || !virt.ValidUUID(id) || (source != "all" && source != "tail") {
		return MetricRange{}, errors.New("invalid telemetry range")
	}
	end := time.Now().UTC()
	s := c.Settings.Get()
	b := rangeBuilder{start: end.Add(-duration), end: end, width: duration / 360, id: strings.ToLower(id), bins: map[int64]RangePoint{}, cadence: s.SampleSeconds}
	result := MetricRange{Start: b.start, End: end, BucketSeconds: int(b.width / time.Second), Samples: []RangePoint{}}
	from := b.start
	if source == "tail" {
		from = maxTime(from, end.Add(-max(3*b.width, 3*time.Duration(s.SampleSeconds)*time.Second)))
	}
	ram := c.Metrics.Snapshot()
	// Wall time can change between observations. Sort only the private slice.
	sort.SliceStable(ram, func(i, j int) bool { return ram[i].At.Before(ram[j].At) })
	ram = ram[sort.Search(len(ram), func(i int) bool { return !ram[i].At.Before(from) }):]
	b.ram = ram
	if source == "all" && s.HistoryPath() != "" {
		if err := b.readPool(ctx, s.HistoryPath()); err != nil {
			result.PoolUnavailable = true
			clear(b.bins)
			b.prev = nil
			b.ram = ram
		}
	}
	if err := b.consumeRAM(ctx, end.Add(time.Nanosecond)); err != nil {
		return MetricRange{}, err
	}
	for _, point := range b.bins {
		result.Samples = append(result.Samples, point)
	}
	sort.Slice(result.Samples, func(i, j int) bool { return result.Samples[i].At.Before(result.Samples[j].At) })
	// Very large device topologies may require fewer plotted points. Preserve
	// the two boundaries, real timestamps and original rate neighbours.
	for len(result.Samples) > 2 {
		size := 0
		for _, v := range result.Samples {
			size += len(v.Data) + 192
			if v.Prior != nil {
				size += len(v.Prior.Data)
			}
		}
		if size <= 2<<20 {
			break
		}
		all := result.Samples
		kept := make([]RangePoint, 0, len(all)/2+2)
		for i, v := range all {
			if i%2 == 0 || i == len(all)-1 {
				if i > 0 {
					v.Break = v.Break || all[i-1].Break
				}
				kept = append(kept, v)
			}
		}
		result.Samples = kept
	}
	return result, nil
}
func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
