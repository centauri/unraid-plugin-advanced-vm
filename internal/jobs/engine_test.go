package jobs

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unraid-advanced-vm/internal/journal"
	"unraid-advanced-vm/internal/model"
)

type fake struct {
	mu             sync.Mutex
	revision       string
	calls          []string
	failConfig     bool
	previewCalls   int
	driftOnReview  bool
	driftAfterLive bool
	observedDrift  bool
}

func (f *fake) VM(context.Context, string) (model.VM, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return model.VM{Revision: f.revision, SavedXML: "preserved"}, nil
}
func (f *fake) Preview(_ context.Context, ch model.Change) (model.Plan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.previewCalls++
	before := map[string]model.ScopeValue{}
	scopes := []string{ch.Mode}
	if ch.Mode == "both" {
		scopes = []string{"live", "config"}
	}
	for _, scope := range scopes {
		value := "original"
		observed := "100"
		if f.driftOnReview && f.previewCalls > 1 || f.driftAfterLive && scope == "config" && len(f.calls) > 0 {
			value = "changed"
		}
		if f.observedDrift && f.previewCalls > 1 {
			observed = "200"
		}
		before[scope] = model.ScopeValue{Value: value, Observed: observed}
	}
	return model.Plan{ID: model.ID(), Change: ch, Revision: f.revision, Expires: time.Now().Add(time.Minute), Resources: []string{"vm:a"}, BeforeScopes: before}, nil
}
func (f *fake) Apply(_ context.Context, _ model.Change, s string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
	if s == "config" && f.failConfig {
		return errors.New("disk full")
	}
	return nil
}
func (f *fake) Verify(context.Context, model.Change, string) (bool, error) { return true, nil }
func setup(t *testing.T, f *fake) (*Engine, *journal.Store) {
	t.Helper()
	s, e := journal.Open(filepath.Join(t.TempDir(), "db"), func() error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	engine := New(s, f)
	if e = engine.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { engine.Stop(); s.Close() })
	return engine, s
}
func wait(t *testing.T, s *journal.Store, id string) model.Job {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		j, e := s.Get(id)
		if e != nil {
			t.Fatal(e)
		}
		if j.Terminal() || j.State == "partial" || j.State == "recovery_required" {
			return j
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("job did not settle")
	return model.Job{}
}
func TestPartialLiveThenConfigFailure(t *testing.T) {
	f := &fake{revision: "initial", failConfig: true}
	e, s := setup(t, f)
	p, err := e.Preview(context.Background(), model.Change{Mode: "both", VMID: "a"})
	if err != nil {
		t.Fatal(err)
	}
	j, err := e.Submit(context.Background(), p.ID, "0123456789012345")
	if err != nil {
		t.Fatal(err)
	}
	j = wait(t, s, j.ID)
	if j.State != "partial" || !j.LiveVerified || j.SavedVerified {
		t.Fatalf("incorrect partial state: %+v", j)
	}
	dup, err := e.Submit(context.Background(), p.ID, "0123456789012345")
	if err != nil || dup.ID != j.ID {
		t.Fatal("duplicate not returned")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) != 2 {
		t.Fatal("operation replayed")
	}
}
func TestStalePreviewNeverMutates(t *testing.T) {
	f := &fake{revision: "a"}
	e, _ := setup(t, f)
	p, _ := e.Preview(context.Background(), model.Change{Mode: "live"})
	f.mu.Lock()
	f.revision = "b"
	f.mu.Unlock()
	if _, err := e.Submit(context.Background(), p.ID, "0123456789012345"); err == nil {
		t.Fatal("stale revision accepted")
	}
	if len(f.calls) != 0 {
		t.Fatal("mutation occurred")
	}
}

func TestObservedTuningDriftPreventsUnreviewedChanges(t *testing.T) {
	for _, tt := range []struct {
		name                    string
		afterLive, observedOnly bool
		state                   string
		calls                   int
	}{
		{"before first submission", false, false, "failed", 0},
		{"between live and saved", true, false, "partial", 1},
		{"guest observation only", false, true, "succeeded", 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fake{revision: "stable", driftOnReview: !tt.afterLive && !tt.observedOnly, driftAfterLive: tt.afterLive, observedDrift: tt.observedOnly}
			e, s := setup(t, f)
			p, err := e.Preview(context.Background(), model.Change{VMID: "a", Mode: "both"})
			if err != nil {
				t.Fatal(err)
			}
			j, err := e.Submit(context.Background(), p.ID, "0123456789012345")
			if err != nil {
				t.Fatal(err)
			}
			j = wait(t, s, j.ID)
			f.mu.Lock()
			defer f.mu.Unlock()
			if j.State != tt.state || len(f.calls) != tt.calls {
				t.Fatal(j.State, f.calls)
			}
		})
	}
}

type planIdentityFake struct {
	*fake
	applied, verified []string
}

func (f *planIdentityFake) Preview(ctx context.Context, ch model.Change) (model.Plan, error) {
	p, e := f.fake.Preview(ctx, ch)
	p.Before = map[string]string{"fileIdentity": "original-file"}
	return p, e
}
func (f *planIdentityFake) ApplyPlan(_ context.Context, p model.Plan, scope string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applied = append(f.applied, p.Before["fileIdentity"])
	return errors.New("submission outcome uncertain")
}
func (f *planIdentityFake) VerifyPlan(_ context.Context, p model.Plan, scope string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verified = append(f.verified, p.Before["fileIdentity"])
	return true, nil
}
func TestDurablePlanIdentityUsedForSubmissionAndRecovery(t *testing.T) {
	store, err := journal.Open(filepath.Join(t.TempDir(), "db"), func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	backend := &planIdentityFake{fake: &fake{revision: "initial"}}
	engine := New(store, backend)
	if err = engine.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	p, err := engine.Preview(context.Background(), model.Change{VMID: "a", Kind: "disk.attach", Mode: "config"})
	if err != nil {
		t.Fatal(err)
	}
	j, err := engine.Submit(context.Background(), p.ID, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	j = wait(t, store, j.ID)
	engine.Stop()
	if j.State != "recovery_required" {
		t.Fatal(j.State)
	}
	// Recreate the coordinator from the durable journal, without retaining its RAM previews.
	restarted := New(store, backend)
	if err = restarted.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer restarted.Stop()
	outcome, err := restarted.Inspect(context.Background(), j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if outcome["outcomes"].(map[string]string)["config"] != "verified" {
		t.Fatal(outcome)
	}
	backend.mu.Lock()
	defer backend.mu.Unlock()
	if len(backend.calls) != 0 || len(backend.applied) != 1 || backend.applied[0] != "original-file" || len(backend.verified) != 1 || backend.verified[0] != "original-file" {
		t.Fatal("plan identity lost or command replayed", backend)
	}
}

func TestReadOnlySubmissionCannotExecuteVMChanges(t *testing.T) {
	f := &fake{revision: "initial"}
	e, _ := setup(t, f)
	p, err := e.Preview(context.Background(), model.Change{Kind: "disk.grow", Mode: "live", VMID: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.SubmitReadOnly(context.Background(), p.ID, "verification-key-123"); err == nil {
		t.Fatal("VM mutation entered read-only endpoint")
	}
	job, err := e.Submit(context.Background(), p.ID, "normal-vm-change-key")
	if err != nil {
		t.Fatal(err)
	}
	_ = wait(t, e.Store, job.ID)
	if _, err = e.SubmitReadOnly(context.Background(), p.ID, "normal-vm-change-key"); err == nil {
		t.Fatal("existing VM job accepted through read-only endpoint")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) != 1 {
		t.Fatal("read-only endpoint executed or replayed a mutation")
	}
}

func TestOversizedPreviewIsNeverCached(t *testing.T) {
	e, _ := setup(t, &fake{revision: "a"})
	_, err := e.Preview(context.Background(), model.Change{Mode: "live", Value: strings.Repeat("x", 32<<10)})
	if err == nil || len(e.plans) != 0 {
		t.Fatal("oversized preview was retained", err)
	}
	if _, err = e.Preview(context.Background(), model.Change{Mode: "live", Value: "1024"}); err != nil {
		t.Fatal(err)
	}
}
