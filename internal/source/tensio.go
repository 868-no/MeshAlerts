package source

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/868-no/MeshAlerts/internal/item"
)

// Tensio reads ongoing power outages. See sources/tensio-outages.md.
type Tensio struct {
	// BaseURL overrides the API address in tests.
	BaseURL string
}

// Name implements Source.
func (*Tensio) Name() string { return "tensio" }

// Interval implements Source.
func (*Tensio) Interval() time.Duration { return 3 * time.Minute }

// Snapshot implements Source: both grid areas' ongoing outages are listed in full.
func (*Tensio) Snapshot() bool { return true }

type tensioOutage struct {
	Region       string `json:"region"`
	ID           string `json:"id"`
	TypeTxt      string `json:"typeTxt"`
	MunicipalTxt string `json:"municipalTxt"`
	ReasonTxt    string `json:"reasonTxt"`
	NumAb        int    `json:"numAb"`
	StartTime    int64  `json:"startTime"`
	TimeLimit    int64  `json:"timeLimit"`
}

// Fetch implements Source.
func (t *Tensio) Fetch(ctx context.Context, g Getter) ([]item.Item, error) {
	base := t.BaseURL
	if base == "" {
		base = "https://api-www.tensio.no"
	}
	var out []item.Item
	// Tensio has a southern and a northern grid area, queried separately.
	for _, region := range []string{"TS", "TN"} {
		body, err := g.Get(ctx, base+"/power-outage/features?status=Ongoing&region="+region+
			"&includeArcgisFeatures=false&cached=true")
		if err != nil {
			return nil, err
		}
		items, err := t.parse(body)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	return out, nil
}

func (t *Tensio) parse(body []byte) ([]item.Item, error) {
	var outages []tensioOutage
	if err := json.Unmarshal(body, &outages); err != nil {
		return nil, fmt.Errorf("tensio: %w", err)
	}
	out := make([]item.Item, 0, len(outages))
	for _, o := range outages {
		it := item.Item{
			Source:   t.Name(),
			SourceID: o.Region + "-" + o.ID,
			Category: "power",
			Severity: outageSeverity(o.NumAb),
			Area:     o.MunicipalTxt,
			Title:    fmt.Sprintf("%s, %d kunder", o.TypeTxt, o.NumAb),
			Text:     strings.TrimSpace(o.ReasonTxt),
			Active:   true,
		}
		if o.StartTime > 0 {
			it.Starts = time.UnixMilli(o.StartTime)
		}
		if o.TimeLimit > 0 {
			it.Ends = time.UnixMilli(o.TimeLimit)
		}
		out = append(out, it)
	}
	return out, nil
}

// outageSeverity ranks an outage by how many customers it affects.
func outageSeverity(customers int) item.Severity {
	switch {
	case customers >= 1000:
		return item.Severe
	case customers >= 200:
		return item.Moderate
	case customers >= 20:
		return item.Minor
	default:
		return item.Info
	}
}
