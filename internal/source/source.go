// Package source holds one fetcher and normaliser per data provider.
package source

import (
	"context"
	"strings"
	"time"

	"github.com/868-no/MeshAlerts/internal/item"
)

// Getter is the part of the HTTP client a source may use.
type Getter interface {
	// Get fetches a URL unconditionally.
	Get(ctx context.Context, url string) ([]byte, error)
	// GetIfChanged returns fetch.ErrNotModified when nothing is new. A source
	// that makes a single request per cycle should use it and pass the error on.
	GetIfChanged(ctx context.Context, url string) ([]byte, error)
}

// Source is one data provider.
type Source interface {
	// Name identifies the source in the store, logs and configuration.
	Name() string
	// Interval is the base time between fetches.
	Interval() time.Duration
	// Snapshot reports whether Fetch returns the complete set of ongoing
	// items, so that a missing item means it has ended.
	Snapshot() bool
	// Fetch retrieves and normalises the current items.
	Fetch(ctx context.Context, g Getter) ([]item.Item, error)
}

// clockOr returns the given clock, or the real one when it is nil.
func clockOr(clock func() time.Time) func() time.Time {
	if clock != nil {
		return clock
	}
	return time.Now
}

// joinPlace combines a municipality and a more specific area.
func joinPlace(municipality, area string) string {
	municipality, area = strings.TrimSpace(municipality), strings.TrimSpace(area)
	switch {
	case area == "" || area == municipality:
		return municipality
	case municipality == "":
		return area
	default:
		return municipality + ", " + area
	}
}
