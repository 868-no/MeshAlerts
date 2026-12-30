// Package publish decides what goes on air, turns it into text that fits a
// Meshtastic message, and sends it through a rate-limited queue.
package publish

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/868-no/MeshAlerts/internal/item"
	"github.com/868-no/MeshAlerts/internal/store"
)

// Sender transmits one text message.
type Sender interface {
	Send(ctx context.Context, text string) error
}

// Records is the publish record kept in the store.
type Records interface {
	Published(ctx context.Context, source, id string) (store.Publication, bool, error)
	MarkPublished(ctx context.Context, source, id string, sev item.Severity, now time.Time) error
	ClearPublished(ctx context.Context, source, id string) error
}

// Rewriter optionally improves a template text, for example with a language
// model. It returns false when it has nothing better; the template is then
// used as it is.
type Rewriter interface {
	Rewrite(ctx context.Context, template string, events []store.Event, maxBytes int) (string, bool)
}

// Options are the publishing policy.
type Options struct {
	// MaxBytes is the largest message, in bytes of UTF-8.
	MaxBytes int
	// MinGap is the shortest time between two transmissions.
	MinGap time.Duration
	// DigestEvery is how often batched items are sent.
	DigestEvery time.Duration
	// ImmediateMin is the lowest severity sent at once.
	ImmediateMin item.Severity
	// DigestMin is the lowest severity mentioned at all.
	DigestMin item.Severity
	// ImmediateTTL and DigestTTL are how long a queued message stays worth sending.
	ImmediateTTL, DigestTTL time.Duration
	// MaxDigestMessages caps how many messages one digest may use.
	MaxDigestMessages int
	// MaxAlertParts caps how many messages an emergency alert may be split into.
	MaxAlertParts int
	// Location is the time zone used when writing times.
	Location *time.Location
}

// DefaultOptions returns the standard policy.
func DefaultOptions() Options {
	return Options{
		MaxBytes:          200,
		MinGap:            30 * time.Second,
		DigestEvery:       5 * time.Minute,
		ImmediateMin:      item.Severe,
		DigestMin:         item.Minor,
		ImmediateTTL:      30 * time.Minute,
		DigestTTL:         2 * time.Hour,
		MaxDigestMessages: 3,
		MaxAlertParts:     4,
		Location:          time.UTC,
	}
}

type route int

const (
	drop route = iota
	digest
	immediate
)

type cover struct {
	source, id string
	severity   item.Severity
	resolved   bool
}

type message struct {
	text    string
	urgent  bool
	expires time.Time
	covers  []cover
}

// Publisher turns events into transmissions.
type Publisher struct {
	Opts     Options
	Sender   Sender
	Records  Records
	Rewriter Rewriter // may be nil
	Log      *slog.Logger
	Now      func() time.Time

	pending  map[string]store.Event // waiting for the next digest, by item
	queue    []message
	lastSent time.Time
}

func key(it item.Item) string { return it.Source + "\x00" + it.SourceID }

// Run consumes events until the context is cancelled.
func (p *Publisher) Run(ctx context.Context, events <-chan store.Event) {
	digestTick := time.NewTicker(p.Opts.DigestEvery)
	defer digestTick.Stop()
	pump := time.NewTicker(time.Second)
	defer pump.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-events:
			p.Handle(ctx, e)
		case <-digestTick.C:
			p.FlushDigest(ctx)
		case <-pump.C:
			p.Pump(ctx)
		}
	}
}

// Handle routes one event: sent at once, kept for the digest, or dropped.
func (p *Publisher) Handle(ctx context.Context, e store.Event) {
	r := p.route(ctx, e)
	p.Log.Debug("routed", "route", int(r), "kind", string(e.Kind), "source", e.Item.Source, "id", e.Item.SourceID)
	switch r {
	case drop:
	case digest:
		if p.pending == nil {
			p.pending = map[string]store.Event{}
		}
		p.pending[key(e.Item)] = e
	case immediate:
		delete(p.pending, key(e.Item))
		p.enqueueImmediate(e)
	}
}

func (p *Publisher) route(ctx context.Context, e store.Event) route {
	it := e.Item
	pub, published, err := p.Records.Published(ctx, it.Source, it.SourceID)
	if err != nil {
		p.Log.Warn("publish record", "error", err)
	}
	if e.Kind == store.Resolved {
		if _, waiting := p.pending[key(it)]; waiting && !published {
			// It began and ended between two digests; say nothing.
			delete(p.pending, key(it))
			return drop
		}
		if !published {
			return drop // never announced, so its end is not news
		}
		return digest
	}
	if it.Severity < p.Opts.DigestMin {
		return drop
	}
	if published && it.Severity <= pub.Severity {
		return drop // already told at this level
	}
	if it.Category == CategoryEmergency || it.Severity >= p.Opts.ImmediateMin {
		return immediate
	}
	return digest
}

func (p *Publisher) enqueueImmediate(e store.Event) {
	c := []cover{{e.Item.Source, e.Item.SourceID, e.Item.Severity, false}}
	expires := p.Now().Add(p.Opts.ImmediateTTL)

	if e.Item.Category == CategoryEmergency {
		// Official alerts are never reworded, only split.
		text := joinNonEmpty(": ", label(e.Item.Category), joinNonEmpty(". ", e.Item.Title, e.Item.Text))
		parts := Split(text, p.Opts.MaxBytes, p.Opts.MaxAlertParts)
		for i, part := range parts {
			m := message{text: part, urgent: true, expires: expires}
			if i == len(parts)-1 {
				m.covers = c // recorded once the whole alert is out
			}
			p.push(m)
		}
		return
	}
	// Urgent messages go out as the template; they do not wait for a rewriter.
	p.push(message{
		text:    Truncate(Full(e, p.Opts.Location), p.Opts.MaxBytes),
		urgent:  true,
		expires: expires,
		covers:  c,
	})
}

// FlushDigest turns everything waiting into digest messages.
func (p *Publisher) FlushDigest(ctx context.Context) {
	if len(p.pending) == 0 {
		return
	}
	events := make([]store.Event, 0, len(p.pending))
	for _, e := range p.pending {
		events = append(events, e)
	}
	p.pending = nil
	slices.SortFunc(events, bySeverity)

	lines := make([]string, len(events))
	for i, e := range events {
		lines[i] = Headline(e)
	}
	texts, left := packLines(lines, p.Opts.MaxBytes, p.Opts.MaxDigestMessages)
	if left > 0 {
		p.Log.Info("digest full; least severe items left out", "left_out", left)
	}
	events = events[:len(events)-left]

	// A single-message digest can be reworded as a whole.
	if p.Rewriter != nil && len(texts) == 1 {
		if better, ok := p.Rewriter.Rewrite(ctx, texts[0], events, p.Opts.MaxBytes); ok {
			texts[0] = better
		}
	}

	covers := make([]cover, len(events))
	for i, e := range events {
		covers[i] = cover{e.Item.Source, e.Item.SourceID, e.Item.Severity, e.Kind == store.Resolved}
	}
	expires := p.Now().Add(p.Opts.DigestTTL)
	for i, t := range texts {
		m := message{text: t, expires: expires}
		if i == len(texts)-1 {
			m.covers = covers
		}
		p.push(m)
	}
}

// push adds a message to the queue, urgent ones ahead of the rest.
func (p *Publisher) push(m message) {
	if !m.urgent {
		p.queue = append(p.queue, m)
		return
	}
	i := 0
	for i < len(p.queue) && p.queue[i].urgent {
		i++
	}
	p.queue = slices.Insert(p.queue, i, m)
}

// Pump sends the next queued message if the minimum gap has passed. It
// returns whether something was transmitted.
func (p *Publisher) Pump(ctx context.Context) bool {
	now := p.Now()
	// Stale messages are dropped rather than sent late.
	p.queue = slices.DeleteFunc(p.queue, func(m message) bool {
		if now.After(m.expires) {
			p.Log.Warn("dropped a message that went stale in the queue", "text", m.text)
			return true
		}
		return false
	})
	if len(p.queue) == 0 || now.Sub(p.lastSent) < p.Opts.MinGap {
		return false
	}
	m := p.queue[0]
	if err := p.Sender.Send(ctx, m.text); err != nil {
		// Keep it queued; the gap also spaces out the retries.
		p.lastSent = now
		p.Log.Warn("send failed; will retry", "error", err)
		return false
	}
	p.queue = p.queue[1:]
	p.lastSent = now
	p.Log.Info("sent", "bytes", len(m.text), "urgent", m.urgent, "text", m.text)
	for _, c := range m.covers {
		var err error
		if c.resolved {
			err = p.Records.ClearPublished(ctx, c.source, c.id)
		} else {
			err = p.Records.MarkPublished(ctx, c.source, c.id, c.severity, now)
		}
		if err != nil {
			p.Log.Warn("publish record", "error", err)
		}
	}
	return true
}

// Queued reports how many messages are waiting to be sent.
func (p *Publisher) Queued() int { return len(p.queue) }

// LogSender writes messages to the log instead of transmitting. It is the
// sender used in dry-run mode.
type LogSender struct{ Log *slog.Logger }

// Send implements Sender.
func (s LogSender) Send(_ context.Context, text string) error {
	s.Log.Info("dry run: would send", "bytes", len(text), "text", text)
	return nil
}
