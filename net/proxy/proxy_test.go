package proxy

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var secret = []byte("a secret of the proxy and server")

func TestToken(t *testing.T) {
	tok := Token{Identity: json.RawMessage(`{"name":"Steve"}`), Addr: "1.2.3.4:5", IssuedAt: time.Now().Unix()}
	b, err := signToken(tok, secret)
	if err != nil {
		t.Fatal(err)
	}
	got, err := verifyToken(b, secret, time.Now())
	if err != nil || got.Addr != tok.Addr || string(got.Identity) != string(tok.Identity) {
		t.Fatalf("%+v, %v", got, err)
	}
	if _, err := verifyToken(b, []byte("another secret of sixteen"), time.Now()); !errors.Is(err, errToken) {
		t.Fatalf("a token of another secret verified: %v", err)
	}
	tampered := bytes.Replace(b, []byte("1.2.3.4"), []byte("6.6.6.6"), 1)
	if _, err := verifyToken(tampered, secret, time.Now()); !errors.Is(err, errToken) {
		t.Fatalf("a tampered token verified: %v", err)
	}
	if _, err := verifyToken(b, secret, time.Now().Add(2*time.Minute)); !errors.Is(err, errTokenExpired) {
		t.Fatalf("an old token verified: %v", err)
	}
}

// TestLink opens players on a link: the server reads who they are from
// the token, batches go both ways in order, and a close on either end
// reaches the other.
func TestLink(t *testing.T) {
	l, err := Listen("127.0.0.1:0", secret)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	link, err := Dial(l.Addr().String(), secret)
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	a, err := link.Open(Token{Identity: json.RawMessage(`"a"`), Addr: "10.0.0.1:1000", Protocol: 2193})
	if err != nil {
		t.Fatal(err)
	}
	b, err := link.Open(Token{Identity: json.RawMessage(`"b"`), Addr: "10.0.0.2:2000"})
	if err != nil {
		t.Fatal(err)
	}
	accepted := map[string]*Player{}
	for range 2 {
		p, err := l.Accept()
		if err != nil {
			t.Fatal(err)
		}
		accepted[string(p.Token().Identity)] = p
	}
	sa, sb := accepted[`"a"`], accepted[`"b"`]
	if sa == nil || sb == nil || sa.Token().Protocol != 2193 || sa.RemoteAddr().String() != "10.0.0.1:1000" {
		t.Fatalf("accepted %+v", accepted)
	}
	for i := range 3 {
		if err := a.Send([]byte{byte(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.Send([]byte("b")); err != nil {
		t.Fatal(err)
	}
	_ = sa.SetReadDeadline(time.Now().Add(5 * time.Second))
	for i := range 3 {
		if msg, err := sa.ReadMessage(); err != nil || !bytes.Equal(msg, []byte{byte(i)}) {
			t.Fatalf("read %v, %v", msg, err)
		}
	}
	got := make(chan []byte, 1)
	sb.SetReceiver(func(msg []byte) { got <- msg })
	if msg := <-got; string(msg) != "b" {
		t.Fatalf("receiver got %q", msg)
	}
	if err := sa.Send([]byte("back")); err != nil {
		t.Fatal(err)
	}
	_ = a.SetReadDeadline(time.Now().Add(5 * time.Second))
	if msg, err := a.ReadMessage(); err != nil || string(msg) != "back" {
		t.Fatalf("proxy read %q, %v", msg, err)
	}
	closed := make(chan error, 1)
	sa.OnClose(func(err error) { closed <- err })
	_ = a.Close()
	select {
	case err := <-closed:
		var ce *ClosedError
		if !errors.As(err, &ce) {
			t.Fatalf("closed with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the close did not reach the server")
	}
	_ = sb.Close()
	_ = b.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := b.ReadMessage(); err == nil {
		t.Fatal("a player the server closed still reads")
	}
}

// TestLinkOfAnotherSecret ends a link whose proxy signs with another
// secret.
func TestLinkOfAnotherSecret(t *testing.T) {
	l, err := Listen("127.0.0.1:0", secret)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	link, err := Dial(l.Addr().String(), []byte("not the secret of the server"))
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	p, err := link.Open(Token{Addr: "1.1.1.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	_ = p.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := p.ReadMessage(); err == nil || errors.Is(err, errDeadline) {
		t.Fatalf("the link of another secret lives: %v", err)
	}
}

var errDeadline = errors.New("deadline")

func FuzzLinkFrames(f *testing.F) {
	tok, _ := signToken(Token{IssuedAt: time.Now().Unix()}, secret)
	frame := func(typ byte, id uint64, payload []byte) []byte {
		var b bytes.Buffer
		head := []byte{typ}
		head = appendUvarint(head, id)
		b.Write(appendUvarint(nil, uint64(len(head)+len(payload))))
		b.Write(head)
		b.Write(payload)
		return b.Bytes()
	}
	f.Add(frame(frameOpen, 1, tok))
	f.Add(append(frame(frameOpen, 1, tok), frame(frameBatch, 1, []byte("x"))...))
	f.Add(frame(frameClose, 9, []byte("why")))
	f.Fuzz(func(t *testing.T, b []byte) {
		server, client := net.Pipe()
		link := newLink(server, secret, true)
		go func() {
			_, _ = client.Write(b)
			_ = client.Close()
		}()
		<-link.done
	})
}

func appendUvarint(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

// TestBatchesBeforeCloseAreRead closes a player right after sending it
// batches: the other end reads them before the close, as a refusal goes
// to a client before the server closes it, rather than losing them.
func TestBatchesBeforeCloseAreRead(t *testing.T) {
	l, err := Listen("127.0.0.1:0", secret)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	link, err := Dial(l.Addr().String(), secret)
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	p, err := link.Open(Token{Identity: json.RawMessage(`"p"`), Addr: "10.0.0.1:1000"})
	if err != nil {
		t.Fatal(err)
	}
	sp, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if err := sp.Send([]byte{byte(i)}); err != nil {
			t.Fatal(err)
		}
	}
	_ = sp.Close()
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the close did not reach the proxy")
	}
	for i := range 3 {
		if msg, err := p.ReadMessage(); err != nil || !bytes.Equal(msg, []byte{byte(i)}) {
			t.Fatalf("read %v, %v, want batch %d", msg, err, i)
		}
	}
	var ce *ClosedError
	if _, err := p.ReadMessage(); !errors.As(err, &ce) {
		t.Fatalf("read after the batches: %v, want the close", err)
	}
}

func TestAcceptQueueFullDropsWithoutStallingAndRemoteAddr(t *testing.T) {
	sConn, cConn := net.Pipe()
	defer cConn.Close()
	link := newLink(sConn, secret, true)
	defer link.Close()

	// Fill accept channel.
	for i := range cap(link.accept) {
		link.accept <- newPlayer(link, uint64(i+1), Token{})
	}
	tok, err := signToken(Token{Addr: "127.0.0.1:4242", IssuedAt: time.Now().Unix()}, secret)
	if err != nil {
		t.Fatal(err)
	}
	if err := link.handle(frameOpen, 9999, tok); err != nil {
		t.Fatalf("handle(frameOpen) when full returned %v", err)
	}
	if link.player(9999) != nil {
		t.Fatal("dropped player remained registered on link")
	}
	// RemoteAddr uses netip.ParseAddrPort and rejects hostnames.
	p := newPlayer(link, 1, Token{Addr: "192.0.2.1:1234"})
	if got := p.RemoteAddr().String(); got != "192.0.2.1:1234" {
		t.Fatalf("RemoteAddr = %q, want 192.0.2.1:1234", got)
	}
	pBad := newPlayer(link, 2, Token{Addr: "example.invalid:1234"})
	if got := pBad.RemoteAddr().String(); got != ":0" {
		t.Fatalf("RemoteAddr for hostname = %q, want :0", got)
	}
}

func TestUnauthenticatedFrameAndTokenReplayRejected(t *testing.T) {
	// Unauthenticated frameBatch before frameOpen must close the server link.
	sConn, cConn := net.Pipe()
	defer cConn.Close()
	link := newLink(sConn, secret, true)
	if err := link.handle(frameBatch, 1, []byte("unauthed")); !errors.Is(err, errToken) {
		t.Fatalf("unauthed frameBatch returned %v, want errToken", err)
	}
	link.Close()

	// Replayed signed token must be rejected.
	sConn2, cConn2 := net.Pipe()
	defer cConn2.Close()
	link2 := newLink(sConn2, secret, true)
	defer link2.Close()
	tok, err := signToken(Token{Addr: "198.51.100.1:1000", IssuedAt: time.Now().Unix(), Nonce: "fixed-nonce"}, secret)
	if err != nil {
		t.Fatal(err)
	}
	if err := link2.handle(frameOpen, 1, tok); err != nil {
		t.Fatalf("first frameOpen failed: %v", err)
	}
	if err := link2.handle(frameOpen, 2, tok); !errors.Is(err, errTokenReplay) {
		t.Fatalf("replayed frameOpen returned %v, want errTokenReplay", err)
	}
}

func TestListenerCloseClosesActiveLinks(t *testing.T) {
	l, err := Listen("127.0.0.1:0", secret)
	if err != nil {
		t.Fatal(err)
	}
	dialed, err := Dial(l.Addr().String(), secret)
	if err != nil {
		t.Fatal(err)
	}
	defer dialed.Close()
	p, err := dialed.Open(Token{Addr: "192.0.2.5:1234"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Accept(); err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	select {
	case <-dialed.done:
	case <-time.After(3 * time.Second):
		t.Fatal("active link stayed open after Listener.Close()")
	}
	_ = p.Close()
}

func TestListenerSharesSeenTokensAcrossLinks(t *testing.T) {
	l, err := Listen("127.0.0.1:0", secret)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c1, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Close()
	c2, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()

	tok, err := signToken(Token{Addr: "198.51.100.7:1234", IssuedAt: time.Now().Unix(), Nonce: "shared-nonce"}, secret)
	if err != nil {
		t.Fatal(err)
	}
	writeOpen := func(c net.Conn, id uint64) error {
		var hdr [1 + 2*binary.MaxVarintLen64]byte
		n := binary.PutUvarint(hdr[:], uint64(1+uvarintLen(id)+len(tok)))
		hdr[n] = frameOpen
		n++
		n += binary.PutUvarint(hdr[n:], id)
		if _, err := c.Write(hdr[:n]); err != nil {
			return err
		}
		_, err := c.Write(tok)
		return err
	}
	if err := writeOpen(c1, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Accept(); err != nil {
		t.Fatal(err)
	}
	if err := writeOpen(c2, 1); err != nil {
		t.Fatal(err)
	}
	_ = c2.SetReadDeadline(time.Now().Add(2 * time.Second))
	var buf [1]byte
	if _, err := c2.Read(buf[:]); err == nil {
		t.Fatal("replayed token across second link was not closed")
	}
}

func TestPlayerSetReceiverOrderedUnderRace(t *testing.T) {
	sConn, cConn := net.Pipe()
	defer cConn.Close()
	link := newLink(sConn, secret, true)
	defer link.Close()

	p := newPlayer(link, 1, Token{})
	for i := range 5 {
		p.deliver([]byte{byte(i)})
	}

	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	var (
		mu       sync.Mutex
		got      []byte
		inFlight atomic.Int32
		overlap  atomic.Bool
	)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		p.SetReceiver(func(b []byte) {
			if inFlight.Add(1) > 1 {
				overlap.Store(true)
			}
			defer inFlight.Add(-1)
			if len(b) == 1 && b[0] == 0 {
				close(firstEntered)
				<-releaseFirst
			}
			mu.Lock()
			got = append(got, b[0])
			mu.Unlock()
		})
	}()

	<-firstEntered
	for i := 5; i < 10; i++ {
		p.deliver([]byte{byte(i)})
	}
	close(releaseFirst)
	wg.Wait()

	if overlap.Load() {
		t.Fatal("receiver was invoked concurrently")
	}
	want := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	if !bytes.Equal(got, want) {
		t.Fatalf("received order = %v, want %v", got, want)
	}
}

func TestListenerLinkCap(t *testing.T) {
	l, err := Listen("127.0.0.1:0", secret)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	conns := make([]net.Conn, 0, maxProxyLinks)
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()
	for range maxProxyLinks {
		c, err := net.Dial("tcp", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		l.mu.Lock()
		n := len(l.links)
		l.mu.Unlock()
		if n == maxProxyLinks {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("listener tracked %d links, want %d", n, maxProxyLinks)
		}
		time.Sleep(5 * time.Millisecond)
	}

	extra, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	_ = extra.SetReadDeadline(time.Now().Add(2 * time.Second))
	var buf [1]byte
	if _, err := extra.Read(buf[:]); err == nil {
		t.Fatal("connection over maxProxyLinks was not closed")
	}

	// Freeing one slot allows a new authenticated link.
	_ = conns[0].Close()
	conns = conns[1:]
	deadline = time.Now().Add(3 * time.Second)
	for {
		l.mu.Lock()
		n := len(l.links)
		l.mu.Unlock()
		if n < maxProxyLinks {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("listener still tracked %d links after closing one", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
	dialed, err := Dial(l.Addr().String(), secret)
	if err != nil {
		t.Fatal(err)
	}
	defer dialed.Close()
	if _, err := dialed.Open(Token{Addr: "192.0.2.9:1234"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Accept(); err != nil {
		t.Fatalf("accepted link after slot freed: %v", err)
	}
}

func TestUnauthenticatedLinkTimesOut(t *testing.T) {
	old := authTimeout.Swap(int64(50 * time.Millisecond))
	t.Cleanup(func() { authTimeout.Store(old) })

	l, err := Listen("127.0.0.1:0", secret)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	idle, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer idle.Close()
	_ = idle.SetReadDeadline(time.Now().Add(2 * time.Second))
	var buf [1]byte
	if _, err := idle.Read(buf[:]); err == nil {
		t.Fatal("unauthenticated idle link was not closed on authTimeout")
	}

	// An authenticated link clears its read deadline and stays open past authTimeout.
	dialed, err := Dial(l.Addr().String(), secret)
	if err != nil {
		t.Fatal(err)
	}
	defer dialed.Close()
	p, err := dialed.Open(Token{Addr: "192.0.2.10:1234"})
	if err != nil {
		t.Fatal(err)
	}
	sp, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := p.Send([]byte("still-open")); err != nil {
		t.Fatalf("authenticated link closed after authTimeout: %v", err)
	}
	_ = sp.SetReadDeadline(time.Now().Add(2 * time.Second))
	msg, err := sp.ReadMessage()
	if err != nil || string(msg) != "still-open" {
		t.Fatalf("ReadMessage = %q, %v; want still-open", msg, err)
	}
}

func TestPlayerQueuedBytesCapAndPanicIsolation(t *testing.T) {
	// Queueing more than maxQueuedBytes closes the player immediately.
	sConn, cConn := net.Pipe()
	defer cConn.Close()
	link := newLink(sConn, secret, true)
	defer link.Close()

	p := newPlayer(link, 1, Token{})
	chunk := make([]byte, 5<<20)
	for range 3 {
		p.deliver(chunk)
	}
	if p.closed.Load() {
		t.Fatal("player closed below maxQueuedBytes")
	}
	p.deliver(chunk) // 20 MiB > 16 MiB
	if !p.closed.Load() {
		t.Fatal("player stayed open above maxQueuedBytes")
	}

	// Panicking receiver closes only that player while sibling player keeps working.
	l, err := Listen("127.0.0.1:0", secret)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	dialed, err := Dial(l.Addr().String(), secret)
	if err != nil {
		t.Fatal(err)
	}
	defer dialed.Close()

	badClient, err := dialed.Open(Token{Identity: json.RawMessage(`"bad"`), Addr: "10.0.0.1:1000"})
	if err != nil {
		t.Fatal(err)
	}
	goodClient, err := dialed.Open(Token{Identity: json.RawMessage(`"good"`), Addr: "10.0.0.2:1000"})
	if err != nil {
		t.Fatal(err)
	}
	var badSrv, goodSrv *Player
	for range 2 {
		sp, err := l.Accept()
		if err != nil {
			t.Fatal(err)
		}
		if string(sp.Token().Identity) == `"bad"` {
			badSrv = sp
		} else {
			goodSrv = sp
		}
	}
	badSrv.OnClose(func(error) { panic("closer boom") })
	badSrv.SetReceiver(func([]byte) { panic("receiver boom") })
	if err := badClient.Send([]byte("trigger")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-badSrv.done:
	case <-time.After(3 * time.Second):
		t.Fatal("panicking receiver did not close bad player")
	}
	if err := goodClient.Send([]byte("still-alive")); err != nil {
		t.Fatal(err)
	}
	_ = goodSrv.SetReadDeadline(time.Now().Add(3 * time.Second))
	if msg, err := goodSrv.ReadMessage(); err != nil || string(msg) != "still-alive" {
		t.Fatalf("sibling player after panic: %q, %v", msg, err)
	}
}
