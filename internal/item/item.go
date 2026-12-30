// Package item defines the common shape every source is normalised to.
package item

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"
)

// Severity is the scale shared by all sources.
type Severity int

// Severity levels, lowest to highest.
const (
	Info     Severity = iota // background information, never urgent
	Minor                    // worth a line in a digest
	Moderate                 // yellow-level warning or equivalent
	Severe                   // orange-level warning or equivalent
	Extreme                  // red-level warning, national emergency alert
)

func (s Severity) String() string {
	switch s {
	case Info:
		return "info"
	case Minor:
		return "minor"
	case Moderate:
		return "moderate"
	case Severe:
		return "severe"
	case Extreme:
		return "extreme"
	default:
		return fmt.Sprintf("severity(%d)", int(s))
	}
}

// Item is one message from a source after normalisation.
type Item struct {
	Source   string    // name of the source it came from
	SourceID string    // identifier that is stable across updates of the same incident
	Category string    // weather, police, power, water, transport, ...
	Severity Severity  // mapped from the source's own scale
	Area     string    // municipality or place name
	Title    string    // short label, e.g. the kind of warning
	Text     string    // the source's own text
	Starts   time.Time // zero when unknown
	Ends     time.Time // zero when unknown
	Active   bool      // whether it is ongoing or upcoming
	// Momentary marks a report of something that happened, as opposed to a
	// state that lasts. Its end is not an event. It is not part of the hash.
	Momentary bool
}

// Hash covers the fields whose change should count as an update.
func (i Item) Hash() string {
	h := sha256.New()
	// Fields are length-prefixed so adjacent values cannot run together.
	for _, s := range []string{
		i.Category, i.Severity.String(), i.Area, i.Title, i.Text,
		stamp(i.Starts), stamp(i.Ends), fmt.Sprint(i.Active),
	} {
		_, _ = fmt.Fprintf(h, "%d:%s", len(s), s)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
