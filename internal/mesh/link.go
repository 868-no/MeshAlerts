package mesh

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// dialTimeout bounds connecting and downloading the node's configuration.
const dialTimeout = 45 * time.Second

// Link sends messages over short-lived connections: it connects when there
// is something to send and disconnects afterwards. The service sends rarely,
// so holding a connection open between messages gains nothing, and a node or
// proxy that drops idle clients does no harm.
type Link struct {
	cfg Config
	log *slog.Logger

	// mu allows one connection at a time.
	mu sync.Mutex
}

// NewLink returns a Link. Nothing is connected until Check or Send.
func NewLink(cfg Config, log *slog.Logger) *Link {
	return &Link{cfg: cfg, log: log}
}

// Check connects once and disconnects, to report at start-up whether the
// node is reachable and has the configured channel. It sends nothing.
func (l *Link) Check(ctx context.Context) error {
	c, err := l.dial(ctx)
	if err != nil {
		return err
	}
	return c.Close()
}

// Send connects, broadcasts one text message and disconnects. It returns an
// error if the node could not be reached or did not accept the message, in
// which case the caller may try again later.
func (l *Link) Send(ctx context.Context, text string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	c, err := l.dial(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	// Waiting for the node's queue report also gives it time to take the
	// message before the connection is closed.
	confirmed, err := c.SendTextConfirmed(ctx, text)
	if err != nil {
		return err
	}
	if !confirmed {
		l.log.Debug("the node accepted the message but did not report queue status")
	}
	return nil
}

func (l *Link) dial(ctx context.Context) (*Client, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	c, err := Dial(ctx, l.cfg)
	switch {
	case errors.Is(err, ErrChannelNotFound):
		l.log.Error("the configured channel does not exist on the node; nothing can be sent until it is added",
			"channel", l.cfg.Channel)
	case err != nil:
		l.log.Warn("cannot reach the node", "addr", l.cfg.Addr, "error", err)
	}
	return c, err
}
