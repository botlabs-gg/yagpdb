package discordgo

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gobwas/ws"
)

type zlibStreamFeeder struct {
	t      *testing.T
	g      *GatewayConnection
	stream bytes.Buffer
	zw     *zlib.Writer
	errors atomic.Int32
}

func newZlibStreamFeeder(t *testing.T) *zlibStreamFeeder {
	f := &zlibStreamFeeder{t: t}
	GatewayLogger = func(shardID, connID, msgL int, msgf string, args ...any) {
		if msgL == LogError {
			f.errors.Add(1)
		}
	}
	t.Cleanup(func() { GatewayLogger = nil })

	f.g = NewGatewayConnection(&GatewayConnectionManager{session: &Session{}}, 1, nil)
	f.g.heartbeater = &wsHeartBeater{sequence: new(int64)}
	close(f.g.stopWorkers)
	f.zw = zlib.NewWriter(&f.stream)
	return f
}

func (f *zlibStreamFeeder) compress(payload string) []byte {
	f.zw.Write([]byte(payload))
	f.zw.Flush()
	out := bytes.Clone(f.stream.Bytes())
	f.stream.Reset()
	return out
}

func (f *zlibStreamFeeder) send(payload string) {
	f.g.readMessageBuffer.Write(f.compress(payload))
	f.g.handleReadMessage()
}

func heartbeatAckPayload(seq int, pad string) string {
	return fmt.Sprintf(`{"op":11,"s":%d,"d":{"pad":"%s"}}`, seq, pad)
}

func randomHex(rng *rand.Rand, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = "0123456789abcdef"[rng.Intn(16)]
	}
	return string(b)
}

func TestDecodeKeepsUnreadCompressedBytesAfterLargeMessage(t *testing.T) {
	const window = 1 << 15
	f := newZlibStreamFeeder(t)
	rng := rand.New(rand.NewSource(1))

	large := heartbeatAckPayload(1, randomHex(rng, 40000))
	f.send(large)
	if f.g.readMessageBuffer.Cap() <= MaxIntermediaryBuffersSize {
		t.Fatalf("test setup: expected the large message to grow the read buffer, cap %d", f.g.readMessageBuffer.Cap())
	}

	emptyLen := len(heartbeatAckPayload(2, ""))
	padLen := 2*window - len(large) - emptyLen
	f.send(heartbeatAckPayload(2, string(bytes.Repeat([]byte{'a'}, padLen))))

	for seq := 3; seq < 10; seq++ {
		f.send(heartbeatAckPayload(seq, "x"))
		if got := *f.g.heartbeater.sequence; got != int64(seq) {
			t.Fatalf("message %d decoded as sequence %d, the zlib stream was corrupted", seq, got)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if n := f.errors.Load(); n != 0 {
		t.Fatalf("expected no decode errors, got %d", n)
	}
}

func TestDecodeStopsAfterFirstFailure(t *testing.T) {
	f := newZlibStreamFeeder(t)
	f.send(heartbeatAckPayload(1, ""))
	f.send(`{"op":11,"s":2,"d":{"pad":`)
	for seq := 3; seq < 10; seq++ {
		f.send(heartbeatAckPayload(seq, ""))
	}
	if got := *f.g.heartbeater.sequence; got != 1 {
		t.Fatalf("expected no events to be handled after the failed decode, last sequence %d", got)
	}
	time.Sleep(50 * time.Millisecond)
	if n := f.errors.Load(); n != 1 {
		t.Fatalf("expected a single decode error, got %d", n)
	}
}

func TestMessageEndingInShortFrameIsDecoded(t *testing.T) {
	f := newZlibStreamFeeder(t)
	f.send(heartbeatAckPayload(1, ""))

	compressed := f.compress(heartbeatAckPayload(2, ""))
	f.g.readMessageBuffer.Write(compressed)
	f.g.handleReadFrame(ws.Header{OpCode: ws.OpContinuation, Fin: true, Length: 2})

	if got := *f.g.heartbeater.sequence; got != 2 {
		t.Fatalf("message ending in a 2 byte frame was not decoded, last sequence %d", got)
	}
}

func TestFramesSentWithHandshakeAreRead(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	hello := []byte(`{"op":10,"d":{"heartbeat_interval":41250}}`)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		req, err := http.ReadRequest(bufio.NewReader(conn))
		if err != nil {
			return
		}
		sum := sha1.Sum([]byte(req.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		var out bytes.Buffer
		out.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n")
		out.WriteString("Sec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(sum[:]) + "\r\n\r\n")
		ws.WriteFrame(&out, ws.NewBinaryFrame(hello))
		conn.Write(out.Bytes())
		time.Sleep(time.Second)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, handshakeReader, _, err := ws.Dial(ctx, "ws://"+ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if handshakeReader == nil {
		t.Fatal("test setup: expected the hello frame to be buffered with the handshake response")
	}

	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	r := newGatewayFrameReader(conn, handshakeReader)
	if _, err := r.NextFrame(); err != nil {
		t.Fatalf("reading the frame sent with the handshake: %v", err)
	}
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, hello) {
		t.Fatalf("got %q, want %q", got, hello)
	}
}
