package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/868-no/MeshAlerts/internal/item"
	"github.com/868-no/MeshAlerts/internal/store"
)

type memCache map[string]string

func (m memCache) AICached(_ context.Context, key string) (string, bool, error) {
	v, ok := m[key]
	return v, ok, nil
}

func (m memCache) SaveAI(_ context.Context, key, text string, _ time.Time) error {
	m[key] = text
	return nil
}

const template = "Strøm: Utkobling, 1500 kunder – Rennebu\nVann: Akutt avstenging i Øvre alle – Trondheim"

var events = []store.Event{{Kind: store.New, Item: item.Item{
	Title: "Utkobling, 1500 kunder", Area: "Rennebu", Text: "Feil på linje. Ventet tilbake 14:00.",
}}}

// model is a fake chat API that returns the given answers in turn.
func model(t *testing.T, answers ...string) (*Rewriter, *atomic.Int32, *[]chatRequest) {
	t.Helper()
	var calls atomic.Int32
	var requests []chatRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "nope", http.StatusUnauthorized)
			return
		}
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		requests = append(requests, req)
		n := int(calls.Add(1))
		if n > len(answers) {
			http.Error(w, "no more answers", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": answers[n-1]}}},
		})
	}))
	t.Cleanup(srv.Close)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(srv.URL+"/v1/", "test-model", "tok", 5*time.Second, memCache{}, log), &calls, &requests
}

func TestAcceptsAGoodAnswerAndCachesIt(t *testing.T) {
	const good = "Strømbrudd i Rennebu, 1500 kunder, ventet tilbake 14:00. Akutt vannavstenging i Øvre alle, Trondheim."
	r, calls, requests := model(t, `"`+good+`"`)
	got, ok := r.Rewrite(context.Background(), template, events, 200)
	if !ok || got != good {
		t.Fatalf("got %q, ok = %v", got, ok)
	}
	req := (*requests)[0]
	if req.Model != "test-model" || req.Stream || len(req.Messages) != 2 {
		t.Errorf("unexpected request: %+v", req)
	}
	if !strings.Contains(req.Messages[1].Content, "Ventet tilbake 14:00") {
		t.Error("the events' own text was not given to the model")
	}

	// The same input again is answered from the cache.
	if got, ok := r.Rewrite(context.Background(), template, events, 200); !ok || got != good {
		t.Fatalf("second call: %q, %v", got, ok)
	}
	if calls.Load() != 1 {
		t.Errorf("the model was called %d times, want 1", calls.Load())
	}
}

func TestRetriesOnceWhenTooLong(t *testing.T) {
	long := "Strøm: Utkobling i Rennebu. " + strings.Repeat("Feil på linje. ", 20)
	r, calls, requests := model(t, long, "Utkobling i Rennebu, 1500 kunder.")
	got, ok := r.Rewrite(context.Background(), template, events, 200)
	if !ok || got != "Utkobling i Rennebu, 1500 kunder." {
		t.Fatalf("got %q, ok = %v", got, ok)
	}
	if calls.Load() != 2 || len((*requests)[1].Messages) != 4 {
		t.Errorf("expected one retry carrying the correction, got %d calls", calls.Load())
	}

	r, calls, _ = model(t, long, long, "Kort.")
	if _, ok := r.Rewrite(context.Background(), template, events, 200); ok || calls.Load() != 2 {
		t.Errorf("a second over-long answer should fall back after two calls; ok = %v, calls = %d", ok, calls.Load())
	}
}

func TestRejectsInventedFacts(t *testing.T) {
	for name, answer := range map[string]string{
		"wrong time":      "Strømbrudd i Rennebu, ventet tilbake 15:00.",
		"wrong count":     "Strømbrudd i Rennebu, 2500 kunder.",
		"wrong place":     "Strømbrudd i Oppdal, 1500 kunder.",
		"empty":           "   ",
		"new name inside": "Strømbrudd i Rennebu og på Hitra, 1500 kunder.",
	} {
		t.Run(name, func(t *testing.T) {
			r, calls, _ := model(t, answer)
			if got, ok := r.Rewrite(context.Background(), template, events, 200); ok {
				t.Errorf("accepted %q", got)
			}
			if calls.Load() != 1 {
				t.Errorf("fact failures must not be retried; calls = %d", calls.Load())
			}
		})
	}
}

func TestFallsBackWhenUnavailable(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	// Nothing listening.
	r := New("http://127.0.0.1:1/v1", "m", "tok", time.Second, memCache{}, log)
	if _, ok := r.Rewrite(context.Background(), template, events, 200); ok {
		t.Error("an unreachable model produced an answer")
	}

	// Wrong token.
	good, _, _ := model(t, "Utkobling i Rennebu.")
	good.token = "wrong"
	if _, ok := good.Rewrite(context.Background(), template, events, 200); ok {
		t.Error("an unauthorised request produced an answer")
	}

	// Too slow.
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	}))
	defer slow.Close()
	r = New(slow.URL, "m", "", 100*time.Millisecond, memCache{}, log)
	start := time.Now()
	if _, ok := r.Rewrite(context.Background(), template, events, 200); ok {
		t.Error("a timed-out request produced an answer")
	}
	if time.Since(start) > 2*time.Second {
		t.Error("the timeout was not enforced")
	}
}

// The fact check has a known limit: a capitalised word that starts a
// sentence is not checked, because ordinary words are capitalised there too.
func TestCheckSkipsSentenceInitialWords(t *testing.T) {
	const material = "Strøm: Utkobling – Rennebu"
	if err := Check("Strømbrudd i Rennebu. Gjelder hele kommunen.", material, 200); err != nil {
		t.Errorf("ordinary rewording rejected: %v", err)
	}
	if err := Check("Strømbrudd i Rennebu og Oppdal.", material, 200); !errors.Is(err, ErrNewFacts) {
		t.Errorf("err = %v, want ErrNewFacts", err)
	}
}

func TestCheckAcceptsCompoundsOfSourceWords(t *testing.T) {
	material := "Politi: Ulykke – Røros\n\nDetaljer (Ulykke, Røros): Kl. 1404: Melding om en ulykke med snøscooter på Glåmos. " +
		"Skal være en mann i 30 åra som har kjørt. Trafikk og politi."
	for _, ok := range []string{
		"Røros: Snøscooterulykke på Glåmos kl. 1404.",
		"Røros: Snøscooter-ulykke på Glåmos.",
		"Melding om Trafikksulykke på Glåmos.", // linking s
	} {
		if err := Check(ok, material, 200); err != nil {
			t.Errorf("%q rejected: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"Røros: Snøscooterulykke på Brekken.",   // a place that is not in the source
		"Røros: Bilulykke på Glåmos.",           // "bil" is not in the source
		"Ulykke på Glåmos, melding fra Enmann.", // parts shorter than three letters do not count
	} {
		if err := Check(bad, material, 200); !errors.Is(err, ErrNewFacts) {
			t.Errorf("%q: err = %v, want ErrNewFacts", bad, err)
		}
	}
}

func TestCheckCountsBytes(t *testing.T) {
	// 100 × "ø" is 100 characters but 200 bytes.
	s := strings.Repeat("ø", 100)
	if err := Check(s, s, 200); err != nil {
		t.Errorf("200 bytes rejected at a limit of 200: %v", err)
	}
	if err := Check(s+"ø", s+"ø", 200); !errors.Is(err, ErrTooLong) {
		t.Errorf("202 bytes accepted at a limit of 200: %v", err)
	}
}

// TestLiveModel talks to a real model. It runs only when MESHALERTS_AI_URL is
// set, e.g. `set -a; . ./.env; set +a; go test -run LiveModel -v ./internal/ai/`.
func TestLiveModel(t *testing.T) {
	url, name := os.Getenv("MESHALERTS_AI_URL"), os.Getenv("MESHALERTS_AI_MODEL")
	if url == "" || name == "" {
		t.Skip("MESHALERTS_AI_URL and MESHALERTS_AI_MODEL are not set")
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	r := New(url, name, os.Getenv("MESHALERTS_AI_TOKEN"), 60*time.Second, memCache{}, log)
	start := time.Now()
	got, ok := r.Rewrite(context.Background(), template, events, 200)
	t.Logf("ok = %v after %s, %d bytes: %q", ok, time.Since(start).Round(time.Millisecond), len(got), got)
	if ok {
		if err := Check(got, sourceMaterial(template, events), 200); err != nil {
			t.Errorf("an accepted answer fails the guards: %v", err)
		}
	}
}
