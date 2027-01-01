package publish

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/868-no/MeshAlerts/internal/store"
)

// CategoryEmergency marks national emergency alerts, which are sent verbatim.
const CategoryEmergency = "emergency"

var labels = map[string]string{
	"weather":         "Vær",
	"flood":           "Flom",
	"landslide":       "Skred",
	"avalanche":       "Snøskred",
	"power":           "Strøm",
	"water":           "Vann",
	"police":          "Politi",
	"transport":       "Kollektiv",
	"road":            "Veg",
	"price":           "Strømpris",
	"forecast":        "Varsel",
	CategoryEmergency: "NØDVARSEL",
}

func label(category string) string {
	if l, ok := labels[category]; ok {
		return l
	}
	return category
}

// Headline is the short form used in digests: what and where.
func Headline(e store.Event) string {
	var b strings.Builder
	if e.Kind == store.Resolved {
		b.WriteString("Over: ")
	}
	b.WriteString(label(e.Item.Category))
	b.WriteString(": ")
	b.WriteString(joinNonEmpty(" – ", e.Item.Title, e.Item.Area))
	return clean(b.String())
}

// Full is the template text for a message of its own: the headline, when it
// ends if known, and the source's text.
func Full(e store.Event, loc *time.Location) string {
	s := Headline(e)
	if e.Kind != store.Resolved {
		if !e.Item.Ends.IsZero() {
			s += " (til " + e.Item.Ends.In(loc).Format("02.01 15:04") + ")"
		}
		if t := clean(e.Item.Text); t != "" {
			s += ". " + t
		}
	}
	return s
}

// updatePrefix marks a message as news about something already announced.
func updatePrefix(update bool) string {
	if update {
		return "Oppdatering: "
	}
	return ""
}

func joinNonEmpty(sep string, parts ...string) string {
	var keep []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			keep = append(keep, p)
		}
	}
	return strings.Join(keep, sep)
}

// clean collapses whitespace, so source text with line breaks fits on one line.
func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

// Truncate shortens s to at most maxBytes bytes of UTF-8 without cutting a
// character in half, ending with an ellipsis when something was removed.
func Truncate(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	const ellipsis = "…"
	limit := maxBytes - len(ellipsis)
	if limit <= 0 {
		return ""
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimRight(s[:cut], " ,.;:–-") + ellipsis
}

// TruncateWords is Truncate for running text: it cuts between words when a
// word boundary is near the limit, so the message does not end mid-word.
func TruncateWords(s string, maxBytes int) string {
	t := Truncate(s, maxBytes)
	if t == s || t == "" {
		return t
	}
	const ellipsis = "…"
	body := strings.TrimSuffix(t, ellipsis)
	// Truncate already ended on a boundary if the next byte of s is a space.
	if len(body) < len(s) && s[len(body)] == ' ' {
		return t
	}
	i := strings.LastIndexByte(body, ' ')
	if i < 0 || len(body)-i > maxWordBacktrack {
		return t
	}
	return strings.TrimRight(body[:i], " ,.;:–-") + ellipsis
}

// maxWordBacktrack is how many bytes TruncateWords gives up to end on a word.
const maxWordBacktrack = 24

// Split breaks s into at most maxParts messages of at most maxBytes bytes,
// cutting between words and numbering the parts. Text beyond the last part is
// truncated.
func Split(s string, maxBytes, maxParts int) []string {
	s = clean(s)
	if len(s) <= maxBytes {
		return []string{s}
	}
	// Reserve room for a prefix such as "(2/4) ".
	room := maxBytes - len(fmt.Sprintf("(%d/%d) ", maxParts, maxParts))
	if room < 16 {
		return []string{Truncate(s, maxBytes)}
	}
	var parts []string
	var cur strings.Builder
	words := strings.Fields(s)
	for i, w := range words {
		if cur.Len() > 0 && cur.Len()+1+len(w) > room {
			if len(parts) == maxParts-1 {
				rest := cur.String() + " " + strings.Join(words[i:], " ")
				parts = append(parts, Truncate(rest, room))
				cur.Reset()
				break
			}
			parts = append(parts, cur.String())
			cur.Reset()
		}
		if cur.Len() > 0 {
			cur.WriteByte(' ')
		}
		cur.WriteString(Truncate(w, room)) // a single over-long word
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	for i := range parts {
		parts[i] = fmt.Sprintf("(%d/%d) %s", i+1, len(parts), parts[i])
	}
	return parts
}

// packLines groups lines into messages of at most maxBytes, one line per row,
// producing at most maxMessages. It reports how many lines did not fit.
func packLines(lines []string, maxBytes, maxMessages int) (messages []string, left int) {
	var cur strings.Builder
	for i, l := range lines {
		l = Truncate(l, maxBytes)
		if cur.Len() > 0 && cur.Len()+1+len(l) > maxBytes {
			messages = append(messages, cur.String())
			cur.Reset()
			if len(messages) == maxMessages {
				return messages, len(lines) - i
			}
		}
		if cur.Len() > 0 {
			cur.WriteByte('\n')
		}
		cur.WriteString(l)
	}
	if cur.Len() > 0 {
		messages = append(messages, cur.String())
	}
	return messages, 0
}

// bySeverity orders events most severe first, resolved ones last.
func bySeverity(a, b store.Event) int {
	if (a.Kind == store.Resolved) != (b.Kind == store.Resolved) {
		if a.Kind == store.Resolved {
			return 1
		}
		return -1
	}
	if a.Item.Severity != b.Item.Severity {
		return int(b.Item.Severity) - int(a.Item.Severity)
	}
	return strings.Compare(a.Item.Source+a.Item.SourceID, b.Item.Source+b.Item.SourceID)
}
