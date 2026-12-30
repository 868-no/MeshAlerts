// Package mesh is a small, send-only Meshtastic client for the TCP stream API.
//
// It can do exactly three things to a node: ask for its configuration (to
// learn which channels exist), send a heartbeat, and send a text message. It
// never changes a node's configuration and has no code path that could.
package mesh

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"

	"github.com/868-no/MeshAlerts/internal/mesh/meshpb"
)

const (
	start1 = 0x94
	start2 = 0xC3
	// maxFrame is the largest protobuf the stream API carries.
	maxFrame = 512
	// MaxText is the largest text payload, in bytes, that fits in one packet.
	MaxText = int(meshpb.Constants_DATA_PAYLOAD_LEN)

	broadcast        = 0xFFFFFFFF
	handshakeTimeout = 60 * time.Second
	writeTimeout     = 10 * time.Second
	heartbeatEvery   = time.Minute
	statusTimeout    = 5 * time.Second
)

// Errors returned by the client.
var (
	ErrChannelNotFound = errors.New("channel not found on the node")
	ErrTextTooLong     = fmt.Errorf("text is longer than %d bytes", MaxText)
	ErrClosed          = errors.New("connection to the node is closed")
)

// Config says which node to use and how to send.
type Config struct {
	// Addr is the node's host:port; the port is normally 4403.
	Addr string
	// Channel is the name of the channel to send on. It must already exist
	// on the node.
	Channel string
	// HopLimit is how many times a message may be relayed.
	HopLimit uint32
}

// Client is one connection to a node.
type Client struct {
	cfg     Config
	conn    net.Conn
	channel uint32

	writeMu sync.Mutex

	mu      sync.Mutex
	waiters map[uint32]chan int32

	done     chan struct{}
	closeErr error
	once     sync.Once
}

// Dial connects to the node, reads its channel list and finds the configured
// channel. It fails with ErrChannelNotFound if the channel does not exist.
func Dial(ctx context.Context, cfg Config) (*Client, error) {
	if cfg.Channel == "" {
		return nil, errors.New("mesh: channel name is required")
	}
	d := net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", cfg.Addr)
	if err != nil {
		return nil, err
	}
	c := &Client{
		cfg:     cfg,
		conn:    conn,
		waiters: map[uint32]chan int32{},
		done:    make(chan struct{}),
	}
	r := bufio.NewReaderSize(conn, 4096)
	if err := c.handshake(ctx, r); err != nil {
		_ = conn.Close()
		return nil, err
	}
	go c.readLoop(r)
	go c.heartbeatLoop()
	return c, nil
}

// ChannelInfo describes one channel configured on a node.
type ChannelInfo struct {
	Index   uint32
	Name    string // empty for a primary channel that uses the preset's default name
	Primary bool
}

// Channels connects to a node, reads its channel list and disconnects. It
// sends nothing to the mesh and changes nothing on the node.
func Channels(ctx context.Context, addr string) ([]ChannelInfo, error) {
	d := net.Dialer{Timeout: 15 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	c := &Client{conn: conn}
	return c.readChannels(ctx, bufio.NewReaderSize(conn, 4096))
}

// handshake reads the node's channels and keeps the index of the configured one.
func (c *Client) handshake(ctx context.Context, r *bufio.Reader) error {
	channels, err := c.readChannels(ctx, r)
	if err != nil {
		return err
	}
	for _, ch := range channels {
		if ch.Name == c.cfg.Channel {
			c.channel = ch.Index
			return nil
		}
	}
	return fmt.Errorf("%w: %q", ErrChannelNotFound, c.cfg.Channel)
}

// readChannels asks the node for its configuration and reads it until
// complete, keeping only the enabled channels.
func (c *Client) readChannels(ctx context.Context, r *bufio.Reader) ([]ChannelInfo, error) {
	deadline := time.Now().Add(handshakeTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := c.conn.SetReadDeadline(deadline); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = c.conn.SetReadDeadline(time.Now()) })
	defer stop()

	nonce := randomID()
	if err := c.write(&meshpb.ToRadio{
		PayloadVariant: &meshpb.ToRadio_WantConfigId{WantConfigId: nonce},
	}); err != nil {
		return nil, err
	}
	var channels []ChannelInfo
	for {
		msg, err := readFrame(r)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("mesh: reading node configuration: %w", err)
		}
		switch v := msg.GetPayloadVariant().(type) {
		case *meshpb.FromRadio_Channel:
			ch := v.Channel
			if ch.GetRole() != meshpb.Channel_DISABLED {
				channels = append(channels, ChannelInfo{
					Index:   uint32(ch.GetIndex()), //nolint:gosec // channel indexes are 0..7
					Name:    ch.GetSettings().GetName(),
					Primary: ch.GetRole() == meshpb.Channel_PRIMARY,
				})
			}
		case *meshpb.FromRadio_ConfigCompleteId:
			if v.ConfigCompleteId != nonce {
				continue // the end of an older, stale request
			}
			return channels, c.conn.SetReadDeadline(time.Time{})
		}
	}
}

// SendText broadcasts a text message on the configured channel.
//
// It returns an error if the node reports that it could not queue the
// message. Broadcasts are not acknowledged by recipients, so success means
// only that the node accepted the message for transmission.
func (c *Client) SendText(ctx context.Context, text string) error {
	_, err := c.SendTextConfirmed(ctx, text)
	return err
}

// SendTextConfirmed is SendText, and also reports whether the node explicitly
// confirmed that it queued the message.
func (c *Client) SendTextConfirmed(ctx context.Context, text string) (bool, error) {
	switch {
	case text == "":
		return false, errors.New("mesh: empty text")
	case !utf8.ValidString(text):
		return false, errors.New("mesh: text is not valid UTF-8")
	case len(text) > MaxText:
		return false, ErrTextTooLong
	}
	id := randomID()
	status := make(chan int32, 1)
	c.mu.Lock()
	c.waiters[id] = status
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.waiters, id)
		c.mu.Unlock()
	}()

	err := c.write(&meshpb.ToRadio{
		PayloadVariant: &meshpb.ToRadio_Packet{Packet: &meshpb.MeshPacket{
			To:       broadcast,
			Channel:  c.channel,
			Id:       id,
			HopLimit: c.cfg.HopLimit,
			PayloadVariant: &meshpb.MeshPacket_Decoded{Decoded: &meshpb.Data{
				Portnum: meshpb.PortNum_TEXT_MESSAGE_APP,
				Payload: []byte(text),
			}},
		}},
	})
	if err != nil {
		return false, err
	}

	t := time.NewTimer(statusTimeout)
	defer t.Stop()
	select {
	case res := <-status:
		if res != 0 {
			return false, fmt.Errorf("mesh: node could not queue the message (code %d)", res)
		}
		return true, nil
	case <-t.C:
		// Not every firmware reports queue status for every packet; the
		// write itself succeeded.
		return false, nil
	case <-c.done:
		return false, c.err()
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// Done is closed when the connection is lost or closed.
func (c *Client) Done() <-chan struct{} { return c.done }

// Close closes the connection.
func (c *Client) Close() error {
	c.shutdown(ErrClosed)
	return nil
}

func (c *Client) err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closeErr != nil {
		return c.closeErr
	}
	return ErrClosed
}

func (c *Client) shutdown(err error) {
	c.once.Do(func() {
		c.mu.Lock()
		c.closeErr = err
		c.mu.Unlock()
		close(c.done)
		_ = c.conn.Close()
	})
}

// readLoop drains everything the node sends. The service has no use for
// incoming mesh traffic; only queue-status reports are looked at.
func (c *Client) readLoop(r *bufio.Reader) {
	for {
		msg, err := readFrame(r)
		if err != nil {
			c.shutdown(fmt.Errorf("mesh: connection lost: %w", err))
			return
		}
		if qs := msg.GetQueueStatus(); qs != nil {
			c.mu.Lock()
			ch := c.waiters[qs.GetMeshPacketId()]
			c.mu.Unlock()
			if ch != nil {
				select {
				case ch <- qs.GetRes():
				default:
				}
			}
		}
	}
}

func (c *Client) heartbeatLoop() {
	t := time.NewTicker(heartbeatEvery)
	defer t.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-t.C:
			err := c.write(&meshpb.ToRadio{
				PayloadVariant: &meshpb.ToRadio_Heartbeat{Heartbeat: &meshpb.Heartbeat{}},
			})
			if err != nil {
				c.shutdown(fmt.Errorf("mesh: heartbeat: %w", err))
				return
			}
		}
	}
}

// write is the only place anything is sent to the node.
func (c *Client) write(msg *meshpb.ToRadio) error {
	body, err := proto.Marshal(msg)
	if err != nil {
		return err
	}
	if len(body) > maxFrame {
		return fmt.Errorf("mesh: message of %d bytes exceeds the %d byte frame limit", len(body), maxFrame)
	}
	frame := make([]byte, 4, 4+len(body))
	frame[0], frame[1] = start1, start2
	binary.BigEndian.PutUint16(frame[2:], uint16(len(body))) //nolint:gosec // bounded by maxFrame
	frame = append(frame, body...)

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.conn.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil {
		return err
	}
	_, err = c.conn.Write(frame)
	return err
}

// readFrame reads the next protobuf from the stream. Nodes may interleave
// plain-text debug output, so anything before the frame header is skipped.
func readFrame(r *bufio.Reader) (*meshpb.FromRadio, error) {
	for {
		b, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		if b != start1 {
			continue
		}
		b, err = r.ReadByte()
		if err != nil {
			return nil, err
		}
		if b != start2 {
			if b == start1 {
				_ = r.UnreadByte()
			}
			continue
		}
		var hdr [2]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return nil, err
		}
		n := int(binary.BigEndian.Uint16(hdr[:]))
		if n > maxFrame {
			continue // not a real header; resynchronise
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(r, body); err != nil {
			return nil, err
		}
		msg := &meshpb.FromRadio{}
		if err := proto.Unmarshal(body, msg); err != nil {
			continue // corrupt frame; resynchronise
		}
		return msg, nil
	}
}

// randomID returns a non-zero random packet identifier.
func randomID() uint32 {
	var b [4]byte
	for {
		// crypto/rand.Read never fails on supported platforms.
		_, _ = rand.Read(b[:])
		if id := binary.LittleEndian.Uint32(b[:]); id != 0 {
			return id
		}
	}
}
