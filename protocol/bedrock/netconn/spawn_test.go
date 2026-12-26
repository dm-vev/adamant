package netconn

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/bedrock"
	"github.com/dm-vev/adamant/net/bedrock/proto/v2193"
)

// TestStartGameEndsWithItsContext checks that a client that asked for its
// chunk radius and never says it initialised is let go of once the
// context of StartGameContext ends, and still reads the Disconnect the
// server then sends it, as the server sends one that timed out.
func TestStartGameEndsWithItsContext(t *testing.T) {
	l := listen(t, Config{})
	link := proxyLink(t, l)
	b := openProxiedFrom(t, link, "Slow", "203.0.113.7:4242")
	readUntil(t, b, v2193.IDResourcePacksInfo)
	writeRaw(t, b, &v2193.ResourcePackClientResponsePacket{Response: v2193.PackResponseAllPacksDownloaded})
	readUntil(t, b, v2193.IDResourcePackStack)
	writeRaw(t, b, &v2193.ResourcePackClientResponsePacket{Response: v2193.PackResponseCompleted})

	c, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	began := time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		done <- c.StartGameContext(ctx, gameData())
	}()
	readUntil(t, b, v2193.IDStartGame)
	writeRaw(t, b, &v2193.RequestChunkRadiusPacket{ChunkRadius: 8})
	readUntil(t, b, v2193.IDPlayStatus)
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("StartGameContext returned %v, want the deadline", err)
		}
		if waited := time.Since(began); waited < 100*time.Millisecond {
			t.Fatalf("StartGameContext returned after %v, before the deadline", waited)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("StartGameContext waits past its context")
	}
	_ = l.Disconnect(c, "Timed out.")
	if d := readUntil(t, b, v2193.IDDisconnect).(*v2193.DisconnectPacket); d.Message != "Timed out." {
		t.Fatalf("disconnect %q", d.Message)
	}
}

type cancelOnReadTransport struct {
	transport
	onRead func()
	closed atomic.Bool
}

func (ct *cancelOnReadTransport) ReadMessage() ([]byte, error) {
	msg, err := ct.transport.ReadMessage()
	if err == nil && ct.onRead != nil {
		ct.onRead()
	}
	return msg, err
}

func (ct *cancelOnReadTransport) Close() error {
	ct.closed.Store(true)
	return ct.transport.Close()
}

func (ct *cancelOnReadTransport) RemoteAddr() net.Addr {
	return ct.transport.RemoteAddr()
}

// TestStartGameContextCancelledBeforeReturn checks that if ctx is cancelled
// after SetLocalPlayerAsInitialised is read but before StartGameContext
// returns nil, StartGameContext closes the connection and returns ctx.Err()
// instead of returning nil with a racing AfterFunc deadline.
func TestStartGameContextCancelledBeforeReturn(t *testing.T) {
	l := listen(t, Config{})
	link := proxyLink(t, l)
	b := openProxiedFrom(t, link, "Race", "203.0.113.8:4242")
	readUntil(t, b, v2193.IDResourcePacksInfo)
	writeRaw(t, b, &v2193.ResourcePackClientResponsePacket{Response: v2193.PackResponseAllPacksDownloaded})
	readUntil(t, b, v2193.IDResourcePackStack)
	writeRaw(t, b, &v2193.ResourcePackClientResponsePacket{Response: v2193.PackResponseCompleted})

	c, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	gd := gameData()
	wt := &cancelOnReadTransport{
		transport: c.t,
		onRead: func() {
			// Cancel context and give AfterFunc a moment to start so stop()
			// reliably returns false before StartGameContext returns nil.
			cancel()
			time.Sleep(5 * time.Millisecond)
		},
	}
	c.t = wt
	c.b = bedrock.NewConn(wt, bedrock.Config{})
	if c.comp != nil {
		c.b.EnableCompression(c.comp)
	}

	done := make(chan error, 1)
	go func() {
		done <- c.StartGameContext(ctx, gd)
	}()

	readUntil(t, b, v2193.IDStartGame)
	writeRaw(t, b, &v2193.SetLocalPlayerAsInitialisedPacket{EntityRuntimeID: gd.EntityRuntimeID})

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("StartGameContext returned %v, want context.Canceled", err)
		}
		if !wt.closed.Load() {
			t.Fatal("expected connection to be closed when stop() returned false")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("StartGameContext hung")
	}
}
