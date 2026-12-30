package source

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/868-no/MeshAlerts/internal/item"
)

// Entur reads public transport deviations. See sources/entur-siri-sx.md.
type Entur struct {
	// Dataset is the operator code, e.g. "ATB".
	Dataset string
	// BaseURL overrides the API address in tests.
	BaseURL string
	// Clock is replaceable in tests.
	Clock func() time.Time
}

// Name implements Source.
func (e *Entur) Name() string { return "entur-" + strings.ToLower(e.Dataset) }

// Interval implements Source.
func (*Entur) Interval() time.Duration { return 5 * time.Minute }

// Snapshot implements Source: the feed lists every open situation.
func (*Entur) Snapshot() bool { return true }

type siriDoc struct {
	Situations []struct {
		SituationNumber string `xml:"SituationNumber"`
		Progress        string `xml:"Progress"`
		Severity        string `xml:"Severity"`
		ReportType      string `xml:"ReportType"`
		ScopeType       string `xml:"ScopeType"`
		Planned         bool   `xml:"Planned"`
		Validity        []struct {
			Start time.Time `xml:"StartTime"`
			End   time.Time `xml:"EndTime"`
		} `xml:"ValidityPeriod"`
		Summary     []siriText `xml:"Summary"`
		Description []siriText `xml:"Description"`
	} `xml:"ServiceDelivery>SituationExchangeDelivery>Situations>PtSituationElement"`
}

type siriText struct {
	Lang string `xml:"lang,attr"`
	Text string `xml:",chardata"`
}

// Fetch implements Source.
func (e *Entur) Fetch(ctx context.Context, g Getter) ([]item.Item, error) {
	base := e.BaseURL
	if base == "" {
		base = "https://api.entur.io/realtime/v1/rest/sx"
	}
	body, err := g.GetIfChanged(ctx, base+"?datasetId="+url.QueryEscape(e.Dataset))
	if err != nil {
		return nil, err
	}
	return e.parse(body)
}

// parse keeps unplanned, severe incidents that affect more than one
// departure. Information notices, planned changes and single cancelled
// journeys are too frequent to broadcast.
func (e *Entur) parse(body []byte) ([]item.Item, error) {
	var doc siriDoc
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", e.Name(), err)
	}
	now := clockOr(e.Clock)()
	var out []item.Item
	for _, s := range doc.Situations {
		if s.ReportType != "incident" || s.Planned || s.ScopeType == "vehicleJourney" ||
			s.Progress != "open" || !strings.Contains(strings.ToLower(s.Severity), "severe") {
			continue
		}
		it := item.Item{
			Source:   e.Name(),
			SourceID: s.SituationNumber,
			Category: "transport",
			Severity: item.Minor,
			Title:    pickText(s.Summary),
			Text:     pickText(s.Description),
			Active:   true,
		}
		if len(s.Validity) > 0 {
			it.Starts, it.Ends = s.Validity[0].Start, s.Validity[0].End
			if now.Before(it.Starts) || (!it.Ends.IsZero() && now.After(it.Ends)) {
				continue // not in force now
			}
		}
		out = append(out, it)
	}
	return out, nil
}

// pickText prefers Norwegian, then untagged text, then whatever there is.
func pickText(texts []siriText) string {
	best, rank := "", -1
	for _, t := range texts {
		r := 0
		switch strings.ToLower(t.Lang) {
		case "no", "nb", "nn":
			r = 2
		case "":
			r = 1
		}
		if r > rank {
			best, rank = t.Text, r
		}
	}
	return strings.Join(strings.Fields(best), " ")
}
