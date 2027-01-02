package java

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"
)

// States a handshake picks.
const (
	stateStatus   = 1
	stateLogin    = 2
	stateTransfer = 3
)

// StatusPlayer is a player entry shown in the hover list of a server status.
type StatusPlayer struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

// Status is what a server list shows of a server.
type Status struct {
	// Name is the version of the game the server names, as "Adamant".
	Name string
	// Protocol is the protocol of the server; zero answers each client
	// with its own, so that every version lists the server as one it may
	// join.
	Protocol int32
	// SupportedProtocols lists protocol numbers Accepted by the server; when
	// a client's handshake protocol is in SupportedProtocols and Protocol != 0,
	// serveStatus replies with the client's protocol instead of Protocol.
	SupportedProtocols []int32
	// Description is the message of the day.
	Description string
	// Online and Max count the players.
	Online, Max int
	// Sample optionally lists online players shown when hovering the player count.
	Sample []StatusPlayer
	// Favicon is an optional base64-encoded 64×64 PNG data URI
	// ("data:image/png;base64,...").
	Favicon string
}

// Login is a client that started to log in: its name and UUID as it named
// them, the handshake target it dialled, and its connection at the start of login.
type Login struct {
	Name     string
	UUID     [16]byte
	Protocol int32
	Host     string
	Port     uint16
	Transfer bool
	Conn     *Conn
	release  func()
}

// Release frees the listener's per-IP and global handshake slots once login
// finishes. It is safe to call multiple times, and closing Login.Conn also
// releases the slots automatically.
func (l *Login) Release() {
	if l.release != nil {
		l.release()
	}
}

type releaseConn struct {
	net.Conn
	release func()
}

func (c *releaseConn) Close() error {
	c.release()
	return c.Conn.Close()
}

// Disconnect ends a login with a message.
func (l *Login) Disconnect(message string) error {
	text, _ := json.Marshal(map[string]string{"text": message})
	err := l.Conn.WritePacket(0x00, AppendString(nil, string(text)))
	_ = l.Conn.Close()
	return err
}

// Listener accepts Java connections: it answers status requests itself and
// hands logins to Accept.
type Listener struct {
	ln     net.Listener
	status func() Status
	logins chan *Login
	// handshakes holds a slot for each connection in its handshake.
	handshakes     chan struct{}
	ipMu           sync.Mutex
	handshakesByIP map[string]int
	mu             sync.Mutex
	closed         bool
	done           chan struct{}
	once           sync.Once
}

const (
	// maxHandshakes bounds the connections in their handshake at once, so that
	// connections that send little hold no more than that.
	maxHandshakes = 1024
	// maxHandshakesPerIP bounds concurrent handshakes from a single remote IP.
	maxHandshakesPerIP = 16
	// maxHandshakePacket bounds pre-authentication handshake/status/login packets.
	maxHandshakePacket = 4096
)

// Listen listens on a TCP address; status gives the status asked for.
func Listen(addr string, status func() Status) (*Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	l := &Listener{
		ln:             ln,
		status:         status,
		logins:         make(chan *Login, 16),
		handshakes:     make(chan struct{}, maxHandshakes),
		handshakesByIP: make(map[string]int),
		done:           make(chan struct{}),
	}
	go l.serve()
	return l, nil
}

// Addr returns the address of the listener.
func (l *Listener) Addr() net.Addr { return l.ln.Addr() }

// Accept returns the next login.
func (l *Listener) Accept() (*Login, error) {
	select {
	case login := <-l.logins:
		_ = login.Conn.SetDeadline(time.Time{})
		return login, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// Close stops the listener and closes any unaccepted queued logins.
func (l *Listener) Close() error {
	l.once.Do(func() {
		l.mu.Lock()
		l.closed = true
		close(l.done)
		_ = l.ln.Close()
		for {
			select {
			case lg := <-l.logins:
				_ = lg.Conn.Close()
			default:
				l.mu.Unlock()
				return
			}
		}
	})
	return nil
}

func remoteIP(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	s := addr.String()
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	ip, err := netip.ParseAddr(s)
	if err != nil {
		return s
	}
	ip = ip.Unmap()
	if ip.Is4() {
		p, _ := ip.Prefix(32)
		return p.String()
	}
	p, _ := ip.WithZone("").Prefix(64)
	return p.String()
}

func (l *Listener) acquireIP(ip string) bool {
	l.ipMu.Lock()
	defer l.ipMu.Unlock()
	if l.handshakesByIP[ip] >= maxHandshakesPerIP {
		return false
	}
	l.handshakesByIP[ip]++
	return true
}

func (l *Listener) releaseIP(ip string) {
	l.ipMu.Lock()
	if n := l.handshakesByIP[ip]; n <= 1 {
		delete(l.handshakesByIP, ip)
	} else {
		l.handshakesByIP[ip] = n - 1
	}
	l.ipMu.Unlock()
}

func (l *Listener) serve() {
	defer func() {
		if r := recover(); r != nil {
			_ = l.Close()
		}
	}()
	var delay time.Duration
	for {
		c, err := l.ln.Accept()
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
		select {
		case l.handshakes <- struct{}{}:
			ip := remoteIP(c.RemoteAddr())
			if !l.acquireIP(ip) {
				<-l.handshakes
				_ = c.Close()
				continue
			}
			go func() {
				var once sync.Once
				release := func() {
					once.Do(func() {
						l.releaseIP(ip)
						<-l.handshakes
					})
				}
				defer func() {
					if r := recover(); r != nil {
						_ = c.Close()
						release()
					}
				}()
				rc := &releaseConn{Conn: c, release: release}
				if !l.handle(rc, release) {
					release()
				}
			}()
		default:
			_ = c.Close()
		}
	}
}

// handshakeTimeout bounds the handshake and a status exchange.
const handshakeTimeout = 10 * time.Second

// handle reads the handshake of a connection and serves its state. It reports
// whether ownership of the connection (and its handshake slot release) was
// transferred to l.logins.
func (l *Listener) handle(nc net.Conn, release func()) bool {
	_ = nc.SetDeadline(time.Now().Add(handshakeTimeout))
	c := NewConn(nc)
	c.SetMaxUncompressedPacket(maxC2SUncompressedPacket)
	id, fields, err := c.ReadPacketMax(maxHandshakePacket)
	if err != nil || id != 0x00 {
		_ = c.Close()
		return false
	}
	r := NewReader(fields)
	protocol := r.VarInt()
	host := r.StringMax(255)
	port := r.Uint16()
	next := r.VarInt()
	if r.Err() != nil || r.Len() != 0 {
		_ = c.Close()
		return false
	}
	switch next {
	case stateStatus:
		_ = l.serveStatus(c, protocol)
		_ = c.Close()
		return false
	case stateLogin, stateTransfer:
		id, fields, err := c.ReadPacketMax(maxHandshakePacket)
		if err != nil || id != 0x00 {
			_ = c.Close()
			return false
		}
		r := NewReader(fields)
		name := r.StringMax(16)
		uuid := r.UUID()
		if r.Err() != nil || r.Len() != 0 || name == "" || len(name) > 16 {
			_ = c.Close()
			return false
		}
		login := &Login{
			Name:     name,
			UUID:     uuid,
			Protocol: protocol,
			Host:     host,
			Port:     port,
			Transfer: next == stateTransfer,
			Conn:     c,
			release:  release,
		}
		l.mu.Lock()
		if l.closed {
			l.mu.Unlock()
			_ = c.Close()
			return false
		}
		select {
		case l.logins <- login:
			l.mu.Unlock()
			return true
		default:
			l.mu.Unlock()
			_ = (&Login{Conn: c}).Disconnect("The server is busy.")
			return false
		}
	default:
		_ = c.Close()
		return false
	}
}

// serveStatus answers a status request and a ping.
func (l *Listener) serveStatus(c *Conn, protocol int32) error {
	for range 2 {
		id, fields, err := c.ReadPacketMax(maxHandshakePacket)
		if err != nil {
			return err
		}
		switch id {
		case 0x00:
			var st Status
			if l.status != nil {
				st = l.status()
			}
			if st.Protocol != 0 && !slices.Contains(st.SupportedProtocols, protocol) {
				protocol = st.Protocol
			}
			players := map[string]any{"max": st.Max, "online": st.Online}
			if len(st.Sample) > 0 {
				players["sample"] = st.Sample
			}
			resp := map[string]any{
				"version":     map[string]any{"name": st.Name, "protocol": protocol},
				"players":     players,
				"description": map[string]any{"text": st.Description},
			}
			if st.Favicon != "" {
				resp["favicon"] = st.Favicon
			}
			b, err := json.Marshal(resp)
			if err != nil {
				return err
			}
			if utf16Len(string(b)) > 32767 && st.Favicon != "" {
				delete(resp, "favicon")
				b, err = json.Marshal(resp)
				if err != nil {
					return err
				}
			}
			if err := c.WritePacket(0x00, AppendString(nil, string(b))); err != nil {
				return err
			}
		case 0x01:
			if len(fields) != 8 {
				return errors.New("java: malformed ping")
			}
			return c.WritePacket(0x01, fields)
		default:
			return errors.New("java: unknown status packet")
		}
	}
	return nil
}

// QueryStatus asks a Java server at addr for its status, as a server list
// does, and returns the status JSON and the round trip of the ping.
func QueryStatus(addr string, timeout time.Duration) ([]byte, time.Duration, error) {
	nc, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return nil, 0, err
	}
	defer nc.Close()
	_ = nc.SetDeadline(time.Now().Add(timeout))
	c := NewConn(nc)
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var resolver net.Resolver
	port, err := resolver.LookupPort(ctx, "tcp", portStr)
	if err != nil {
		return nil, 0, err
	}
	hs := AppendVarInt(nil, -1)
	hs = AppendString(hs, host)
	hs = append(hs, byte(port>>8), byte(port))
	hs = AppendVarInt(hs, stateStatus)
	if err := c.WritePacket(0x00, hs); err != nil {
		return nil, 0, err
	}
	if err := c.WritePacket(0x00, nil); err != nil {
		return nil, 0, err
	}
	id, fields, err := c.ReadPacket()
	if err != nil {
		return nil, 0, fmtErr("status", err)
	}
	r := NewReader(fields)
	status := r.String()
	if id != 0x00 || r.Err() != nil {
		return nil, 0, errors.New("java: malformed status")
	}
	start := time.Now()
	ping := make([]byte, 8)
	ping[7] = 42
	if err := c.WritePacket(0x01, ping); err != nil {
		return nil, 0, err
	}
	id, fields, err = c.ReadPacket()
	if err != nil || id != 0x01 || len(fields) != 8 || fields[7] != 42 {
		return nil, 0, errors.New("java: malformed pong")
	}
	return []byte(status), time.Since(start), nil
}
