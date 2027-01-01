package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/868-no/MeshAlerts/internal/item"
)

var t0 = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func outage(id string, sev item.Severity, active bool) item.Item {
	return item.Item{
		Source: "power", SourceID: id, Category: "power", Severity: sev,
		Area: "Rennebu", Title: "Strømbrudd", Text: "12 kunder", Active: active,
	}
}

func apply(t *testing.T, s *Store, snapshot bool, items ...item.Item) []Event {
	t.Helper()
	ev, err := s.Apply(context.Background(), "power", items, snapshot, t0)
	if err != nil {
		t.Fatal(err)
	}
	return ev
}

func kinds(ev []Event) []Kind {
	out := make([]Kind, len(ev))
	for i, e := range ev {
		out[i] = e.Kind
	}
	return out
}

func wantKinds(t *testing.T, ev []Event, want ...Kind) {
	t.Helper()
	got := kinds(ev)
	if len(got) != len(want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("events = %v, want %v", got, want)
		}
	}
}

func TestFirstRunSeedsSilently(t *testing.T) {
	s := open(t)
	wantKinds(t, apply(t, s, true, outage("a", item.Minor, true)))
	// The same data again is still nothing new.
	wantKinds(t, apply(t, s, true, outage("a", item.Minor, true)))
}

func TestSeedingAnEmptySourceStillCounts(t *testing.T) {
	s := open(t)
	wantKinds(t, apply(t, s, true))
	wantKinds(t, apply(t, s, true, outage("a", item.Minor, true)), New)
}

func TestNewChangedResolved(t *testing.T) {
	s := open(t)
	apply(t, s, true) // seed

	wantKinds(t, apply(t, s, true, outage("a", item.Minor, true)), New)

	ev := apply(t, s, true, outage("a", item.Severe, true))
	wantKinds(t, ev, Changed)
	if ev[0].PrevSeverity != item.Minor || ev[0].Item.Severity != item.Severe {
		t.Errorf("escalation not reported: %+v", ev[0])
	}

	ev = apply(t, s, true) // gone from the snapshot
	wantKinds(t, ev, Resolved)
	if ev[0].Item.Area != "Rennebu" {
		t.Errorf("resolved event lost the item: %+v", ev[0].Item)
	}
	wantKinds(t, apply(t, s, true)) // and it is only reported once
}

func TestMissingIsNotResolvedWithoutSnapshot(t *testing.T) {
	s := open(t)
	apply(t, s, false)
	wantKinds(t, apply(t, s, false, outage("a", item.Minor, true)), New)
	wantKinds(t, apply(t, s, false))
	wantKinds(t, apply(t, s, false, outage("a", item.Minor, false)), Resolved)
}

func TestInactiveItemsAreNotAnnounced(t *testing.T) {
	s := open(t)
	apply(t, s, false)
	wantKinds(t, apply(t, s, false, outage("a", item.Minor, false)))
	// Coming back to life is news.
	wantKinds(t, apply(t, s, false, outage("a", item.Minor, true)), New)
}

func TestMomentaryItemsEndSilently(t *testing.T) {
	s := open(t)
	apply(t, s, false)
	report := outage("a", item.Minor, true)
	report.Momentary = true
	wantKinds(t, apply(t, s, false, report), New)
	report.Active = false
	wantKinds(t, apply(t, s, false, report))
}

func TestDuplicateIDsInOneFetch(t *testing.T) {
	s := open(t)
	apply(t, s, true)
	wantKinds(t, apply(t, s, true, outage("a", item.Minor, true), outage("a", item.Minor, true)), New)
}

func TestRejectsItemFromAnotherSource(t *testing.T) {
	s := open(t)
	it := outage("a", item.Minor, true)
	it.Source = "water"
	if _, err := s.Apply(context.Background(), "power", []item.Item{it}, true, t0); err == nil {
		t.Fatal("expected an error")
	}
}

func TestStateSurvivesReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(ctx, "power", []item.Item{outage("a", item.Minor, true)}, true, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ev, err := s.Apply(ctx, "power", []item.Item{outage("a", item.Minor, true)}, true, t0)
	if err != nil || len(ev) != 0 {
		t.Fatalf("a restart re-announced known items: %v, %v", kinds(ev), err)
	}
}

func TestPublishRecord(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if _, ok, err := s.Published(ctx, "power", "a"); ok || err != nil {
		t.Fatalf("ok = %v, err = %v", ok, err)
	}
	if err := s.MarkPublished(ctx, "power", "a", item.Severe, "Feil på linje.", t0); err != nil {
		t.Fatal(err)
	}
	p, ok, err := s.Published(ctx, "power", "a")
	if err != nil || !ok || p.Severity != item.Severe || !p.PublishedAt.Equal(t0) || p.Text != "Feil på linje." {
		t.Fatalf("p = %+v, ok = %v, err = %v", p, ok, err)
	}
}

func TestMigratesPublishRecordsFromBeforeTheTextColumn(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `
		CREATE TABLE published (source TEXT NOT NULL, source_id TEXT NOT NULL, severity INTEGER NOT NULL,
			published_at INTEGER NOT NULL, PRIMARY KEY (source, source_id));
		INSERT INTO published VALUES ('police', 'known', 2, 1), ('police', 'pruned', 2, 1);
		CREATE TABLE items (source TEXT NOT NULL, source_id TEXT NOT NULL, hash TEXT NOT NULL, category TEXT NOT NULL,
			severity INTEGER NOT NULL, area TEXT NOT NULL, title TEXT NOT NULL, text TEXT NOT NULL, starts INTEGER NOT NULL,
			ends INTEGER NOT NULL, active INTEGER NOT NULL, first_seen INTEGER NOT NULL, last_seen INTEGER NOT NULL,
			PRIMARY KEY (source, source_id));
		INSERT INTO items VALUES ('police', 'known', 'h', 'police', 2, 'Røros', 'Ulykke', 'Fører er flydd inn.', 0, 0, 1, 0, 0)`)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	for range 2 { // the second open must find nothing left to do
		s, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		if p, ok, err := s.Published(ctx, "police", "known"); !ok || err != nil || p.Text != "Fører er flydd inn." {
			t.Errorf("known = %+v, %v, %v", p, ok, err)
		}
		if p, ok, err := s.Published(ctx, "police", "pruned"); !ok || err != nil || p.Text != "" {
			t.Errorf("pruned = %+v, %v, %v", p, ok, err)
		}
		_ = s.Close()
	}
}

func TestPrune(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	apply(t, s, true)
	apply(t, s, true, outage("ended", item.Minor, true), outage("ongoing", item.Minor, true))
	apply(t, s, true, outage("ongoing", item.Minor, true))
	for _, id := range []string{"ended", "ongoing"} {
		if err := s.MarkPublished(ctx, "power", id, item.Minor, "", t0); err != nil {
			t.Fatal(err)
		}
	}

	later := t0.Add(time.Hour)
	if err := s.Prune(ctx, later, later); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Published(ctx, "power", "ended"); ok {
		t.Error("publish record of an ended item was kept")
	}
	if _, ok, _ := s.Published(ctx, "power", "ongoing"); !ok {
		t.Error("publish record of an ongoing item was dropped; it would be announced twice")
	}
	if n, _ := s.ActiveCount(ctx, "power"); n != 1 {
		t.Errorf("active = %d, want 1", n)
	}
	// The ended item is gone, so the same id is new again.
	wantKinds(t, apply(t, s, true, outage("ongoing", item.Minor, true), outage("ended", item.Minor, true)), New)
}

func TestSourceBookkeeping(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if n, err := s.RecordFailure(ctx, "power"); n != 1 || err != nil {
		t.Fatalf("n = %d, err = %v", n, err)
	}
	if n, _ := s.RecordFailure(ctx, "power"); n != 2 {
		t.Fatalf("n = %d", n)
	}
	if err := s.RecordSuccess(ctx, "power", t0); err != nil {
		t.Fatal(err)
	}
	st, err := s.Source(ctx, "power")
	if err != nil || st.Failures != 0 || !st.LastSuccess.Equal(t0) {
		t.Fatalf("state = %+v, err = %v", st, err)
	}
	if last, _ := s.LastSuccess(ctx); !last.Equal(t0) {
		t.Errorf("last success = %v", last)
	}
}
