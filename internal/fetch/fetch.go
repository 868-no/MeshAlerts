// Package fetch retrieves source data over HTTP, skipping work when nothing changed.
package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// ErrNotModified means the source has nothing new since the last fetch.
var ErrNotModified = errors.New("not modified")

// maxBody caps a response so a misbehaving source cannot exhaust memory.
const maxBody = 16 << 20

// State is what is remembered about a URL between fetches.
type State struct {
	ETag         string
	LastModified string
	BodyHash     string
}

// StateStore persists State per URL.
type StateStore interface {
	FetchState(ctx context.Context, url string) (State, error)
	SaveFetchState(ctx context.Context, url string, s State) error
}

// Client fetches URLs with the identification the data providers ask for.
type Client struct {
	HTTP      *http.Client
	UserAgent string
	// Headers are sent with every request.
	Headers map[string]string
	// HostHeaders are sent only to the named host and override the above,
	// for providers that ask for their own identification format.
	HostHeaders map[string]map[string]string
	States      StateStore
}

// New returns a Client with sensible timeouts.
func New(userAgent string, states StateStore) *Client {
	return &Client{
		HTTP:      &http.Client{Timeout: 30 * time.Second},
		UserAgent: userAgent,
		States:    states,
	}
}

// Get fetches a URL unconditionally.
func (c *Client) Get(ctx context.Context, url string) ([]byte, error) {
	body, _, err := c.do(ctx, url, State{})
	return body, err
}

// GetIfChanged fetches a URL and returns ErrNotModified when the server says
// so (304) or when the body is byte-identical to the previous one.
func (c *Client) GetIfChanged(ctx context.Context, url string) ([]byte, error) {
	prev, err := c.States.FetchState(ctx, url)
	if err != nil {
		return nil, err
	}
	body, next, err := c.do(ctx, url, prev)
	if err != nil {
		return nil, err // includes ErrNotModified for a 304
	}
	sum := sha256.Sum256(body)
	next.BodyHash = hex.EncodeToString(sum[:])
	if err := c.States.SaveFetchState(ctx, url, next); err != nil {
		return nil, err
	}
	if next.BodyHash == prev.BodyHash {
		return nil, ErrNotModified
	}
	return body, nil
}

// Forget drops the remembered state for a URL, forcing a full fetch next time.
func (c *Client) Forget(ctx context.Context, url string) error {
	return c.States.SaveFetchState(ctx, url, State{})
}

func (c *Client) do(ctx context.Context, url string, prev State) ([]byte, State, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, State{}, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	for k, v := range c.Headers {
		req.Header.Set(k, v)
	}
	for k, v := range c.HostHeaders[req.URL.Hostname()] {
		req.Header.Set(k, v)
	}
	if prev.ETag != "" {
		req.Header.Set("If-None-Match", prev.ETag)
	}
	if prev.LastModified != "" {
		req.Header.Set("If-Modified-Since", prev.LastModified)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, State{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	switch {
	case resp.StatusCode == http.StatusNotModified:
		return nil, prev, ErrNotModified
	case resp.StatusCode != http.StatusOK:
		return nil, State{}, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, State{}, err
	}
	if len(body) > maxBody {
		return nil, State{}, fmt.Errorf("GET %s: response larger than %d bytes", url, maxBody)
	}
	return body, State{
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
	}, nil
}
