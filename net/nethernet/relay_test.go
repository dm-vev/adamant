package nethernet

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/stun"
	"github.com/dm-vev/adamant/net/turn"
)

// TestRelayPermissionsFollowConnections has connections opened over a
// signaling service hold the permissions of their peer's addresses on the
// relay: at most 8, of those of the offer and those its sender trickles
// for it; once it opens, only that of the address it uses, which another
// connection may hold too; none once it closed.
func TestRelayPermissionsFollowConnections(t *testing.T) {
	l := listen(t, ListenConfig{AllowAnonymous: true})
	// Without a relay, an offer over a signaling service holds nothing.
	d, err := parseDescription(idleOffer())
	if err != nil {
		t.Fatal(err)
	}
	d.candidates = []netip.AddrPort{netip.MustParseAddrPort("192.0.2.99:9")}
	if reply := l.answerSignal(Signal{Type: SignalOffer, ConnectionID: 99, NetworkID: "client", Data: encodeDescription(d)}); reply.Type != SignalAnswer {
		t.Fatalf("offer without a relay answered with %s %s", reply.Type, reply.Data)
	}
	expireAll(l)
	// A relay not allocated yet holds the permissions all the same.
	r := newRelay(l, turn.Config{Server: netip.MustParseAddrPort("127.0.0.1:3478")})
	l.relay.Store(r)
	held := func() map[netip.Addr]int {
		r.mu.Lock()
		defer r.mu.Unlock()
		return maps.Clone(r.held)
	}
	addr := func(i int) netip.Addr { return netip.AddrFrom4([4]byte{192, 0, 2, byte(i)}) }
	trickle := func(network string, id uint64, a netip.Addr) {
		l.permitCandidate(Signal{Type: SignalCandidate, ConnectionID: id, NetworkID: network,
			Data: "candidate:1 1 udp 2122260223 " + a.String() + " 9 typ host generation 0"})
	}
	loopback := netip.MustParseAddr("127.0.0.1")
	var answered map[netip.Addr]int
	join := func(id uint64) *Conn {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		signal := func(_ context.Context, offer string) (string, error) {
			d, err := parseDescription(offer)
			if err != nil {
				return "", err
			}
			for i := range 5 {
				d.candidates = append(d.candidates, netip.AddrPortFrom(addr(i), 9))
			}
			reply := l.answerSignal(Signal{Type: SignalOffer, ConnectionID: id, NetworkID: "client", Data: encodeDescription(d)})
			if reply.Type != SignalAnswer {
				return "", fmt.Errorf("offer answered with %s %s", reply.Type, reply.Data)
			}
			trickle("client", id, addr(10))
			trickle("stranger", id, addr(11))
			trickle("client", id+1, addr(12))
			trickle("client", id, addr(13))
			trickle("client", id, addr(14))
			answered = held()
			return reply.Data, nil
		}
		c, err := newDialer(t).dial(ctx, signal, loopback, netip.AddrPort{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return accept(t, l)
	}

	first := join(1)
	want := map[netip.Addr]int{loopback: 1, addr(10): 1, addr(13): 1}
	for i := range 5 {
		want[addr(i)] = 1
	}
	if !maps.Equal(answered, want) {
		t.Fatalf("held while the connection opened %v, want %v", answered, want)
	}
	if got := held(); !maps.Equal(got, map[netip.Addr]int{loopback: 1}) {
		t.Fatalf("held once the connection opened %v, want only the address it uses", got)
	}
	// One trickled once the connection opened is dropped.
	trickle("client", 1, addr(30))
	if got := held(); !maps.Equal(got, map[netip.Addr]int{loopback: 1}) {
		t.Fatalf("held after a candidate trickled for an open connection %v", got)
	}
	second := join(3)
	if got := held(); !maps.Equal(got, map[netip.Addr]int{loopback: 2}) {
		t.Fatalf("held by two connections %v", got)
	}
	first.abort(net.ErrClosed)
	if got := held(); !maps.Equal(got, map[netip.Addr]int{loopback: 1}) {
		t.Fatalf("held once one of two connections closed %v", got)
	}
	second.abort(net.ErrClosed)
	// A candidate trickled for a connection that closed is dropped.
	trickle("client", 3, addr(20))
	if got := held(); len(got) != 0 {
		t.Fatalf("held once the connections closed %v", got)
	}
	l.mu.Lock()
	signals := len(l.signals)
	l.mu.Unlock()
	if signals != 0 {
		t.Fatalf("%d offers over signaling still noted once their connections closed", signals)
	}
}

// TestRelayPermitsPeerAddresses holds permissions only for addresses a
// peer may send from through the relay: not an invalid or unspecified
// one, nor loopback unless the TURN server is on loopback too.
func TestRelayPermitsPeerAddresses(t *testing.T) {
	l := listen(t, ListenConfig{})
	r := newRelay(l, turn.Config{Server: netip.MustParseAddrPort("192.0.2.1:3478")})
	t.Cleanup(r.close)
	c := &Conn{}
	for _, a := range []netip.Addr{{}, netip.IPv4Unspecified(), netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::ffff:198.51.100.1")} {
		r.hold(c, a)
	}
	r.mu.Lock()
	held := maps.Clone(r.held)
	r.mu.Unlock()
	if !maps.Equal(held, map[netip.Addr]int{netip.MustParseAddr("198.51.100.1"): 1}) {
		t.Fatalf("held %v", held)
	}
}

// TestRelayNotMade returns why Relay made no relay, leaving the listener
// without one: the TURN server refused the allocation, the context ended
// before the server answered, or the listener closed.
func TestRelayNotMade(t *testing.T) {
	l := listen(t, ListenConfig{})
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	cfg := turn.Config{Server: server.LocalAddr().(*net.UDPAddr).AddrPort()}
	refused := make(chan struct{})
	go func() {
		// The server refuses the first request, an Allocate, and answers
		// no other.
		defer close(refused)
		buf := make([]byte, 1500)
		n, from, err := server.ReadFromUDPAddrPort(buf)
		var m stun.Message
		if err != nil || stun.Parse(buf[:n], &m) != nil {
			return
		}
		b := stun.NewBuilder(nil, 0x0113, m.Transaction)
		b.AddErrorCode(403, "Forbidden")
		_, _ = server.WriteToUDPAddrPort(b.Bytes(), from)
	}()
	none := func(what string, err error, want error) {
		t.Helper()
		if !errors.Is(err, want) || l.RelayDone() != nil || l.RelayErr() != nil {
			t.Fatalf("%s: Relay returned %v, want %v; RelayDone %v, RelayErr %v", what, err, want, l.RelayDone(), l.RelayErr())
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = l.Relay(ctx, cfg)
	<-refused
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("refused allocation: Relay returned %v", err)
	}
	none("refused allocation", nil, nil)
	short, cancelShort := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelShort()
	none("server silent", l.Relay(short, cfg), context.DeadlineExceeded)
	_ = l.Close()
	if err := l.Relay(ctx, cfg); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("closed listener: Relay returned %v", err)
	}
}

// relayedConn is a connection opening, answered over a signaling service,
// with the checks of its peer, and one nominating the address it comes
// from.
type relayedConn struct {
	c          *Conn
	check      func(proved bool) []byte
	nomination []byte
}

// openRelayed has l answer an offer over a signaling service with the
// connection ID id.
func openRelayed(t *testing.T, l *Listener, id uint64) relayedConn {
	t.Helper()
	answerSDP, _, err := l.answer(idleOffer(), nil, nil, &signalKey{"client", id}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	answer, err := parseDescription(answerSDP)
	if err != nil {
		t.Fatal(err)
	}
	l.mu.Lock()
	c := l.signals[signalKey{"client", id}]
	l.mu.Unlock()
	username := answer.ufrag + ":abcd"
	return relayedConn{c: c, check: func(proved bool) []byte {
		pwd := "not the password of the connection"
		if proved {
			pwd = answer.pwd
		}
		return bindingRequest(username, pwd, false)
	}, nomination: bindingRequest(username, answer.pwd, true)}
}

// TestRelayPermissionFollowsMove has ICE move an open connection, whose
// client went quiet, to an address reached through the relay, of another
// IP than the permission it holds: it holds that of the new address alone.
// Moved back by DTLS from the client, reached directly, it holds none, nor
// once it closed. A connection that opens through the relay from an
// address its offer did not name holds the permission of that address.
func TestRelayPermissionFollowsMove(t *testing.T) {
	// The socket of the listener hands a datagram RFC 7983 leaves to
	// others to Datagram once it dispatched those it read before.
	barrier := make(chan struct{}, 1)
	l := listen(t, ListenConfig{AllowAnonymous: true, Datagram: func([]byte, netip.AddrPort, func([]byte)) { barrier <- struct{}{} }})
	r := newRelay(l, turn.Config{Server: netip.MustParseAddrPort("127.0.0.1:3478")})
	l.relay.Store(r)
	held := func() map[netip.Addr]int {
		r.mu.Lock()
		defer r.mu.Unlock()
		return maps.Clone(r.held)
	}
	var nomination []byte
	signal := func(_ context.Context, offerSDP string) (string, error) {
		offer, err := parseDescription(offerSDP)
		if err != nil {
			return "", err
		}
		reply := l.answerSignal(Signal{Type: SignalOffer, ConnectionID: 1, NetworkID: "client", Data: offerSDP})
		answer, err := parseDescription(reply.Data)
		if err != nil {
			return "", fmt.Errorf("offer answered with %s %s", reply.Type, reply.Data)
		}
		nomination = bindingRequest(answer.ufrag+":"+offer.ufrag, answer.pwd, true)
		return reply.Data, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cli, err := newDialer(t).dial(ctx, signal, netip.MustParseAddr("127.0.0.1"), netip.AddrPort{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cli.Close() })
	srv := accept(t, l)
	direct := srv.Stats().Remote
	if got := held(); !maps.Equal(got, map[netip.Addr]int{direct.Addr(): 1}) {
		t.Fatalf("held once the connection opened %v, want that of %v", got, direct)
	}
	// The client sends nothing from its address, as one whose network went
	// away.
	cli.mu.Lock()
	out, outBatch := cli.out, cli.outBatch
	cli.out, cli.outBatch = func([]byte, netip.AddrPort) {}, nil
	cli.mu.Unlock()
	// What the client sent before, as the SCTP packets that end its
	// opening, would move the connection back once they reach the
	// listener: it is past them once the socket read a datagram sent after.
	out([]byte{192}, cli.Stats().Remote)
	select {
	case <-barrier:
	case <-ctx.Done():
		t.Fatal("the listener did not read what the client sent last")
	}
	var msg stun.Message
	relayed := netip.MustParseAddrPort("192.0.2.7:5000")
	l.dispatch(nomination, relayed, r, &msg)
	if srv.Stats().Remote != relayed {
		t.Fatalf("ICE did not move the connection to %v", relayed)
	}
	if got := held(); !maps.Equal(got, map[netip.Addr]int{relayed.Addr(): 1}) {
		t.Fatalf("held once ICE moved the connection through the relay %v, want that of %v alone", got, relayed)
	}
	cli.mu.Lock()
	cli.out, cli.outBatch = out, outBatch
	cli.mu.Unlock()
	if err := cli.Send([]byte("from the first address")); err != nil {
		t.Fatal(err)
	}
	if got := read(t, srv); string(got) != "from the first address" || srv.Stats().Remote != direct {
		t.Fatalf("read %q; the connection is at %v, not back at %v", got, srv.Stats().Remote, direct)
	}
	if got := held(); len(got) != 0 {
		t.Fatalf("held once DTLS moved the connection to an address reached directly %v", got)
	}
	srv.abort(net.ErrClosed)
	if got := held(); len(got) != 0 {
		t.Fatalf("held once the connection closed %v", got)
	}

	opening := openRelayed(t, l, 2)
	peer := netip.MustParseAddrPort("192.0.2.8:5000")
	l.dispatch(opening.nomination, peer, r, &msg)
	opening.c.mu.Lock()
	l.ready(opening.c)
	opening.c.release()
	if got := held(); !maps.Equal(got, map[netip.Addr]int{peer.Addr(): 1}) {
		t.Fatalf("held once a connection opened through the relay %v, want that of %v", got, peer)
	}
	opening.c.abort(net.ErrClosed)
}

// TestRelayRoutes routes what goes to a peer through the relay once a
// check that came through it proved the connection, until the connection
// closes; a check that proves nothing makes no route nor undoes one, and
// one that came directly makes none. A peer heard directly is routed
// through the relay again by its next check through it, and the route of
// an address another connection proved since stays as the first closes.
func TestRelayRoutes(t *testing.T) {
	l := listen(t, ListenConfig{AllowAnonymous: true})
	r := newRelay(l, turn.Config{Server: netip.MustParseAddrPort("127.0.0.1:3478")})
	l.relay.Store(r)
	first, second := openRelayed(t, l, 1), openRelayed(t, l, 2)
	peer, direct := netip.MustParseAddrPort("192.0.2.1:5000"), netip.MustParseAddrPort("192.0.2.2:5000")
	var msg stun.Message
	l.dispatch(first.check(false), peer, r, &msg)
	if l.Relayed(peer) {
		t.Fatal("a check that proved nothing made a route")
	}
	l.dispatch(first.check(true), peer, r, &msg)
	if !l.Relayed(peer) {
		t.Fatal("a check that proved the connection made no route")
	}
	l.dispatch(first.check(false), peer, r, &msg)
	if !l.Relayed(peer) {
		t.Fatal("a check that proved nothing undid a route")
	}
	l.dispatch(first.check(true), direct, nil, &msg)
	if l.Relayed(direct) {
		t.Fatal("a check that came directly made a route")
	}
	r.heardDirect(peer)
	if l.Relayed(peer) {
		t.Fatal("a peer heard directly still routed through the relay")
	}
	l.dispatch(first.check(true), peer, r, &msg)
	if !l.Relayed(peer) {
		t.Fatal("a check through the relay of a peer heard directly made no route")
	}
	l.dispatch(second.check(true), peer, r, &msg)
	first.c.abort(net.ErrClosed)
	if !l.Relayed(peer) {
		t.Fatal("the route of an address another connection proved went with the first")
	}
	second.c.abort(net.ErrClosed)
	if l.Relayed(peer) {
		t.Fatal("the route of a connection that closed kept")
	}
}

func TestRelayUnauthenticatedDirectDoesNotUnroute(t *testing.T) {
	l := listen(t, ListenConfig{AllowAnonymous: true})
	r := newRelay(l, turn.Config{Server: netip.MustParseAddrPort("127.0.0.1:3478")})
	l.relay.Store(r)
	opening := openRelayed(t, l, 1)
	peer := netip.MustParseAddrPort("192.0.2.9:5000")
	var msg stun.Message
	l.dispatch(opening.check(true), peer, r, &msg)
	if !l.Relayed(peer) {
		t.Fatal("relayed peer not routed")
	}
	// Spoofed unauthenticated garbage and bad STUN check with via == nil.
	l.dispatch([]byte{25, 1, 2, 3, 4}, peer, nil, &msg)
	l.dispatch(opening.check(false), peer, nil, &msg)
	if !l.Relayed(peer) {
		t.Fatal("unauthenticated direct datagram unrouted relayed peer")
	}
	// Valid authenticated STUN check with via == nil unroutes.
	l.dispatch(opening.check(true), peer, nil, &msg)
	if l.Relayed(peer) {
		t.Fatal("authenticated direct STUN check did not unroute relayed peer")
	}
	opening.c.abort(net.ErrClosed)
}

func TestRelayBlocksPrivateLinkLocalMulticastAndOrphanCandidates(t *testing.T) {
	l := listen(t, ListenConfig{AllowAnonymous: true})
	r := newRelay(l, turn.Config{Server: netip.MustParseAddrPort("192.0.2.1:3478")})
	t.Cleanup(r.close)
	c := &Conn{}
	blocked := []netip.Addr{
		netip.MustParseAddr("10.0.0.1"),
		netip.MustParseAddr("172.16.0.1"),
		netip.MustParseAddr("192.168.1.1"),
		netip.MustParseAddr("169.254.1.1"),
		netip.MustParseAddr("224.0.0.1"),
		netip.MustParseAddr("ff02::1"),
		netip.MustParseAddr("fe80::1"),
		netip.MustParseAddr("fc00::1"),
		netip.MustParseAddr("127.0.0.1"),
	}
	for _, a := range blocked {
		r.hold(c, a)
	}
	r.mu.Lock()
	heldLen := len(r.held)
	r.mu.Unlock()
	if heldLen != 0 {
		t.Fatalf("relay permitted blocked addresses: %d held", heldLen)
	}

	// Orphan SignalCandidate arriving before SignalOffer is applied when signaled.
	rLoop := newRelay(l, turn.Config{Server: netip.MustParseAddrPort("127.0.0.1:3478")})
	t.Cleanup(rLoop.close)
	l.relay.Store(rLoop)
	candIP := netip.MustParseAddr("198.51.100.77")
	l.permitCandidate(Signal{
		Type:         SignalCandidate,
		ConnectionID: 777,
		NetworkID:    "net-orphan",
		Data:         "candidate:1 1 udp 2122260223 " + candIP.String() + " 9 typ host generation 0",
	})
	reply := l.answerSignalWithRelay(Signal{Type: SignalOffer, ConnectionID: 777, NetworkID: "net-orphan", Data: idleOffer()}, true)
	if reply.Type != SignalAnswer {
		t.Fatalf("answer failed: %+v", reply)
	}
	rLoop.mu.Lock()
	count := rLoop.held[candIP]
	rLoop.mu.Unlock()
	if count != 1 {
		t.Fatalf("orphan candidate %v not applied on signaled: count=%d", candIP, count)
	}

	// LocalSignaling offer does not grant TURN permissions.
	lanIP := netip.MustParseAddr("203.0.113.55")
	d, err := parseDescription(idleOffer())
	if err != nil {
		t.Fatal(err)
	}
	d.candidates = []netip.AddrPort{netip.AddrPortFrom(lanIP, 9)}
	lanReply := l.answerSignalWithRelay(Signal{Type: SignalOffer, ConnectionID: 778, NetworkID: "lan-peer", Data: encodeDescription(d)}, false)
	if lanReply.Type != SignalAnswer {
		t.Fatalf("local answer failed: %+v", lanReply)
	}
	rLoop.mu.Lock()
	lanCount := rLoop.held[lanIP]
	rLoop.mu.Unlock()
	if lanCount != 0 {
		t.Fatalf("local offer granted TURN permission for %v: count=%d", lanIP, lanCount)
	}
	expireAll(l)
}

func TestAnswerIdentityRejectsStrippedIdentity(t *testing.T) {
	d, err := parseDescription(idleOffer())
	if err != nil {
		t.Fatal(err)
	}
	d.identity = ""
	if _, err := answerIdentity(d, time.Now()); err == nil {
		t.Fatal("answerIdentity accepted stripped a=identity")
	}
}

func TestRelayFireResetsNextAndReschedules(t *testing.T) {
	l := listen(t, ListenConfig{})
	r := newRelay(l, turn.Config{Server: netip.MustParseAddrPort("127.0.0.1:3478")})
	t.Cleanup(r.close)

	r.mu.Lock()
	r.alive = time.Now().Add(-keepaliveInterval / 2)
	sameAt := r.alive.Add(keepaliveInterval)
	r.next = sameAt
	// Simulate a timer that has already fired (stopped/expired).
	r.timer = time.NewTimer(0)
	<-r.timer.C
	r.mu.Unlock()

	r.fire()

	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.timer.Stop() {
		t.Fatal("fire() did not re-arm timer when next matched scheduled keepalive")
	}
	if !r.next.Equal(sameAt) {
		t.Fatalf("next = %v, want %v", r.next, sameAt)
	}
}

func TestUnauthenticatedDTLSRecordDoesNotRefreshAlive(t *testing.T) {
	l := listen(t, ListenConfig{AllowAnonymous: true})
	d := newDialer(t)
	cli := dial(t, d, l)
	srv := accept(t, l)
	srv.mu.Lock()
	before := srv.dtls.Accepted()
	remote := srv.remote
	srv.mu.Unlock()
	// Corrupt DTLS epoch-1 ciphertext/tag from validated peer address.
	bad := append([]byte{23, 0xfe, 0xfd, 0, 1, 0, 0, 0, 0, 0, 99, 0, 24}, make([]byte, 24)...)
	srv.handleDatagram(bad, remote, time.Now())
	srv.mu.Lock()
	after := srv.dtls.Accepted()
	srv.mu.Unlock()
	if after != before {
		t.Fatalf("unauthenticated DTLS record incremented Accepted from %d to %d", before, after)
	}
	if err := cli.Send([]byte("still alive")); err != nil {
		t.Fatal(err)
	}
	if got := read(t, srv); string(got) != "still alive" {
		t.Fatalf("got %q", got)
	}
}
