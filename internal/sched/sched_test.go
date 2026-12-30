package sched

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/868-no/MeshAlerts/internal/fetch"
	"github.com/868-no/MeshAlerts/internal/source"
	"github.com/868-no/MeshAlerts/internal/store"
)

func TestNextDelay(t *testing.T) {
	const mid = 0.5 // jitter that leaves the delay unchanged
	cases := []struct {
		name     string
		base     time.Duration
		failures int
		active   bool
		want     time.Duration
	}{
		{"quiet", 10 * time.Minute, 0, false, 10 * time.Minute},
		{"active halves", 10 * time.Minute, 0, true, 5 * time.Minute},
		{"active floor", 90 * time.Second, 0, true, time.Minute},
		{"active never slower than base", 30 * time.Second, 0, true, 30 * time.Second},
		{"one failure", 5 * time.Minute, 1, false, 10 * time.Minute},
		{"three failures", 5 * time.Minute, 3, true, 40 * time.Minute},
		{"capped", 5 * time.Minute, 20, false, time.Hour},
	}
	for _, c := range cases {
		if got := NextDelay(c.base, c.failures, c.active, mid); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	if lo, hi := NextDelay(time.Hour, 0, false, 0), NextDelay(time.Hour, 0, false, 0.999); lo >= hi ||
		lo < 54*time.Minute || hi > 66*time.Minute {
		t.Errorf("jitter out of range: %v .. %v", lo, hi)
	}
}

const (
	noWarnings = `{"features":[]}`
	yellow     = `{"features":[{"properties":{"area":"Trøndelag","county":["50"],"event":"wind",
		"eventAwarenessName":"Vind","geographicDomain":"land","riskMatrixColor":"Yellow","status":"Actual",
		"description":"Kraftig vind."}}]}`
	orange = `{"features":[{"properties":{"area":"Trøndelag","county":["50"],"event":"wind",
		"eventAwarenessName":"Vind","geographicDomain":"land","riskMatrixColor":"Orange","status":"Actual",
		"description":"Svært kraftig vind."}}]}`
)

// TestPipeline runs the real fetcher, source and store against a fake MET
// server and checks the events that come out.
func TestPipeline(t *testing.T) {
	ctx := context.Background()
	var body atomic.Value
	var status atomic.Int32
	var userAgent atomic.Value
	status.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userAgent.Store(r.UserAgent())
		w.WriteHeader(int(status.Load()))
		_, _ = io.WriteString(w, body.Load().(string))
	}))
	defer srv.Close()

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	events := make(chan store.Event, 10)
	s := &Scheduler{
		Store:  st,
		Client: fetch.New("MeshAlerts/test (test@example.invalid)", st),
		Events: events,
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:    time.Now,
	}
	src := &source.MetAlerts{County: "50", BaseURL: srv.URL}

	step := func(name, response string, want ...store.Kind) {
		t.Helper()
		body.Store(response)
		s.RunOnce(ctx, src)
		var got []store.Kind
		for len(events) > 0 {
			got = append(got, (<-events).Kind)
		}
		if len(got) != len(want) {
			t.Fatalf("%s: events = %v, want %v", name, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s: events = %v, want %v", name, got, want)
			}
		}
	}

	step("first run with a warning already in force", yellow)
	if ua, _ := userAgent.Load().(string); ua != "MeshAlerts/test (test@example.invalid)" {
		t.Errorf("User-Agent = %q", ua)
	}
	step("unchanged", yellow)
	step("escalated", orange, store.Changed)
	step("over", noWarnings, store.Resolved)
	step("new warning", yellow, store.New)

	// A failing source is counted and produces nothing.
	status.Store(http.StatusInternalServerError)
	step("server error", orange)
	if state, _ := st.Source(ctx, src.Name()); state.Failures != 1 {
		t.Errorf("failures = %d, want 1", state.Failures)
	}
	status.Store(http.StatusOK)
	step("recovered", orange, store.Changed)
	if state, _ := st.Source(ctx, src.Name()); state.Failures != 0 {
		t.Errorf("failures = %d after recovery", state.Failures)
	}
}
