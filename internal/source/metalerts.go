package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/868-no/MeshAlerts/internal/item"
)

// MetAlerts reads weather warnings from MET Norway.
// See sources/met-metalerts.md.
type MetAlerts struct {
	// County is the county number to filter on, e.g. "50".
	County string
	// BaseURL overrides the API address in tests.
	BaseURL string
}

// Name implements Source.
func (*MetAlerts) Name() string { return "metalerts" }

// Interval implements Source.
func (*MetAlerts) Interval() time.Duration { return 5 * time.Minute }

// Snapshot implements Source: the feed lists every warning currently in force.
func (*MetAlerts) Snapshot() bool { return true }

type metAlertsDoc struct {
	Features []struct {
		Properties struct {
			ID                 string   `json:"id"`
			Area               string   `json:"area"`
			County             []string `json:"county"`
			Description        string   `json:"description"`
			Event              string   `json:"event"`
			EventAwarenessName string   `json:"eventAwarenessName"`
			GeographicDomain   string   `json:"geographicDomain"`
			RiskMatrixColor    string   `json:"riskMatrixColor"`
			Status             string   `json:"status"`
		} `json:"properties"`
		When struct {
			Interval []time.Time `json:"interval"`
		} `json:"when"`
	} `json:"features"`
}

// Fetch implements Source.
func (m *MetAlerts) Fetch(ctx context.Context, g Getter) ([]item.Item, error) {
	base := m.BaseURL
	if base == "" {
		base = "https://api.met.no/weatherapi/metalerts/2.0/current.json"
	}
	body, err := g.GetIfChanged(ctx, base+"?county="+url.QueryEscape(m.County))
	if err != nil {
		return nil, err
	}
	return m.parse(body)
}

func (m *MetAlerts) parse(body []byte) ([]item.Item, error) {
	var doc metAlertsDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("metalerts: %w", err)
	}
	var out []item.Item
	for _, f := range doc.Features {
		p := f.Properties
		if p.Status != "" && p.Status != "Actual" {
			continue // tests and exercises
		}
		// The county parameter already filters, but the check keeps the
		// source correct if the API ever ignores it.
		if !contains(p.County, m.County) {
			continue
		}
		it := item.Item{
			Source: m.Name(),
			// The feed's own id changes with every update of a warning, so the
			// key is built from what stays the same: the kind and the area.
			SourceID: p.Event + "|" + p.GeographicDomain + "|" + p.Area,
			Category: "weather",
			Severity: metSeverity(p.RiskMatrixColor),
			Area:     p.Area,
			Title:    p.EventAwarenessName,
			Text:     strings.TrimSpace(p.Description),
			Active:   true,
		}
		if it.Title == "" {
			it.Title = p.Event
		}
		if len(f.When.Interval) == 2 {
			it.Starts, it.Ends = f.When.Interval[0], f.When.Interval[1]
		}
		out = append(out, it)
	}
	return out, nil
}

func metSeverity(color string) item.Severity {
	switch strings.ToLower(color) {
	case "red":
		return item.Extreme
	case "orange":
		return item.Severe
	case "yellow":
		return item.Moderate
	default:
		return item.Minor
	}
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
