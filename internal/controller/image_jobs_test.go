package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leogr/yoloctl/internal/imagejob"
)

type jobBackend struct {
	started                 chan ImagePhase
	release                 chan struct{}
	mu                      sync.Mutex
	running, peak, released int
	ignoreCancellation      bool
	preflights              int
}

func (b *jobBackend) Preflight(context.Context, ImageRecipe) error {
	b.mu.Lock()
	b.preflights++
	b.mu.Unlock()
	return nil
}
func (b *jobBackend) Build(ctx context.Context, _ ImageRecipe, p ImagePhase) (PinnedImage, error) {
	b.mu.Lock()
	b.running++
	b.peak = max(b.peak, b.running)
	b.mu.Unlock()
	defer func() { b.mu.Lock(); b.running--; b.mu.Unlock() }()
	b.started <- p
	if b.ignoreCancellation {
		<-b.release
	} else {
		select {
		case <-ctx.Done():
			return PinnedImage{}, ctx.Err()
		case <-b.release:
		}
	}
	return PinnedImage{JobID: p.JobID, Reference: p.PreparedRef, Digest: "sha256:" + strings.Repeat("a", 64), Lease: "lease-" + p.JobID}, nil
}
func (b *jobBackend) Validate(context.Context, PinnedImage) error { return nil }
func (b *jobBackend) Release(context.Context, PinnedImage) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.released++
	return nil
}
func recipe(name string) ImageRecipe {
	return ImageRecipe{Builder: "1", Platform: "linux/amd64", BaseDigest: "sha256:" + strings.Repeat("b", 64), Dockerfile: []byte("FROM scratch\nLABEL name=" + name)}
}
func newJobs(t *testing.T, cpus int) (*ImageJobs, *jobBackend) {
	t.Helper()
	s := storeServer(t)
	b := &jobBackend{started: make(chan ImagePhase, 16), release: make(chan struct{}, 16)}
	m, err := NewImageJobs(t.Context(), s, b, "vm-incarnation", cpus)
	if err != nil {
		t.Fatal(err)
	}
	return m, b
}

type acquireResult struct {
	image *RetainedImage
	err   error
}

func acquire(m *ImageJobs, ctx context.Context, r ImageRecipe) <-chan acquireResult {
	ch := make(chan acquireResult, 1)
	go func() { p, e := m.Acquire(ctx, r); ch <- acquireResult{p, e} }()
	return ch
}
func take[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for deterministic job barrier")
		var zero T
		return zero
	}
}

func TestImageJobsCapAndRetainUntilConsumerReleases(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, b := newJobs(t, 3)
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		var pending []<-chan acquireResult
		var retained []*RetainedImage
		defer func() {
			cancel()
			close(b.release)
			for _, image := range retained {
				image.Release()
			}
			for _, results := range pending {
				for result := range results {
					if result.image != nil {
						result.image.Release()
					}
				}
			}
		}()

		start := func(name string, progress func(ImageWait)) <-chan acquireResult {
			result := make(chan acquireResult, 1)
			pending = append(pending, result)
			go func() {
				defer close(result)
				image, err := m.AcquireWithStatus(ctx, recipe(name), BlockerSummary{}, progress)
				result <- acquireResult{image, err}
			}()
			return result
		}
		a := start("a", nil)
		first := awaitImageJobStage(t, ctx, b.started, "first build to enter")
		c := start("c", nil)
		second := awaitImageJobStage(t, ctx, b.started, "second build to enter")
		queued := make(chan ImageWait, 1)
		d := start("d", func(wait ImageWait) { queued <- wait })

		// Both fake builds are still held on release. Let the third job
		// reach a wait before testing whether it crossed the cap.
		synctest.Wait()
		select {
		case early := <-b.started:
			t.Fatalf("third build %s entered without a free slot", early.JobID)
		default:
		}
		wait := awaitImageJobStage(t, ctx, queued, "third build to queue at capacity")
		if wait.Kind != "build capacity" || len(wait.Blockers) != 2 {
			t.Fatalf("third build did not wait behind both active builds: %+v", wait)
		}

		b.release <- struct{}{}
		third := awaitImageJobStage(t, ctx, b.started, "third build to enter the released slot")
		b.release <- struct{}{}
		b.release <- struct{}{}
		for _, job := range []struct {
			phase  ImagePhase
			result <-chan acquireResult
		}{{first, a}, {second, c}, {third, d}} {
			got := awaitImageJobStage(t, ctx, job.result, "consumer to receive "+job.phase.JobID)
			if got.err != nil || got.image == nil {
				t.Fatalf("job %s did not return a retained output: %v", job.phase.JobID, got.err)
			}
			retained = append(retained, got.image)
			if got.image.JobID != job.phase.JobID || got.image.Reference != job.phase.PreparedRef {
				t.Fatalf("wrong output for %s: %+v", job.phase.JobID, got.image)
			}
			r, err := m.server.Receipts.Read(job.phase.JobID)
			if err != nil || r.Completion == nil || r.Completion.Status != 0 || r.Image == nil || r.Image.Output != got.image.Digest {
				t.Fatalf("wrong completion receipt for %s: %+v, %v", job.phase.JobID, r, err)
			}
		}

		b.mu.Lock()
		peak, released := b.peak, b.released
		b.mu.Unlock()
		if refs := m.RetainedReferences(); peak != 2 || released != 0 || len(refs) != 3 {
			t.Fatalf("peak=%d released=%d retained=%v", peak, released, refs)
		}
		retained[0].Release()
		for _, image := range retained {
			image.Release()
		}
		b.mu.Lock()
		released = b.released
		b.mu.Unlock()
		if released != 3 {
			t.Fatalf("released %d outputs, want 3", released)
		}
	})
}

func awaitImageJobStage[T any](t *testing.T, ctx context.Context, ch <-chan T, stage string) T {
	t.Helper()
	select {
	case value, ok := <-ch:
		if !ok {
			t.Fatalf("job channel closed while waiting for %s", stage)
		}
		return value
	case <-ctx.Done():
		t.Fatalf("waiting for %s: %v", stage, ctx.Err())
		var zero T
		return zero
	}
}

func TestCompletedImageReleaseDoesNotClaimAbandonment(t *testing.T) {
	m, b := newJobs(t, 2)
	b.release <- struct{}{}
	result, err := m.Acquire(t.Context(), recipe("completed-release"))
	if err != nil {
		t.Fatal(err)
	}
	result.Release()
	result.Release()
	r, err := m.server.Receipts.Read(result.JobID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Completion == nil || r.Completion.Status != 0 || r.Image.ReleasedAt.IsZero() || !r.Image.AbandonedAt.IsZero() || r.Image.Residual || r.abandonedImage() || r.unresolved() {
		t.Fatalf("normal release reported abandonment: %+v", r)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"abandoned_at"`) || !strings.Contains(string(raw), `"released_at"`) {
		t.Fatalf("misleading receipt: %s", raw)
	}
	orphans, err := m.server.Receipts.ImageOrphans()
	if err != nil || len(orphans) != 0 {
		t.Fatalf("normal completion produced orphan evidence: %v %v", orphans, err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.released != 1 {
		t.Fatalf("released pin %d times", b.released)
	}
}

// A builder that ignores cancellation must not retain admission capacity.
func TestImageJobsCancellationReleasesImmediately(t *testing.T) {
	m, b := newJobs(t, 2)
	b.ignoreCancellation = true
	ctx, cancel := context.WithCancel(t.Context())
	first := acquire(m, ctx, recipe("a"))
	old := take(t, b.started)
	cancel()
	if got := take(t, first); !errors.Is(got.err, context.Canceled) {
		t.Fatal(got.err)
	}
	retry := acquire(m, t.Context(), recipe("a"))
	fresh := take(t, b.started)
	if fresh.JobID == old.JobID || fresh.PreparedRef == old.PreparedRef {
		t.Fatal("reused abandoned attempt")
	}
	r, err := m.server.Receipts.Read(old.JobID)
	if err != nil || !r.abandonedImage() || r.unresolved() || r.reserving() || r.Completion != nil || !r.Image.Residual || !r.terminal() {
		t.Fatal(r, err)
	}
	b.release <- struct{}{}
	b.release <- struct{}{}
	got := take(t, retry)
	if got.err != nil {
		t.Fatal(got.err)
	}
	got.image.Release()
}
func TestImageRecoveryAbandonsOnlyQualifiedPrivateAttempts(t *testing.T) {
	m, b := newJobs(t, 2)
	ctx, cancel := context.WithCancel(t.Context())
	pending := acquire(m, ctx, recipe("a"))
	p := take(t, b.started)
	// Snapshot the durable in-flight receipt, simulating controller loss before
	// cancellation could be recorded. No builder history service is consulted.
	r, err := m.server.Receipts.Read(p.JobID)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	take(t, pending)
	m.mu.Lock()
	oldJob := m.jobs[p.JobID]
	m.mu.Unlock()
	_ = oldJob
	m.server.mu.Lock()
	err = m.server.Receipts.Save(r)
	if err == nil {
		_, err = m.server.Receipts.Recover()
	}
	m.server.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := m.server.Receipts.Read(p.JobID)
	if err != nil || !recovered.abandonedImage() || recovered.Completion != nil {
		t.Fatal(recovered, err)
	}
	next, err := NewImageJobs(t.Context(), m.server, b, "same-vm", 2)
	if err != nil {
		t.Fatal(err)
	}
	retry := acquire(next, t.Context(), recipe("a"))
	take(t, b.started)
	b.release <- struct{}{}
	got := take(t, retry)
	if got.err != nil {
		t.Fatal(got.err)
	}
	got.image.Release()
}

func TestImageRecipeIdentityIncludesContextAndExcludesForcePolicy(t *testing.T) {
	a := recipe("a")
	a.Files = map[string][]byte{"b": []byte("b"), "a": []byte("a")}
	x, err := a.Identity()
	if err != nil {
		t.Fatal(err)
	}
	b := imagejob.Copy(a)
	b.Files = map[string][]byte{"a": []byte("a"), "b": []byte("b")}
	b.Force = true
	y, _ := b.Identity()
	if x != y {
		t.Fatal("map order/force changed safety identity")
	}
	b.Files["a"][0] = 'z'
	z, _ := b.Identity()
	if x == z {
		t.Fatal("context bytes absent from identity")
	}
	b = imagejob.Copy(a)
	b.BaseDigest = "sha256:" + strings.Repeat("c", 64)
	z, _ = b.Identity()
	if x == z {
		t.Fatal("base digest absent from identity")
	}
}

func TestAbandonedImageAccountingSurvivesReceiptEviction(t *testing.T) {
	m, b := newJobs(t, 2)
	ctx, cancel := context.WithCancel(t.Context())
	pending := acquire(m, ctx, recipe("a"))
	phase := take(t, b.started)
	m.mu.Lock()
	job := m.jobs[phase.JobID]
	m.mu.Unlock()
	cancel()
	take(t, pending)
	take(t, job.done)
	abandoned, err := m.server.Receipts.Read(phase.JobID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < receiptLimit+1; i++ {
		id := fmt.Sprintf("eviction-%020d", i)
		r, err := m.server.Receipts.Begin(Request{ID: id, Method: "test", Dash: -1}, Principal{}, "generation")
		if err != nil {
			t.Fatal(err)
		}
		// Eviction orders by Started, not insertion. Make this fixture newer
		// than the abandoned receipt even if the wall clock moves backwards.
		r.Started = abandoned.Started.Add(time.Duration(i+1) * time.Second)
		r.State = "complete"
		r.Finished = r.Started
		if err := m.server.Receipts.Save(r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.server.Receipts.Read(phase.JobID); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("orphan pinned requester history", err)
	}
	facts, err := m.server.Receipts.ImageOrphans()
	if err != nil || len(facts) != 1 || facts[0].Phase.JobID != phase.JobID {
		t.Fatal(facts, err)
	}
}

func TestForceAfterBuildStartsUsesNewPrivateAttemptWithoutSharedInputReservation(t *testing.T) {
	for _, firstForce := range []bool{false, true} {
		t.Run(fmt.Sprint(firstForce), func(t *testing.T) {
			m, b := newJobs(t, 3)
			first := recipe("same")
			first.Force = firstForce
			a := acquire(m, t.Context(), first)
			old := take(t, b.started)
			forced := first
			forced.Force = true
			next := acquire(m, t.Context(), forced)
			fresh := take(t, b.started)
			if old.JobID == fresh.JobID || old.Attempt == fresh.Attempt {
				t.Fatal("force joined started attempt")
			}
			b.release <- struct{}{}
			b.release <- struct{}{}
			one, two := take(t, a), take(t, next)
			if one.err != nil || two.err != nil {
				t.Fatal(one.err, two.err)
			}
			one.image.Release()
			two.image.Release()
		})
	}
}

func TestInterruptedBasePublicationDoesNotFenceWarmEffectsOrCleanup(t *testing.T) {
	m, b := newJobs(t, 2)
	base := Resource{Kind: ResourceImages, Name: "local/base:pending"}
	seedReceipt(t, m.server, "ended-base-publication-001", "interrupted", writes(base), func(r *Receipt) { r.ProofVersion = 2 })
	input := recipe("dependent")
	input.BaseReference = base.Name
	pending := acquire(m, t.Context(), input)
	take(t, b.started)
	b.release <- struct{}{}
	result := take(t, pending)
	if result.err != nil {
		t.Fatal(result.err)
	}
	result.image.Release()
	if err := m.server.CheckImageCleanup(""); err != nil {
		t.Fatal(err)
	}
}
