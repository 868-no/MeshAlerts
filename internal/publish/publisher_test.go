package publish

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/868-no/MeshAlerts/internal/item"
	"github.com/868-no/MeshAlerts/internal/store"
)

type fakeSender struct {
	sent []string
	fail bool
}

func (f *fakeSender) Send(_ context.Context, text string) error {
	if f.fail {
		return errors.New("not connected")
	}
	f.sent = append(f.sent, text)
	return nil
}

type memRecords map[string]store.Publication

func (m memRecords) Published(_ context.Context, source, id string) (store.Publication, bool, error) {
	p, ok := m[source+"/"+id]
	return p, ok, nil
}

func (m memRecords) MarkPublished(_ context.Context, source, id string, sev item.Severity, text string, now time.Time) error {
	m[source+"/"+id] = store.Publication{Severity: sev, PublishedAt: now, Text: text}
	return nil
}

func (m memRecords) ClearPublished(_ context.Context, source, id string) error {
	delete(m, source+"/"+id)
	return nil
}

type harness struct {
	*Publisher
	sender  *fakeSender
	records memRecords
	clock   time.Time
}

func newHarness() *harness {
	h := &harness{
		sender:  &fakeSender{},
		records: memRecords{},
		clock:   time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC),
	}
	h.Publisher = &Publisher{
		Opts:    DefaultOptions(),
		Sender:  h.sender,
		Records: h.records,
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:     func() time.Time { return h.clock },
	}
	return h
}

// drain sends everything queued, advancing the clock by the minimum gap.
func (h *harness) drain() {
	for range 50 {
		h.Pump(context.Background())
		if h.Queued() == 0 {
			return
		}
		h.clock = h.clock.Add(h.Opts.MinGap)
	}
}

func ev(kind store.Kind, id, category string, sev item.Severity) store.Event {
	return store.Event{Kind: kind, PrevSeverity: sev, Item: item.Item{
		Source: "src", SourceID: id, Category: category, Severity: sev,
		Area: "Trondheim", Title: "Hendelse " + id, Text: "Detaljer.", Active: kind != store.Resolved,
	}}
}

var ctx = context.Background()

func TestSevereGoesOutAtOnce(t *testing.T) {
	h := newHarness()
	h.Handle(ctx, ev(store.New, "a", "weather", item.Severe))
	h.drain()
	if len(h.sender.sent) != 1 || h.sender.sent[0] != "Vær: Hendelse a – Trondheim. Detaljer." {
		t.Fatalf("sent = %q", h.sender.sent)
	}
	if _, ok := h.records["src/a"]; !ok {
		t.Error("the item was not recorded as published")
	}
}

func TestMinorWaitsForDigest(t *testing.T) {
	h := newHarness()
	h.Handle(ctx, ev(store.New, "a", "power", item.Minor))
	h.Handle(ctx, ev(store.New, "b", "water", item.Moderate))
	h.drain()
	if len(h.sender.sent) != 0 {
		t.Fatalf("sent before the digest: %q", h.sender.sent)
	}
	h.FlushDigest(ctx)
	h.drain()
	want := "Vann: Hendelse b – Trondheim\nStrøm: Hendelse a – Trondheim"
	if len(h.sender.sent) != 1 || h.sender.sent[0] != want {
		t.Fatalf("sent = %q, want the more severe item first", h.sender.sent)
	}
	h.FlushDigest(ctx)
	h.drain()
	if len(h.sender.sent) != 1 {
		t.Error("an empty digest was sent")
	}
}

func TestInfoIsDropped(t *testing.T) {
	h := newHarness()
	h.Handle(ctx, ev(store.New, "a", "police", item.Info))
	h.FlushDigest(ctx)
	h.drain()
	if len(h.sender.sent) != 0 {
		t.Fatalf("sent = %q", h.sender.sent)
	}
}

func TestNotRepeatedAtSameLevelButEscalationIs(t *testing.T) {
	h := newHarness()
	h.Handle(ctx, ev(store.New, "a", "weather", item.Moderate))
	h.FlushDigest(ctx)
	h.drain()

	h.Handle(ctx, ev(store.Changed, "a", "weather", item.Moderate)) // reworded only
	h.FlushDigest(ctx)
	h.drain()
	if len(h.sender.sent) != 1 {
		t.Fatalf("a text-only change was re-announced: %q", h.sender.sent)
	}

	h.Handle(ctx, ev(store.Changed, "a", "weather", item.Severe))
	h.drain()
	if len(h.sender.sent) != 2 {
		t.Fatalf("an escalation was not announced: %q", h.sender.sent)
	}
}

func TestResolvedOnlyForWhatWasAnnounced(t *testing.T) {
	h := newHarness()
	h.Handle(ctx, ev(store.Resolved, "never", "power", item.Severe))
	h.FlushDigest(ctx)
	h.drain()
	if len(h.sender.sent) != 0 {
		t.Fatalf("announced the end of something never announced: %q", h.sender.sent)
	}

	h.Handle(ctx, ev(store.New, "a", "power", item.Severe))
	h.drain()
	h.Handle(ctx, ev(store.Resolved, "a", "power", item.Severe))
	h.FlushDigest(ctx)
	h.drain()
	if len(h.sender.sent) != 2 || h.sender.sent[1] != "Over: Strøm: Hendelse a – Trondheim" {
		t.Fatalf("sent = %q", h.sender.sent)
	}
	if _, ok := h.records["src/a"]; ok {
		t.Error("the publish record was kept after the end; a recurrence would be silent")
	}
}

func TestStartedAndEndedBetweenDigests(t *testing.T) {
	h := newHarness()
	h.Handle(ctx, ev(store.New, "a", "power", item.Minor))
	h.Handle(ctx, ev(store.Resolved, "a", "power", item.Minor))
	h.FlushDigest(ctx)
	h.drain()
	if len(h.sender.sent) != 0 {
		t.Fatalf("sent = %q", h.sender.sent)
	}
}

func TestMinimumGapAndPriority(t *testing.T) {
	h := newHarness()
	h.Handle(ctx, ev(store.New, "d", "power", item.Minor))
	h.FlushDigest(ctx)
	h.Handle(ctx, ev(store.New, "u1", "weather", item.Severe))
	h.Handle(ctx, ev(store.New, "u2", "weather", item.Extreme))

	if !h.Pump(ctx) {
		t.Fatal("nothing sent")
	}
	if h.Pump(ctx) {
		t.Fatal("a second message went out inside the minimum gap")
	}
	h.clock = h.clock.Add(h.Opts.MinGap - time.Second)
	if h.Pump(ctx) {
		t.Fatal("a second message went out just before the gap ended")
	}
	h.drain()
	if len(h.sender.sent) != 3 {
		t.Fatalf("sent %d messages, want 3", len(h.sender.sent))
	}
	if !strings.Contains(h.sender.sent[0], "u1") || !strings.Contains(h.sender.sent[1], "u2") ||
		!strings.Contains(h.sender.sent[2], "Strøm") {
		t.Errorf("urgent messages did not jump the queue in order: %q", h.sender.sent)
	}
}

func TestFailedSendIsRetriedThenExpires(t *testing.T) {
	h := newHarness()
	h.sender.fail = true
	h.Handle(ctx, ev(store.New, "a", "weather", item.Severe))
	h.Pump(ctx)
	if h.Queued() != 1 {
		t.Fatal("a failed message was not kept")
	}
	if _, ok := h.records["src/a"]; ok {
		t.Fatal("recorded as published although the send failed")
	}

	h.sender.fail = false
	h.clock = h.clock.Add(h.Opts.MinGap)
	h.Pump(ctx)
	if len(h.sender.sent) != 1 {
		t.Fatal("the message was not retried")
	}

	// A message that waits too long is dropped, not sent late.
	h.sender.fail = true
	h.Handle(ctx, ev(store.New, "b", "weather", item.Severe))
	h.Pump(ctx)
	h.sender.fail = false
	h.clock = h.clock.Add(h.Opts.ImmediateTTL + time.Minute)
	h.Pump(ctx)
	if len(h.sender.sent) != 1 || h.Queued() != 0 {
		t.Fatalf("a stale message was sent or kept: sent = %q, queued = %d", h.sender.sent, h.Queued())
	}
}

func TestEmergencyAlertIsVerbatimAndSplit(t *testing.T) {
	h := newHarness()
	e := ev(store.New, "n", CategoryEmergency, item.Extreme)
	e.Item.Title = ""
	e.Item.Area = ""
	e.Item.Text = strings.Repeat("Hold deg innendørs og lukk vinduer og dører. ", 9)
	h.Handle(ctx, e)
	if _, ok := h.records["src/n"]; ok {
		t.Fatal("recorded before anything was sent")
	}
	h.drain()
	if len(h.sender.sent) < 2 {
		t.Fatalf("a long alert was not split: %d message(s)", len(h.sender.sent))
	}
	var joined []string
	for i, m := range h.sender.sent {
		if len(m) > h.Opts.MaxBytes {
			t.Errorf("part %d is %d bytes", i+1, len(m))
		}
		_, rest, _ := strings.Cut(m, ") ")
		joined = append(joined, rest)
	}
	if got, want := strings.Join(joined, " "), "NØDVARSEL: "+strings.TrimSpace(e.Item.Text); got != want {
		t.Errorf("the alert text was altered:\n got %q\nwant %q", got, want)
	}
	if _, ok := h.records["src/n"]; !ok {
		t.Error("not recorded as published after the last part")
	}
}

func TestDigestIsCapped(t *testing.T) {
	h := newHarness()
	h.Opts.MaxBytes = 60
	h.Opts.MaxDigestMessages = 2
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		h.Handle(ctx, ev(store.New, id, "power", item.Minor))
	}
	h.Handle(ctx, ev(store.New, "top", "water", item.Moderate))
	h.FlushDigest(ctx)
	h.drain()
	if len(h.sender.sent) != 2 {
		t.Fatalf("sent %d digest messages, want 2", len(h.sender.sent))
	}
	if !strings.HasPrefix(h.sender.sent[0], "Vann: Hendelse top") {
		t.Errorf("the most severe item is not first: %q", h.sender.sent[0])
	}
	if len(h.records) >= 7 {
		t.Error("items left out of the digest were recorded as published")
	}
}

type fixedRewriter struct{ text string }

func (f fixedRewriter) Rewrite(context.Context, string, []store.Event, int) (string, bool) {
	return f.text, f.text != ""
}

func TestRewriterOnlyShortensWhatIsTooLong(t *testing.T) {
	long := strings.Repeat("Mange detaljer om hendelsen. ", 10)

	// A lone digest item that is too long is offered to the rewriter.
	h := newHarness()
	h.Rewriter = fixedRewriter{"forkortet"}
	e := ev(store.New, "d", "power", item.Minor)
	e.Item.Text = long
	h.Handle(ctx, e)
	h.FlushDigest(ctx)
	h.drain()
	if len(h.sender.sent) != 1 || h.sender.sent[0] != "forkortet" {
		t.Fatalf("sent = %q", h.sender.sent)
	}

	// If the rewriter declines, the text is cut off at the limit.
	h = newHarness()
	h.Rewriter = fixedRewriter{""}
	h.Handle(ctx, e)
	h.FlushDigest(ctx)
	h.drain()
	if len(h.sender.sent) != 1 || !strings.HasPrefix(h.sender.sent[0], "Strøm: Hendelse d – Trondheim. Mange detaljer") ||
		!strings.HasSuffix(h.sender.sent[0], "…") || len(h.sender.sent[0]) > h.Opts.MaxBytes {
		t.Fatalf("the cut-off text was not used when the rewriter declined: %q", h.sender.sent)
	}

	// Text that fits, urgent messages and digests of several items are
	// never handed to it.
	h = newHarness()
	h.Rewriter = fixedRewriter{"forkortet"}
	h.Handle(ctx, ev(store.New, "d", "power", item.Minor))
	h.FlushDigest(ctx)
	urgent := ev(store.New, "u", "weather", item.Severe)
	urgent.Item.Text = long
	h.Handle(ctx, urgent)
	h.drain()
	other := ev(store.New, "x", "power", item.Minor)
	other.Item.Text = long
	h.Handle(ctx, other)
	h.Handle(ctx, ev(store.New, "w", "water", item.Minor))
	h.FlushDigest(ctx)
	h.drain()
	for _, m := range h.sender.sent {
		if m == "forkortet" {
			t.Fatalf("the rewriter was used where it should not be: %q", h.sender.sent)
		}
	}
	if len(h.sender.sent) != 3 {
		t.Fatalf("sent = %q", h.sender.sent)
	}
}

func TestFollowUpGoesOutOnceAsAnUpdate(t *testing.T) {
	h := newHarness()
	first := ev(store.New, "t", "police", item.Moderate)
	first.Item.Title, first.Item.Area, first.Item.Text = "Ulykke", "Røros", "Melding om en ulykke med snøscooter på Glåmos."
	h.Handle(ctx, first)
	h.FlushDigest(ctx)
	h.drain()

	// The same text again, with only other fields changed, is not news.
	same := first
	same.Kind, same.Item.Severity, same.Item.Title = store.Changed, item.Minor, "Ulykke, oppdatert"
	same.Item.Text = "Melding om en  ulykke med snøscooter på Glåmos. "
	h.Handle(ctx, same)
	h.FlushDigest(ctx)
	h.drain()
	if len(h.sender.sent) != 1 {
		t.Fatalf("the same text was sent again: %q", h.sender.sent)
	}

	// A follow-up is, even after the item has fallen below the digest level.
	next := first
	next.Kind, next.Item.Severity, next.Item.Text = store.Changed, item.Info, "Fører er flydd inn til SOH av NLA."
	h.Handle(ctx, next)
	h.FlushDigest(ctx)
	h.drain()
	if len(h.sender.sent) != 2 || h.sender.sent[1] != "Oppdatering: Politi: Ulykke – Røros. Fører er flydd inn til SOH av NLA." {
		t.Fatalf("sent = %q", h.sender.sent)
	}
	h.Handle(ctx, next)
	h.FlushDigest(ctx)
	h.drain()
	if len(h.sender.sent) != 2 {
		t.Fatalf("the follow-up was sent twice: %q", h.sender.sent)
	}

	// Among other items, the update still carries its text; a headline
	// alone would repeat what was already said.
	third := next
	third.Item.Text = "Politiet er på stedet og tar avhør av vitner."
	h.Handle(ctx, third)
	h.Handle(ctx, ev(store.New, "p", "power", item.Minor))
	h.FlushDigest(ctx)
	h.drain()
	want := "Strøm: Hendelse p – Trondheim\nOppdatering: Politi: Ulykke – Røros. Politiet er på stedet og tar avhør av vitner."
	if len(h.sender.sent) != 3 || h.sender.sent[2] != want {
		t.Fatalf("sent = %q, want %q", h.sender.sent, want)
	}
}

func TestSevereFollowUpGoesOutAtOnce(t *testing.T) {
	h := newHarness()
	h.Handle(ctx, ev(store.New, "w", "weather", item.Severe))
	h.drain()
	next := ev(store.Changed, "w", "weather", item.Severe)
	next.Item.Text = "Gjelder nå også Fosen."
	h.Handle(ctx, next)
	h.drain()
	if len(h.sender.sent) != 2 || h.sender.sent[1] != "Oppdatering: Vær: Hendelse w – Trondheim. Gjelder nå også Fosen." {
		t.Fatalf("sent = %q", h.sender.sent)
	}
}

func TestLoneDigestItemCarriesItsText(t *testing.T) {
	h := newHarness()
	e := ev(store.New, "a", "police", item.Moderate)
	e.Item.Title, e.Item.Area = "Ulykke", "Røros"
	e.Item.Text = "Kl. 1404: Melding om en ulykke med snøscooter på Glåmos. Skal være en mann i 30 åra som har kjørt. " +
		"Uvisst hva som har skjedd og uvisst skadegrad. Helse har kommet frem. Det vil ta tid før politiet kommer til åstedet."
	h.Handle(ctx, e)
	h.FlushDigest(ctx)
	h.drain()
	if len(h.sender.sent) != 1 {
		t.Fatalf("sent = %q", h.sender.sent)
	}
	got := h.sender.sent[0]
	if !strings.HasPrefix(got, "Politi: Ulykke – Røros. Kl. 1404: Melding om en ulykke med snøscooter på Glåmos.") {
		t.Errorf("the source text is missing: %q", got)
	}
	if len(got) > h.Opts.MaxBytes || !strings.HasSuffix(got, "…") {
		t.Errorf("not shortened to the limit: %q (%d bytes)", got, len(got))
	}
	if cut := strings.TrimSuffix(got, "…"); !strings.HasPrefix(e.Item.Text[strings.Index(e.Item.Text, "Kl."):]+" ", cut[len("Politi: Ulykke – Røros. "):]+" ") {
		t.Errorf("cut in the middle of a word: %q", got)
	}
}

func TestTruncateWords(t *testing.T) {
	s := "Blåbærsyltetøy på Røros, følg råd fra Sør-Trøndelag."
	for n := 0; n <= len(s)+1; n++ {
		got := TruncateWords(s, n)
		if len(got) > n || !utf8.ValidString(got) {
			t.Fatalf("TruncateWords(%d) = %q (%d bytes)", n, got, len(got))
		}
	}
	if got, want := TruncateWords(s, 40), "Blåbærsyltetøy på Røros, følg…"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := TruncateWords(s, len(s)); got != s {
		t.Errorf("text that fits was changed: %q", got)
	}
}

func TestTruncate(t *testing.T) {
	if got := Truncate("kort", 10); got != "kort" {
		t.Errorf("got %q", got)
	}
	// Every byte length must yield valid UTF-8 within the limit.
	s := "Blåbærsyltetøy på Røros, følg råd fra Sør-Trøndelag."
	for n := 0; n <= len(s)+1; n++ {
		got := Truncate(s, n)
		if len(got) > n || !utf8.ValidString(got) {
			t.Fatalf("Truncate(%d) = %q (%d bytes)", n, got, len(got))
		}
	}
	if got := Truncate(s, 20); !strings.HasSuffix(got, "…") {
		t.Errorf("no ellipsis: %q", got)
	}
}

func TestFullIncludesEndTime(t *testing.T) {
	oslo, err := time.LoadLocation("Europe/Oslo")
	if err != nil {
		t.Skip("no time zone data:", err)
	}
	e := ev(store.New, "a", "power", item.Severe)
	e.Item.Ends = time.Date(2026, 12, 30, 13, 0, 0, 0, time.UTC)
	if got, want := Full(e, oslo), "Strøm: Hendelse a – Trondheim (til 30.12 14:00). Detaljer."; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
