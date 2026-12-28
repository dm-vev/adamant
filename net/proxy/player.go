package proxy

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// maxQueued and maxQueuedBytes bound the batches queued for a player that reads none.
const (
	maxQueued      = 1024
	maxQueuedBytes = 16 << 20
)

// maxProxyLinks bounds the concurrent proxy links accepted by a Listener.
const maxProxyLinks = 64

// Player is a player on a link: its batches go over the link framed with
// its ID. It is a bedrock.MessageConn, and hands the batches it receives
// to a receiver as a NetherNet connection does.
type Player struct {
	l     *Link
	id    uint64
	token Token

	closed atomic.Bool

	mu          sync.Mutex
	queue       [][]byte
	head        int
	queuedBytes int
	readable    chan struct{}
	receiver    func([]byte)
	delivering  bool
	closer      func(error)
	err         error
	deadline    time.Time
	done        chan struct{}
}

func newPlayer(l *Link, id uint64, t Token) *Player {
	return &Player{l: l, id: id, token: t, readable: make(chan struct{}, 1), done: make(chan struct{})}
}

// ID returns the ID of the player on its link.
func (p *Player) ID() uint64 { return p.id }

// Token returns what the proxy told of the player.
func (p *Player) Token() Token { return p.token }

// deliver hands a batch to the receiver or queues it.
func (p *Player) deliver(b []byte) {
	p.mu.Lock()
	if p.err != nil {
		p.mu.Unlock()
		return
	}
	if p.receiver == nil || p.delivering {
		if len(p.queue)-p.head >= maxQueued || p.queuedBytes+len(b) > maxQueuedBytes {
			p.mu.Unlock()
			p.closeAsync("too many batches queued")
			return
		}
		notify := p.receiver == nil
		p.queue = append(p.queue, b)
		p.queuedBytes += len(b)
		p.mu.Unlock()
		if notify {
			select {
			case p.readable <- struct{}{}:
			default:
			}
		}
		return
	}
	recv := p.receiver
	p.delivering = true
	p.mu.Unlock()
	if !p.invokeReceiver(recv, b) {
		return
	}
	p.drain()
}

func (p *Player) invokeReceiver(recv func([]byte), b []byte) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			p.mu.Lock()
			p.delivering = false
			p.mu.Unlock()
			p.closeAsync("receiver panic")
			ok = false
		}
	}()
	recv(b)
	return true
}

func callCloser(closer func(error), err error) {
	defer func() { _ = recover() }()
	closer(err)
}

// drain delivers queued batches in FIFO order while p.delivering is true.
func (p *Player) drain() {
	for {
		p.mu.Lock()
		if p.head >= len(p.queue) || p.receiver == nil {
			p.delivering = false
			p.mu.Unlock()
			return
		}
		recv := p.receiver
		b := p.queue[p.head]
		p.queue[p.head] = nil
		p.head++
		p.queuedBytes -= len(b)
		if p.head == len(p.queue) {
			p.queue, p.head = p.queue[:0], 0
		}
		p.mu.Unlock()
		if !p.invokeReceiver(recv, b) {
			return
		}
	}
}

// ReadMessage returns the next batch the other end sent.
func (p *Player) ReadMessage() ([]byte, error) {
	var (
		timer *time.Timer
		armed time.Time
	)
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		p.mu.Lock()
		if p.head < len(p.queue) {
			b := p.queue[p.head]
			p.queue[p.head] = nil
			p.head++
			p.queuedBytes -= len(b)
			if p.head == len(p.queue) {
				p.queue, p.head = p.queue[:0], 0
			}
			p.mu.Unlock()
			return b, nil
		}
		err, deadline := p.err, p.deadline
		p.mu.Unlock()
		if err != nil {
			return nil, err
		}
		var expired <-chan time.Time
		if !deadline.IsZero() {
			d := time.Until(deadline)
			if d <= 0 {
				return nil, os.ErrDeadlineExceeded
			}
			if timer == nil {
				timer = time.NewTimer(d)
			} else if !deadline.Equal(armed) {
				timer.Reset(d)
			}
			armed, expired = deadline, timer.C
		}
		select {
		case <-p.readable:
		case <-p.done:
		case <-expired:
		}
	}
}

// Send sends a batch to the other end.
func (p *Player) Send(b []byte) error {
	if p.closed.Load() {
		p.mu.Lock()
		err := p.err
		p.mu.Unlock()
		return err
	}
	return p.l.write(frameBatch, p.id, b)
}

// SetReceiver hands the batches received from now on to recv, the queued
// ones first, on the goroutine of the link. recv must not block.
func (p *Player) SetReceiver(recv func([]byte)) {
	p.mu.Lock()
	p.receiver = recv
	if recv == nil || p.delivering || p.head >= len(p.queue) {
		p.mu.Unlock()
		return
	}
	p.delivering = true
	p.mu.Unlock()
	p.drain()
}

// OnClose has f called once the player closed, at once if it did.
func (p *Player) OnClose(f func(error)) {
	p.mu.Lock()
	err := p.err
	if err == nil {
		p.closer = f
	}
	p.mu.Unlock()
	if err != nil && f != nil {
		callCloser(f, err)
	}
}

// SetReadDeadline sets the deadline of ReadMessage.
func (p *Player) SetReadDeadline(t time.Time) error {
	p.mu.Lock()
	p.deadline = t
	p.mu.Unlock()
	select {
	case p.readable <- struct{}{}:
	default:
	}
	return nil
}

// RemoteAddr returns the address the player connected to the proxy from.
func (p *Player) RemoteAddr() net.Addr {
	if ap, err := netip.ParseAddrPort(p.token.Addr); err == nil {
		return net.UDPAddrFromAddrPort(ap)
	}
	return &net.UDPAddr{}
}

// Close closes the player and tells the other end.
func (p *Player) Close() error {
	p.close("closed")
	return nil
}

func (p *Player) close(reason string) {
	if p.end(ErrClosed, true) {
		p.l.forget(p.id)
		_ = p.l.write(frameClose, p.id, []byte(reason))
	}
}

func (p *Player) closeAsync(reason string) {
	if p.end(ErrClosed, true) {
		p.l.forget(p.id)
		p.l.queueClose(p.id, reason)
	}
}

// end closes the player for err and reports whether it was open. The
// batches queued are dropped if drop is set, as a player closed here reads
// no more, and read before err otherwise: those the other end sent before
// it closed the player still reach it.
func (p *Player) end(err error, drop bool) bool {
	p.mu.Lock()
	if p.err != nil {
		p.mu.Unlock()
		return false
	}
	p.err = err
	p.closed.Store(true)
	closer := p.closer
	if drop {
		clear(p.queue[p.head:])
		p.queue, p.head, p.queuedBytes = nil, 0, 0
	}
	close(p.done)
	p.mu.Unlock()
	if closer != nil {
		callCloser(closer, err)
	}
	return true
}

// Listener accepts links of proxies on a TCP address and their players.
type Listener struct {
	ln         net.Listener
	secret     []byte
	players    chan *Player
	seenTokens *tokenCache
	done       chan struct{}
	once       sync.Once

	mu     sync.Mutex
	closed bool
	links  map[*Link]struct{}
}

// Listen listens for proxies on addr. secret is shared with them; the
// address should be one only they reach.
func Listen(addr string, secret []byte) (*Listener, error) {
	if len(secret) < 16 {
		return nil, errShortSecret
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	l := &Listener{
		ln:         ln,
		secret:     secret,
		players:    make(chan *Player, 64),
		seenTokens: newTokenCache(),
		done:       make(chan struct{}),
		links:      make(map[*Link]struct{}),
	}
	go l.serve()
	return l, nil
}

func (l *Listener) serve() {
	defer func() {
		if r := recover(); r != nil {
			_ = l.Close()
		}
	}()
	var delay time.Duration
	for {
		conn, err := l.ln.Accept()
		if err != nil {
			select {
			case <-l.done:
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				_ = l.Close()
				return
			}
			if delay == 0 {
				delay = 5 * time.Millisecond
			} else {
				delay = min(delay*2, 100*time.Millisecond)
			}
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-l.done:
				timer.Stop()
				return
			}
			continue
		}
		delay = 0
		l.mu.Lock()
		if l.closed {
			l.mu.Unlock()
			_ = conn.Close()
			return
		}
		if len(l.links) >= maxProxyLinks {
			l.mu.Unlock()
			_ = conn.Close()
			continue
		}
		link := newLinkWithTokens(conn, l.secret, true, l.seenTokens)
		l.links[link] = struct{}{}
		l.mu.Unlock()
		go func() {
			defer func() {
				_ = recover()
				l.mu.Lock()
				delete(l.links, link)
				l.mu.Unlock()
				_ = link.Close()
			}()
			for {
				p, err := link.Accept()
				if err != nil {
					return
				}
				select {
				case l.players <- p:
				case <-l.done:
					_ = p.Close()
					return
				}
			}
		}()
	}
}

// Accept returns the next player a proxy opened.
func (l *Listener) Accept() (*Player, error) {
	select {
	case p := <-l.players:
		return p, nil
	case <-l.done:
		return nil, ErrClosed
	}
}

// Addr returns the address of the listener.
func (l *Listener) Addr() net.Addr { return l.ln.Addr() }

// Close stops accepting proxies and closes all active links.
func (l *Listener) Close() error {
	l.once.Do(func() {
		l.mu.Lock()
		l.closed = true
		links := make([]*Link, 0, len(l.links))
		for link := range l.links {
			links = append(links, link)
		}
		l.links = nil
		l.mu.Unlock()
		close(l.done)
		_ = l.ln.Close()
		for _, link := range links {
			_ = link.Close()
		}
	})
	return nil
}
