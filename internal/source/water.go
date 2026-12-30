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

// Water reads municipal water notices from Gemini Varsling.
// See sources/trondheim-water.md.
type Water struct {
	// Teams maps a Gemini Varsling team name to the municipality it belongs
	// to, e.g. "trondheimvarsling" → "Trondheim".
	Teams map[string]string
	// BaseURL overrides the API address in tests.
	BaseURL string
	// Clock is replaceable in tests.
	Clock func() time.Time
}

// waterFresh is how long after it was sent a notice counts as current.
const waterFresh = 12 * time.Hour

// Name implements Source.
func (*Water) Name() string { return "water" }

// Interval implements Source.
func (*Water) Interval() time.Duration { return 5 * time.Minute }

// Snapshot implements Source: the list is a history of notices, not a list of
// what is ongoing.
func (*Water) Snapshot() bool { return false }

type waterNotice struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	StartDate time.Time `json:"startDate"`
}

// Fetch implements Source.
func (w *Water) Fetch(ctx context.Context, g Getter) ([]item.Item, error) {
	base := w.BaseURL
	if base == "" {
		base = "https://notify.geminisuite.com"
	}
	var out []item.Item
	for team, place := range w.Teams {
		body, err := g.Get(ctx, base+"/api/public/notification/all/"+url.PathEscape(team)+"?simulation=false")
		if err != nil {
			return nil, err
		}
		items, err := w.parse(team, place, body)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	return out, nil
}

func (w *Water) parse(team, place string, body []byte) ([]item.Item, error) {
	var notices []waterNotice
	if err := json.Unmarshal(body, &notices); err != nil {
		return nil, fmt.Errorf("water: %w", err)
	}
	now := clockOr(w.Clock)()
	out := make([]item.Item, 0, len(notices))
	for _, n := range notices {
		// Unplanned shutoffs are titled "Akutt ..."; planned work has
		// already been announced to those affected and is not broadcast.
		sev := item.Info
		if strings.HasPrefix(strings.ToLower(n.Name), "akutt") {
			sev = item.Minor
		}
		out = append(out, item.Item{
			Source:    w.Name(),
			SourceID:  team + "-" + n.ID,
			Category:  "water",
			Severity:  sev,
			Area:      place,
			Title:     strings.Join(strings.Fields(n.Name), " "),
			Starts:    n.StartDate,
			Active:    now.Sub(n.StartDate) < waterFresh,
			Momentary: true,
		})
	}
	return out, nil
}
