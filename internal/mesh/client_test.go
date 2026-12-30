package mesh

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/868-no/MeshAlerts/internal/mesh/meshpb"
)

// fakeNode speaks the node's side of the stream API.
type fakeNode struct {
	t        *testing.T
	ln       net.Listener
	channels []string // index = channel number; "" is an unnamed primary
	queueRes int32    // result reported for every packet

	mu       sync.Mutex
	received []*meshpb.ToRadio
	conns    []net.Conn
	accepted int
}

func newFakeNode(t *testing.T, channels ...string) *fakeNode {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	n := &fakeNode{t: t, ln: ln, channels: channels}
	t.Cleanup(func() { _ = ln.Close(); n.dropAll() })
	go n.accept()
	return n
}

func (n *fakeNode) addr() string { return n.ln.Addr().String() }

func (n *fakeNode) accept() {
	for {
		conn, err := n.ln.Accept()
		if err != nil {
			return
		}
		n.mu.Lock()
		n.conns = append(n.conns, conn)
		n.accepted++
		n.mu.Unlock()
		go n.serve(conn)
	}
}

func (n *fakeNode) dropAll() {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, c := range n.conns {
		_ = c.Close()
	}
	n.conns = nil
}

func (n *fakeNode) serve(conn net.Conn) {
	r := bufio.NewReader(conn)
	for {
		var hdr [4]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return
		}
		if hdr[0] != start1 || hdr[1] != start2 {
			n.t.Errorf("bad frame header % x", hdr)
			return
		}
		body := make([]byte, binary.BigEndian.Uint16(hdr[2:]))
		if _, err := io.ReadFull(r, body); err != nil {
			return
		}
		msg := &meshpb.ToRadio{}
		if err := proto.Unmarshal(body, msg); err != nil {
			n.t.Errorf("bad protobuf: %v", err)
			return
		}
		n.mu.Lock()
		n.received = append(n.received, msg)
		n.mu.Unlock()

		switch v := msg.GetPayloadVariant().(type) {
		case *meshpb.ToRadio_WantConfigId:
			n.sendConfig(conn, v.WantConfigId)
		case *meshpb.ToRadio_Packet:
			n.send(conn, &meshpb.FromRadio{PayloadVariant: &meshpb.FromRadio_QueueStatus{
				QueueStatus: &meshpb.QueueStatus{Res: n.queueRes, MeshPacketId: v.Packet.GetId()},
			}})
		}
	}
}

func (n *fakeNode) sendConfig(conn net.Conn, nonce uint32) {
	n.send(conn, &meshpb.FromRadio{PayloadVariant: &meshpb.FromRadio_MyInfo{
		MyInfo: &meshpb.MyNodeInfo{MyNodeNum: 0x1234},
	}})
	// Real nodes can interleave debug text; the client must skip it.
	_, _ = conn.Write([]byte("DEBUG | boot ok\r\n\x94"))
	// The end marker of some older request must be ignored.
	n.send(conn, &meshpb.FromRadio{PayloadVariant: &meshpb.FromRadio_ConfigCompleteId{ConfigCompleteId: nonce + 1}})
	for i, name := range n.channels {
		role := meshpb.Channel_SECONDARY
		if i == 0 {
			role = meshpb.Channel_PRIMARY
		}
		n.send(conn, &meshpb.FromRadio{PayloadVariant: &meshpb.FromRadio_Channel{Channel: &meshpb.Channel{
			Index: int32(i), Role: role, Settings: &meshpb.ChannelSettings{Name: name},
		}}})
	}
	// An unused slot that happens to carry a name must not match.
	n.send(conn, &meshpb.FromRadio{PayloadVariant: &meshpb.FromRadio_Channel{Channel: &meshpb.Channel{
		Index: 7, Role: meshpb.Channel_DISABLED, Settings: &meshpb.ChannelSettings{Name: "Disabled"},
	}}})
	n.send(conn, &meshpb.FromRadio{PayloadVariant: &meshpb.FromRadio_ConfigCompleteId{ConfigCompleteId: nonce}})
}

func (n *fakeNode) send(conn net.Conn, msg *meshpb.FromRadio) {
	body, err := proto.Marshal(msg)
	if err != nil {
		n.t.Error(err)
		return
	}
	frame := []byte{start1, start2, 0, 0}
	binary.BigEndian.PutUint16(frame[2:], uint16(len(body)))
	_, _ = conn.Write(append(frame, body...))
}

func (n *fakeNode) packets() []*meshpb.MeshPacket {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []*meshpb.MeshPacket
	for _, m := range n.received {
		if p := m.GetPacket(); p != nil {
			out = append(out, p)
		}
	}
	return out
}

func dial(t *testing.T, n *fakeNode) *Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Dial(ctx, Config{Addr: n.addr(), Channel: "Varsel", HopLimit: 3})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestSendText(t *testing.T) {
	n := newFakeNode(t, "", "Varsel")
	c := dial(t, n)

	const text = "Strøm: Rennebu, 12 kunder, ventet tilbake 14:00"
	if err := c.SendText(context.Background(), text); err != nil {
		t.Fatal(err)
	}
	pk := n.packets()
	if len(pk) != 1 {
		t.Fatalf("node received %d packets, want 1", len(pk))
	}
	p := pk[0]
	if p.GetChannel() != 1 {
		t.Errorf("channel = %d, want 1 (the index of Varsel)", p.GetChannel())
	}
	if p.GetTo() != broadcast || p.GetHopLimit() != 3 || p.GetId() == 0 || p.GetWantAck() {
		t.Errorf("unexpected packet header: %v", p)
	}
	d := p.GetDecoded()
	if d.GetPortnum() != meshpb.PortNum_TEXT_MESSAGE_APP || string(d.GetPayload()) != text {
		t.Errorf("unexpected payload: %v", d)
	}
}

// The service must only ever ask for configuration, send heartbeats and send
// text. Anything else reaching the node is a bug.
func TestOnlySendsWhatItShould(t *testing.T) {
	n := newFakeNode(t, "", "Varsel")
	c := dial(t, n)
	for _, s := range []string{"en", "to", "tre"} {
		if err := c.SendText(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.write(&meshpb.ToRadio{
		PayloadVariant: &meshpb.ToRadio_Heartbeat{Heartbeat: &meshpb.Heartbeat{}},
	}); err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	time.Sleep(50 * time.Millisecond)

	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.received) != 5 {
		t.Fatalf("node received %d messages, want 5", len(n.received))
	}
	for i, m := range n.received {
		switch v := m.GetPayloadVariant().(type) {
		case *meshpb.ToRadio_WantConfigId, *meshpb.ToRadio_Heartbeat:
		case *meshpb.ToRadio_Packet:
			if v.Packet.GetDecoded().GetPortnum() != meshpb.PortNum_TEXT_MESSAGE_APP {
				t.Errorf("message %d: packet on port %v", i, v.Packet.GetDecoded().GetPortnum())
			}
		default:
			t.Errorf("message %d: unexpected %T", i, v)
		}
	}
}

func TestChannelMustExist(t *testing.T) {
	n := newFakeNode(t, "", "Varsel")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, name := range []string{"Mangler", "varsel", "Disabled"} {
		if _, err := Dial(ctx, Config{Addr: n.addr(), Channel: name}); !errors.Is(err, ErrChannelNotFound) {
			t.Errorf("channel %q: err = %v, want ErrChannelNotFound", name, err)
		}
	}
	if len(n.packets()) != 0 {
		t.Error("something was sent although the channel is missing")
	}
}

func TestChannels(t *testing.T) {
	n := newFakeNode(t, "", "Varsel")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got, err := Channels(ctx, n.addr())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[0].Primary || got[1].Name != "Varsel" || got[1].Index != 1 {
		t.Fatalf("channels = %+v", got)
	}
	time.Sleep(50 * time.Millisecond)
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.received) != 1 || n.received[0].GetWantConfigId() == 0 {
		t.Errorf("listing channels sent more than the configuration request: %v", n.received)
	}
}

func TestRejectsBadText(t *testing.T) {
	n := newFakeNode(t, "", "Varsel")
	c := dial(t, n)
	ctx := context.Background()

	// 117 × "ø" is 234 bytes: one over the limit although only 117 characters.
	if err := c.SendText(ctx, strings.Repeat("ø", 117)); !errors.Is(err, ErrTextTooLong) {
		t.Errorf("err = %v, want ErrTextTooLong", err)
	}
	if err := c.SendText(ctx, strings.Repeat("a", MaxText)); err != nil {
		t.Errorf("a message of exactly %d bytes was rejected: %v", MaxText, err)
	}
	if err := c.SendText(ctx, ""); err == nil {
		t.Error("empty text was accepted")
	}
	if err := c.SendText(ctx, "bad \xff bytes"); err == nil {
		t.Error("invalid UTF-8 was accepted")
	}
	if got := len(n.packets()); got != 1 {
		t.Errorf("node received %d packets, want 1", got)
	}
}

func TestNodeRefusesPacket(t *testing.T) {
	n := newFakeNode(t, "", "Varsel")
	n.queueRes = 1
	c := dial(t, n)
	if err := c.SendText(context.Background(), "hei"); err == nil {
		t.Fatal("expected an error when the node cannot queue the message")
	}
}

func TestConnectionLoss(t *testing.T) {
	n := newFakeNode(t, "", "Varsel")
	c := dial(t, n)
	n.dropAll()
	select {
	case <-c.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("the client did not notice the lost connection")
	}
	if err := c.SendText(context.Background(), "hei"); err == nil {
		t.Fatal("sending on a lost connection succeeded")
	}
}

func TestLinkConnectsPerMessage(t *testing.T) {
	n := newFakeNode(t, "", "Varsel")
	l := NewLink(Config{Addr: n.addr(), Channel: "Varsel"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx := context.Background()

	accepted := func() int {
		n.mu.Lock()
		defer n.mu.Unlock()
		return n.accepted
	}

	if err := l.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(n.packets()); got != 0 {
		t.Fatalf("Check sent %d packets, want 0", got)
	}
	for _, text := range []string{"en", "to"} {
		if err := l.Send(ctx, text); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(n.packets()); got != 2 {
		t.Errorf("node received %d packets, want 2", got)
	}
	// One connection for the check and one per message.
	if got := accepted(); got != 3 {
		t.Errorf("node accepted %d connections, want 3", got)
	}
}

func TestLinkReportsFailure(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	n := newFakeNode(t, "", "Varsel")
	wrong := NewLink(Config{Addr: n.addr(), Channel: "Finnes ikke"}, log)
	if err := wrong.Send(context.Background(), "hei"); !errors.Is(err, ErrChannelNotFound) {
		t.Errorf("err = %v, want ErrChannelNotFound", err)
	}
	gone := NewLink(Config{Addr: "127.0.0.1:1", Channel: "Varsel"}, log)
	if err := gone.Send(context.Background(), "hei"); err == nil {
		t.Error("sending to an unreachable node succeeded")
	}
}
