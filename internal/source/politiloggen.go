package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"time"

	"github.com/868-no/MeshAlerts/internal/item"
)

// Politiloggen reads the police log. See sources/politiloggen.md.
type Politiloggen struct {
	// District is the police district name as the API spells it, e.g. "Trøndelag".
	District string
	// BaseURL overrides the API address in tests.
	BaseURL string
	// Clock is replaceable in tests.
	Clock func() time.Time
}

// policeFresh is how long after its latest message an incident counts as current.
const policeFresh = 3 * time.Hour

// Name implements Source.
func (*Politiloggen) Name() string { return "politiloggen" }

// Interval implements Source.
func (*Politiloggen) Interval() time.Duration { return 2 * time.Minute }

// Snapshot implements Source: the API returns the latest messages, not
// everything ongoing, so a missing incident has not necessarily ended.
func (*Politiloggen) Snapshot() bool { return false }

type policeDoc struct {
	Messages []struct {
		ThreadID     string    `json:"threadId"`
		Category     string    `json:"category"`
		Municipality string    `json:"municipality"`
		Area         string    `json:"area"`
		IsActive     bool      `json:"isActive"`
		Text         string    `json:"text"`
		CreatedOn    time.Time `json:"createdOn"`
	} `json:"messages"`
}

// policeSeverity maps log categories to severity. Everything not listed is
// routine and stays below the publishing threshold.
var policeSeverity = map[string]item.Severity{
	"Brann":   item.Minor,
	"Redning": item.Minor,
	"Savnet":  item.Minor,
	"Ulykke":  item.Minor,
	"Sjø":     item.Minor,
	"Vær":     item.Minor,
}

// Fetch implements Source.
func (p *Politiloggen) Fetch(ctx context.Context, g Getter) ([]item.Item, error) {
	base := p.BaseURL
	if base == "" {
		base = "https://api.politiloggen.politiet.no"
	}
	q := url.Values{"Districts": {p.District}, "Take": {"50"}}
	body, err := g.GetIfChanged(ctx, base+"/messages?"+q.Encode())
	if err != nil {
		return nil, err
	}
	return p.parse(body)
}

func (p *Politiloggen) parse(body []byte) ([]item.Item, error) {
	var doc policeDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("politiloggen: %w", err)
	}
	now := clockOr(p.Clock)()

	// Messages come newest first; the first one seen for a thread is its
	// latest word, and follow-ups collapse into the same item.
	seen := map[string]int{}
	var out []item.Item
	for _, m := range doc.Messages {
		if i, ok := seen[m.ThreadID]; ok {
			out[i].Active = out[i].Active || m.IsActive
			out[i].Starts = m.CreatedOn // older message: the incident began here
			continue
		}
		sev := policeSeverity[m.Category]
		if m.IsActive && sev < item.Moderate {
			sev = item.Moderate // the police themselves mark it as ongoing
		}
		seen[m.ThreadID] = len(out)
		out = append(out, item.Item{
			Source:    p.Name(),
			SourceID:  m.ThreadID,
			Category:  "police",
			Severity:  sev,
			Area:      joinPlace(m.Municipality, m.Area),
			Title:     m.Category,
			Text:      m.Text,
			Starts:    m.CreatedOn,
			Active:    m.IsActive || now.Sub(m.CreatedOn) < policeFresh,
			Momentary: true,
		})
	}
	return out, nil
}
