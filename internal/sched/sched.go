// Package sched decides when each source is fetched and feeds the results
// into the store.
package sched

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/868-no/MeshAlerts/internal/fetch"
	"github.com/868-no/MeshAlerts/internal/source"
	"github.com/868-no/MeshAlerts/internal/store"
)

const (
	maxDelay     = time.Hour
	minActive    = time.Minute
	fetchTimeout = 2 * time.Minute
	maxStagger   = 10 * time.Second
)

// Client is the HTTP client the scheduler hands to sources.
type Client interface {
	source.Getter
	Forget(ctx context.Context, url string) error
}

// Scheduler runs every source on its own adaptive interval.
type Scheduler struct {
	Store  *store.Store
	Client Client
	// Events receives every change; the scheduler blocks until it is taken.
	Events chan<- store.Event
	Log    *slog.Logger
	// Now is replaceable in tests.
	Now func() time.Time
}

// Run fetches all sources until the context is cancelled.
func (s *Scheduler) Run(ctx context.Context, sources []source.Source) {
	var wg sync.WaitGroup
	for _, src := range sources {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.loop(ctx, src)
		}()
	}
	wg.Wait()
}

func (s *Scheduler) loop(ctx context.Context, src source.Source) {
	// Stagger start-up so sources are not all hit on the same second.
	delay := time.Duration(rand.Int64N(int64(maxStagger))) //nolint:gosec // jitter, not security
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = s.RunOnce(ctx, src)
	}
}

// RunOnce performs one fetch cycle for a source and returns the delay until
// the next one.
func (s *Scheduler) RunOnce(ctx context.Context, src source.Source) time.Duration {
	log := s.Log.With("source", src.Name())
	n, err := s.cycle(ctx, src)

	failures := 0
	switch {
	case err == nil:
		log.Info("fetched", "events", n)
	case errors.Is(err, fetch.ErrNotModified):
		log.Debug("unchanged")
	case ctx.Err() != nil:
		return 0
	default:
		failures, _ = s.Store.RecordFailure(ctx, src.Name())
		log.Warn("fetch failed", "error", err, "failures", failures)
	}
	if failures == 0 {
		if err := s.Store.RecordSuccess(ctx, src.Name(), s.Now()); err != nil {
			log.Warn("record success", "error", err)
		}
	}
	active, _ := s.Store.ActiveCount(ctx, src.Name())
	return NextDelay(src.Interval(), failures, active > 0, rand.Float64()) //nolint:gosec // jitter, not security
}

func (s *Scheduler) cycle(ctx context.Context, src source.Source) (int, error) {
	fctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	rec := &recorder{Client: s.Client}
	items, err := src.Fetch(fctx, rec)
	if err != nil {
		return 0, err
	}
	events, err := s.Store.Apply(ctx, src.Name(), items, src.Snapshot(), s.Now())
	if err != nil {
		// The response was fetched but not stored. Forget it, so the next
		// cycle does not skip it as unchanged.
		for _, u := range rec.urls {
			_ = s.Client.Forget(ctx, u)
		}
		return 0, err
	}
	for _, e := range events {
		select {
		case s.Events <- e:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	return len(events), nil
}

// NextDelay computes the wait before the next fetch.
//
// Failures back off exponentially up to an hour. While a source has active
// items it is polled twice as often, though not more often than once a
// minute unless its base interval is already shorter. jitter is a random
// number in [0, 1) that spreads the result by ±10 %.
func NextDelay(base time.Duration, failures int, active bool, jitter float64) time.Duration {
	d := base
	switch {
	case failures > 0:
		for i := 0; i < failures && d < maxDelay; i++ {
			d *= 2
		}
		d = min(d, maxDelay)
	case active:
		d = min(base, max(base/2, minActive))
	}
	return time.Duration(float64(d) * (0.9 + 0.2*jitter))
}

// recorder notes which URLs were fetched conditionally during one cycle.
type recorder struct {
	Client
	urls []string
}

func (r *recorder) GetIfChanged(ctx context.Context, url string) ([]byte, error) {
	r.urls = append(r.urls, url)
	return r.Client.GetIfChanged(ctx, url)
}
