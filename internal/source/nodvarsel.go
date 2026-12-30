package source

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"regexp"
	"strings"
	"time"

	"github.com/868-no/MeshAlerts/internal/item"
)

// Nodvarsel reads active national emergency alerts. See sources/nodvarsel.md.
type Nodvarsel struct {
	// Keywords limit alerts to those mentioning one of them (place names).
	// Matching ignores case. Empty means every alert in the country.
	Keywords []string
	// FeedURL overrides the feed address in tests.
	FeedURL string
}

// Name implements Source.
func (*Nodvarsel) Name() string { return "nodvarsel" }

// Interval implements Source.
func (*Nodvarsel) Interval() time.Duration { return time.Minute }

// Snapshot implements Source: the feed lists the alerts currently in force.
func (*Nodvarsel) Snapshot() bool { return true }

type rssDoc struct {
	Items []struct {
		GUID        string `xml:"guid"`
		Link        string `xml:"link"`
		Title       string `xml:"title"`
		Description string `xml:"description"`
	} `xml:"channel>item"`
}

// Fetch implements Source.
func (n *Nodvarsel) Fetch(ctx context.Context, g Getter) ([]item.Item, error) {
	feed := n.FeedURL
	if feed == "" {
		feed = "https://www.nodvarsel.no/rss/rss-aktive-nodvarsler/"
	}
	body, err := g.Get(ctx, feed)
	if err != nil {
		return nil, err
	}
	var doc rssDoc
	// The feed starts with a byte-order mark, which the XML decoder rejects.
	if err := xml.Unmarshal(bytes.TrimPrefix(body, []byte("\ufeff")), &doc); err != nil {
		return nil, fmt.Errorf("nodvarsel: %w", err)
	}
	var out []item.Item
	for _, r := range doc.Items {
		title := strings.TrimSpace(r.Title)
		text := strings.TrimSpace(r.Description)
		// The feed carries only a headline. The alert's own page has the
		// full text; if it cannot be read, the headline still goes out.
		if strings.HasPrefix(r.Link, "https://www.nodvarsel.no/") {
			if page, err := g.Get(ctx, r.Link); err == nil {
				if full := alertText(string(page)); full != "" {
					text = full
				}
			}
		}
		if text == title {
			text = ""
		}
		if !n.relevant(title + " " + text) {
			continue
		}
		id := r.GUID
		if id == "" {
			id = r.Link
		}
		out = append(out, item.Item{
			Source:   n.Name(),
			SourceID: id,
			Category: "emergency",
			Severity: item.Extreme,
			Title:    title,
			Text:     text,
			Active:   true,
		})
	}
	return out, nil
}

func (n *Nodvarsel) relevant(s string) bool {
	if len(n.Keywords) == 0 {
		return true
	}
	s = strings.ToLower(s)
	for _, k := range n.Keywords {
		if k = strings.ToLower(strings.TrimSpace(k)); k != "" && strings.Contains(s, k) {
			return true
		}
	}
	return false
}

var (
	reMain = regexp.MustCompile(`(?is)<main.*?</main>`)
	reTag  = regexp.MustCompile(`(?s)<[^>]*>`)
	// The alert text sits between the "Tid: HH:MM" line and the standing
	// advice that every alert page ends with.
	reAlertBody = regexp.MustCompile(`(?s)Tid:\s*\d{1,2}[:.]\d{2}\s*(.+?)\s*(?:Søk informasjon og følg råd|For English see|Varselet gjelder for området|$)`)
)

// alertText extracts the alert's own wording from its web page, or returns
// "" if the page does not look as expected.
func alertText(page string) string {
	if m := reMain.FindString(page); m != "" {
		page = m
	}
	plain := strings.Join(strings.Fields(html.UnescapeString(reTag.ReplaceAllString(page, " "))), " ")
	m := reAlertBody.FindStringSubmatch(plain)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

// TrondelagPlaces are the names used to recognise alerts for the county: the
// county itself and its municipalities.
var TrondelagPlaces = []string{
	"Trøndelag", "Bindal", "Trondheim", "Steinkjer", "Namsos", "Frøya", "Osen", "Oppdal", "Rennebu",
	"Røros", "Holtålen", "Midtre Gauldal", "Melhus", "Skaun", "Malvik", "Selbu", "Tydal",
	"Meråker", "Stjørdal", "Frosta", "Levanger", "Verdal", "Snåsa", "Lierne", "Røyrvik",
	"Namsskogan", "Grong", "Høylandet", "Overhalla", "Flatanger", "Leka", "Inderøy",
	"Indre Fosen", "Heim", "Hitra", "Ørland", "Åfjord", "Orkland", "Nærøysund", "Rindal",
}
