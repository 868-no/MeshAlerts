package source

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/868-no/MeshAlerts/internal/item"
)

const nveBase = "https://api01.nve.no/hydrology/forecast"

// nveTime is the timestamp format NVE uses: local Norwegian time, no zone.
const nveTime = "2006-01-02T15:04:05"

// NVEWarning reads flood or landslide warnings. See sources/nve-varsom.md.
type NVEWarning struct {
	// Kind is "flood" or "landslide".
	Kind string
	// County is the county number, e.g. "50".
	County string
	// Location is the zone NVE's timestamps are in.
	Location *time.Location
	// BaseURL overrides the API address in tests.
	BaseURL string
	// Clock is replaceable in tests.
	Clock func() time.Time
}

// Name implements Source.
func (n *NVEWarning) Name() string { return "nve-" + n.Kind }

// Interval implements Source: warnings are issued once or twice a day.
func (*NVEWarning) Interval() time.Duration { return 30 * time.Minute }

// Snapshot implements Source.
func (*NVEWarning) Snapshot() bool { return true }

type nveWarning struct {
	MunicipalityList []struct {
		Name string `json:"Name"`
	} `json:"MunicipalityList"`
	ActivityLevel string `json:"ActivityLevel"`
	ValidFrom     string `json:"ValidFrom"`
	ValidTo       string `json:"ValidTo"`
	MainText      string `json:"MainText"`
}

// Fetch implements Source.
func (n *NVEWarning) Fetch(ctx context.Context, g Getter) ([]item.Item, error) {
	base := n.BaseURL
	if base == "" {
		base = nveBase
	}
	body, err := g.GetIfChanged(ctx, fmt.Sprintf("%s/%s/v1.0.10/api/Warning/County/%s/1", base, n.Kind, n.County))
	if err != nil {
		return nil, err
	}
	return n.parse(body)
}

// parse reduces the per-municipality, per-day list to one item: the highest
// level in force and the municipalities it applies to. Level 1 is "green".
func (n *NVEWarning) parse(body []byte) ([]item.Item, error) {
	var warnings []nveWarning
	if err := json.Unmarshal(body, &warnings); err != nil {
		return nil, fmt.Errorf("%s: %w", n.Name(), err)
	}
	now := clockOr(n.Clock)()
	top := 1
	var text string
	var ends time.Time
	places := map[string]bool{}
	for _, w := range warnings {
		level, _ := strconv.Atoi(w.ActivityLevel)
		to, err := time.ParseInLocation(nveTime, w.ValidTo, n.Location)
		if level < 2 || err != nil || to.Before(now) {
			continue
		}
		if level > top {
			top, text, ends = level, w.MainText, to
			places = map[string]bool{}
		}
		if level == top {
			for _, m := range w.MunicipalityList {
				places[m.Name] = true
			}
			if to.After(ends) {
				ends = to
			}
		}
	}
	if top < 2 {
		return nil, nil
	}
	names := make([]string, 0, len(places))
	for p := range places {
		names = append(names, p)
	}
	sort.Strings(names)
	return []item.Item{{
		Source:   n.Name(),
		SourceID: n.Kind,
		Category: n.Kind,
		Severity: levelSeverity(top),
		Area:     strings.Join(names, ", "),
		Title:    levelName(top),
		Text:     strings.TrimSpace(text),
		Ends:     ends,
		Active:   true,
	}}, nil
}

// levelSeverity maps NVE's activity levels (2 yellow, 3 orange, 4 red).
func levelSeverity(level int) item.Severity {
	switch {
	case level >= 4:
		return item.Extreme
	case level == 3:
		return item.Severe
	default:
		return item.Moderate
	}
}

func levelName(level int) string {
	switch {
	case level >= 4:
		return "rødt nivå"
	case level == 3:
		return "oransje nivå"
	default:
		return "gult nivå"
	}
}

// Avalanche reads avalanche warnings for a set of regions.
type Avalanche struct {
	// Regions are NVE region ids, e.g. "3022" for Trollheimen.
	Regions []string
	// Location is the zone NVE's timestamps are in.
	Location *time.Location
	// BaseURL overrides the API address in tests.
	BaseURL string
	// Clock is replaceable in tests.
	Clock func() time.Time
}

// Name implements Source.
func (*Avalanche) Name() string { return "nve-avalanche" }

// Interval implements Source.
func (*Avalanche) Interval() time.Duration { return time.Hour }

// Snapshot implements Source.
func (*Avalanche) Snapshot() bool { return true }

type avalancheWarning struct {
	RegionName  string `json:"RegionName"`
	DangerLevel string `json:"DangerLevel"`
	ValidFrom   string `json:"ValidFrom"`
	ValidTo     string `json:"ValidTo"`
	MainText    string `json:"MainText"`
}

// Fetch implements Source.
func (a *Avalanche) Fetch(ctx context.Context, g Getter) ([]item.Item, error) {
	base := a.BaseURL
	if base == "" {
		base = nveBase
	}
	var out []item.Item
	for _, region := range a.Regions {
		body, err := g.Get(ctx, fmt.Sprintf("%s/avalanche/v6.3.0/api/AvalancheWarningByRegion/Simple/%s/1/", base, region))
		if err != nil {
			return nil, err
		}
		items, err := a.parse(region, body)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	return out, nil
}

// parse picks today's warning for a region. Danger level 3 ("considerable")
// and above is reported; lower levels are normal winter conditions.
func (a *Avalanche) parse(region string, body []byte) ([]item.Item, error) {
	var warnings []avalancheWarning
	if err := json.Unmarshal(body, &warnings); err != nil {
		return nil, fmt.Errorf("nve-avalanche: %w", err)
	}
	now := clockOr(a.Clock)()
	for _, w := range warnings {
		from, err1 := time.ParseInLocation(nveTime, w.ValidFrom, a.Location)
		to, err2 := time.ParseInLocation(nveTime, w.ValidTo, a.Location)
		if err1 != nil || err2 != nil || now.Before(from) || now.After(to) {
			continue
		}
		level, _ := strconv.Atoi(w.DangerLevel)
		if level < 3 {
			return nil, nil
		}
		return []item.Item{{
			Source:   a.Name(),
			SourceID: region,
			Category: "avalanche",
			Severity: levelSeverity(level - 1), // 3 → moderate, 4 → severe, 5 → extreme
			Area:     w.RegionName,
			Title:    "faregrad " + w.DangerLevel,
			Text:     strings.TrimSpace(w.MainText),
			Ends:     to,
			Active:   true,
		}}, nil
	}
	return nil, nil
}
