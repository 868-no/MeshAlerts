package source

import (
	"os"
	"testing"
	"time"

	"github.com/868-no/MeshAlerts/internal/item"
)

// testdata/metalerts.json is a real response from 2026-12-30, trimmed. The
// second feature was edited to cover Trøndelag, since no warning was in force
// there when it was recorded.
func TestMetAlertsParse(t *testing.T) {
	body, err := os.ReadFile("testdata/metalerts.json")
	if err != nil {
		t.Fatal(err)
	}
	m := &MetAlerts{County: "50"}
	items, err := m.parse(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items, want 1 (only the Trøndelag warning)", len(items))
	}
	got := items[0]
	if got.Severity != item.Moderate {
		t.Errorf("severity = %v, want moderate for a yellow warning", got.Severity)
	}
	if got.Title != "Snø" || got.Category != "weather" || !got.Active {
		t.Errorf("unexpected item: %+v", got)
	}
	if got.SourceID != "snow|land|deler av Trøndelag og Møre og Romsdal" {
		t.Errorf("source id = %q", got.SourceID)
	}
	wantStart := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	if !got.Starts.Equal(wantStart) {
		t.Errorf("starts = %v, want %v", got.Starts, wantStart)
	}
	if got.Text == "" {
		t.Error("text is empty")
	}
}

func TestMetAlertsEmpty(t *testing.T) {
	m := &MetAlerts{County: "50"}
	items, err := m.parse([]byte(`{"features":[],"lang":"no","type":"FeatureCollection"}`))
	if err != nil || len(items) != 0 {
		t.Fatalf("items = %v, err = %v", items, err)
	}
}

func TestMetSeverity(t *testing.T) {
	for color, want := range map[string]item.Severity{
		"Red": item.Extreme, "Orange": item.Severe, "Yellow": item.Moderate, "Green": item.Minor,
	} {
		if got := metSeverity(color); got != want {
			t.Errorf("metSeverity(%q) = %v, want %v", color, got, want)
		}
	}
}
