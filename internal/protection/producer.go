// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"errors"
	"os"
	"time"
)

// ProduceRaw grants an internal converter only a new exclusive RAW file handle.
// Mount/identity checks cancel the producer promptly; completion always requires
// independent hashing. It is never exposed as a generic command API.
func (s *Stage) ProduceRaw(ctx context.Context, name string, produce func(context.Context, *os.File) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.check(); e != nil {
		return e
	}
	var spec *ArtifactSpec
	for i := range s.intent.Artifacts {
		a := &s.intent.Artifacts[i]
		if a.Name == name {
			spec = a
		}
	}
	if spec == nil || spec.Role != "disk" || spec.Format != "raw" {
		return errors.New("only a declared RAW disk may be generated")
	}
	f, e := s.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	success := false
	defer func() {
		f.Close()
		if !success {
			s.failed = true
		}
	}()
	if e = f.Truncate(spec.Bytes); e != nil {
		return e
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	watch := make(chan error, 1)
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-done:
				watch <- nil
				return
			case <-ctx.Done():
				watch <- ctx.Err()
				return
			case <-tick.C:
				if e := s.check(); e != nil {
					cancel()
					watch <- e
					return
				}
			}
		}
	}()
	err := produce(ctx, f)
	close(done)
	watchErr := <-watch
	if err != nil {
		return err
	}
	if watchErr != nil {
		return watchErr
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	sum, e := hashArtifact(ctx, s.root, *spec, s.check)
	if e != nil {
		return e
	}
	s.sums[name] = sum
	success = true
	return nil
}
