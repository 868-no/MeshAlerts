package source

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/868-no/MeshAlerts/internal/item"
)

// The files in testdata are real responses recorded on 2026-12-30 and
// trimmed. Where the tests say "edited", values were changed to cover a case
// that was not occurring at the time.

// recorded is the moment the fixtures were captured.
var recorded = time.Date(2026, 12, 30, 18, 30, 0, 0, time.UTC)

func at(t time.Time) func() time.Time { return func() time.Time { return t } }

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func oslo(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Oslo")
	if err != nil {
		t.Skip("no time zone data:", err)
	}
	return loc
}

func byID(items []item.Item) map[string]item.Item {
	m := map[string]item.Item{}
	for _, it := range items {
		m[it.SourceID] = it
	}
	return m
}

func TestPolitiloggen(t *testing.T) {
	p := &Politiloggen{District: "Trøndelag", Clock: at(recorded)}
	items, err := p.parse(read(t, "politiloggen.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Six messages in three threads.
	if len(items) != 3 {
		t.Fatalf("got %d items, want 3 (one per thread)", len(items))
	}
	m := byID(items)

	theft := m["26v1jk"]
	if theft.Severity != item.Info || theft.Area != "Trondheim, Lade" || theft.Title != "Tyveri" {
		t.Errorf("theft: %+v", theft)
	}
	if !strings.HasPrefix(theft.Text, "Patruljen klarte ikke") {
		t.Errorf("the thread should carry its latest message, got %q", theft.Text)
	}
	if !theft.Active || !theft.Momentary {
		t.Errorf("a thread updated 90 minutes ago should be current and momentary: %+v", theft)
	}

	fire := m["26g2qz"]
	if fire.Severity != item.Minor || fire.Area != "Nærøysund" {
		t.Errorf("fire: %+v", fire)
	}
	if fire.Active {
		t.Error("a thread last updated a day ago should no longer be current")
	}
}

func TestTensio(t *testing.T) {
	// Edited: recorded as ended outages; status and customer counts changed.
	items, err := (&Tensio{}).parse(read(t, "tensio.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("got %d items", len(items))
	}
	big, small := items[0], items[1]
	if big.Severity != item.Severe || !strings.Contains(big.Title, "1500 kunder") || big.Area == "" {
		t.Errorf("large outage: %+v", big)
	}
	if small.Severity != item.Info {
		t.Errorf("a 12-customer outage should be below the publishing threshold: %v", small.Severity)
	}
	if big.Ends.IsZero() || !strings.HasPrefix(big.SourceID, "TS-") {
		t.Errorf("large outage: %+v", big)
	}
	if empty, err := (&Tensio{}).parse([]byte("[]")); err != nil || len(empty) != 0 {
		t.Errorf("empty list: %v, %v", empty, err)
	}
}

func TestOutageSeverity(t *testing.T) {
	for n, want := range map[int]item.Severity{
		0: item.Info, 19: item.Info, 20: item.Minor, 199: item.Minor,
		200: item.Moderate, 999: item.Moderate, 1000: item.Severe,
	} {
		if got := outageSeverity(n); got != want {
			t.Errorf("outageSeverity(%d) = %v, want %v", n, got, want)
		}
	}
}

func TestNVEFlood(t *testing.T) {
	// Edited: all of Trøndelag was at green level; two entries were raised.
	n := &NVEWarning{Kind: "flood", County: "50", Location: oslo(t), Clock: at(recorded)}
	items, err := n.parse(read(t, "nve_flood.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items, want one covering the highest level", len(items))
	}
	it := items[0]
	if it.Severity != item.Severe || it.Area != "Melhus" || it.Title != "oransje nivå" || it.Category != "flood" {
		t.Errorf("unexpected item: %+v", it)
	}

	// Once the validity has passed, nothing is in force.
	n.Clock = at(recorded.Add(30 * 24 * time.Hour))
	if items, _ := n.parse(read(t, "nve_flood.json")); len(items) != 0 {
		t.Errorf("expired warnings reported: %+v", items)
	}
}

func TestAvalanche(t *testing.T) {
	a := &Avalanche{Regions: []string{"3022"}, Location: oslo(t), Clock: at(recorded)}
	items, err := a.parse("3022", read(t, "avalanche.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("danger level 2 is ordinary and should not be reported: %+v", items)
	}
	raised := strings.Replace(string(read(t, "avalanche.json")), `"DangerLevel": "2"`, `"DangerLevel": "4"`, 1)
	items, err = a.parse("3022", []byte(raised))
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v, err = %v", items, err)
	}
	if it := items[0]; it.Severity != item.Severe || it.Area != "Trollheimen" || it.Title != "faregrad 4" {
		t.Errorf("unexpected item: %+v", it)
	}
}

func TestWater(t *testing.T) {
	// One day after the planned-work notice, a week after the urgent one.
	w := &Water{Clock: at(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))}
	items, err := w.parse("trondheimvarsling", "Trondheim", read(t, "water.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("got %d items", len(items))
	}
	urgent, planned := items[0], items[1]
	if urgent.Severity != item.Minor || !strings.HasPrefix(urgent.Title, "Akutt avstenging") || urgent.Active {
		t.Errorf("urgent notice from a week ago: %+v", urgent)
	}
	if planned.Severity != item.Info || !planned.Active || planned.Area != "Trondheim" || !planned.Momentary {
		t.Errorf("planned notice from this morning: %+v", planned)
	}
	if strings.Contains(items[2].Title, "  ") {
		t.Errorf("double space kept in %q", items[2].Title)
	}
}

func TestEntur(t *testing.T) {
	e := &Entur{Dataset: "ATB", Clock: at(recorded)}
	items, err := e.parse(read(t, "sx.xml"))
	if err != nil {
		t.Fatal(err)
	}
	// Of four situations, only the unplanned severe one that is not a single
	// cancelled journey is kept.
	if len(items) != 1 {
		t.Fatalf("got %d items, want 1: %+v", len(items), items)
	}
	it := items[0]
	if it.Category != "transport" || it.Severity != item.Minor || it.Title == "" || it.Ends.IsZero() {
		t.Errorf("unexpected item: %+v", it)
	}
	if e.Name() != "entur-atb" {
		t.Errorf("name = %q", e.Name())
	}
	e.Clock = at(recorded.Add(60 * 24 * time.Hour))
	if items, _ := e.parse(read(t, "sx.xml")); len(items) != 0 {
		t.Errorf("situations past their validity reported: %+v", items)
	}
}

type fakeGetter map[string]string

func (f fakeGetter) Get(_ context.Context, url string) ([]byte, error) {
	body, ok := f[url]
	if !ok {
		return nil, errors.New("404 " + url)
	}
	return []byte(body), nil
}

func (f fakeGetter) GetIfChanged(ctx context.Context, url string) ([]byte, error) {
	return f.Get(ctx, url)
}

// The text of this page is what nodvarsel.no showed for the alert of
// 2026-12-10; the markup around it is simplified.
const alertPage = `<html><body><nav>Varsler 19:40 Ingen aktive varsler</nav><main>
<h1>Nødvarsel fra Trøndelag politidistrikt.</h1><p>Dato: 10.12.2026</p><p>Tid: 21:56</p>
<p>Det er kraftig brann i Trondheim Spektrum. Røyk fra stedet sprer seg per nå retning vest.</p>
<p>Innbyggere som kjenner røyklukt bes om å lukke vinduer &amp; skru av ventilasjon.</p>
<p>Søk informasjon og følg råd fra myndighetene</p><p>For English see emergencyalert.no</p>
</main></body></html>`

func TestNodvarsel(t *testing.T) {
	// The fixture is the feed of earlier alerts, which has the same format
	// as the feed of active ones (empty when recorded).
	const feed = "https://feed.example.invalid/"
	g := fakeGetter{
		feed: string(read(t, "nodvarsel.xml")),
		"https://www.nodvarsel.no/tidligere-varsler/nodvarsel-fra-trondelag-politidistrikt/": alertPage,
	}
	n := &Nodvarsel{Keywords: TrondelagPlaces, FeedURL: feed}
	items, err := n.Fetch(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items, want only the Trøndelag alert: %+v", len(items), items)
	}
	it := items[0]
	if it.Category != "emergency" || it.Severity != item.Extreme || !it.Active {
		t.Errorf("unexpected item: %+v", it)
	}
	want := "Det er kraftig brann i Trondheim Spektrum. Røyk fra stedet sprer seg per nå retning vest. " +
		"Innbyggere som kjenner røyklukt bes om å lukke vinduer & skru av ventilasjon."
	if it.Text != want {
		t.Errorf("text = %q\nwant   %q", it.Text, want)
	}

	// Without keywords every alert is passed on, headline only when the
	// page cannot be read.
	all, err := (&Nodvarsel{FeedURL: feed}).Fetch(context.Background(), g)
	if err != nil || len(all) != 3 {
		t.Fatalf("got %d items, err = %v", len(all), err)
	}
	if all[0].Title != "Brann på ferge" || all[0].Text != "" {
		t.Errorf("headline-only alert: %+v", all[0])
	}
}

func TestAlertTextRejectsUnexpectedPages(t *testing.T) {
	if got := alertText("<html><body>Siden finnes ikke</body></html>"); got != "" {
		t.Errorf("got %q", got)
	}
}
