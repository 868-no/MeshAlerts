package fetch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type memStates map[string]State

func (m memStates) FetchState(_ context.Context, url string) (State, error) { return m[url], nil }
func (m memStates) SaveFetchState(_ context.Context, url string, s State) error {
	m[url] = s
	return nil
}

func TestConditionalRequest(t *testing.T) {
	ctx := context.Background()
	var sawETag string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawETag = r.Header.Get("If-None-Match")
		if sawETag == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = io.WriteString(w, "hello")
	}))
	defer srv.Close()

	c := New("test", memStates{})
	c.Headers = map[string]string{"ET-Client-Name": "test"}
	body, err := c.GetIfChanged(ctx, srv.URL)
	if err != nil || string(body) != "hello" {
		t.Fatalf("body = %q, err = %v", body, err)
	}
	if _, err := c.GetIfChanged(ctx, srv.URL); !errors.Is(err, ErrNotModified) {
		t.Fatalf("err = %v, want ErrNotModified", err)
	}
	if sawETag != `"v1"` {
		t.Errorf("If-None-Match = %q", sawETag)
	}

	// After Forget the full body is fetched again.
	if err := c.Forget(ctx, srv.URL); err != nil {
		t.Fatal(err)
	}
	if body, err := c.GetIfChanged(ctx, srv.URL); err != nil || string(body) != "hello" {
		t.Fatalf("body = %q, err = %v", body, err)
	}
}

func TestUnchangedBodyWithoutValidators(t *testing.T) {
	ctx := context.Background()
	reply := "one"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, reply)
	}))
	defer srv.Close()

	c := New("test", memStates{})
	if _, err := c.GetIfChanged(ctx, srv.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetIfChanged(ctx, srv.URL); !errors.Is(err, ErrNotModified) {
		t.Fatalf("err = %v, want ErrNotModified", err)
	}
	reply = "two"
	if body, err := c.GetIfChanged(ctx, srv.URL); err != nil || string(body) != "two" {
		t.Fatalf("body = %q, err = %v", body, err)
	}
}

func TestErrors(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/big" {
			_, _ = io.WriteString(w, strings.Repeat("x", maxBody+1))
			return
		}
		http.Error(w, "nope", http.StatusUnauthorized)
	}))
	defer srv.Close()

	c := New("test", memStates{})
	if _, err := c.Get(ctx, srv.URL); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("err = %v, want a 401 error", err)
	}
	if _, err := c.Get(ctx, srv.URL+"/big"); err == nil {
		t.Error("an oversized response was accepted")
	}
}
