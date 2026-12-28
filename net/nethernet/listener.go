package nethernet

import (
	"bytes"
	"cmp"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dm-vev/adamant/net/dtls"
	"github.com/dm-vev/adamant/net/stun"
)

// Error codes of the signaling, as the game numbers them.
const (
	codeFailedToCreateAnswer         = 11
	codeFailedToSetRemoteDescription = 13
	codeIdentityNotAllowed           = 37
)

const (
	// defaultMaxPending bounds the connections that did not open yet, and
	// the two after it those of one source.
	defaultMaxPending           = 256
	defaultMaxPendingPerAddress = 4
	defaultMaxPendingPerNetwork = 32
	// acceptQueue bounds the connections opened and not accepted yet.
	acceptQueue = 256
	// identityRefresh is how long a server identity token is handed out:
	// BDS issues tokens valid for a minute.
	identityRefresh = 30 * time.Second
	// maxSockets bounds the sockets sharing the port by default.
	maxSockets = 8
	// maxHTTPOffers bounds concurrent HTTP POST /v1/join/ offer handlers.
	maxHTTPOffers = 64
	// Orphan candidate buffer bounds for SignalCandidate racing async SignalOffer.
	maxOrphanKeys       = 256
	maxOrphanPerNetwork = 8
	maxOrphanAddrs      = maxPairs
	orphanTTL           = 10 * time.Second
)

// LocalSignaling is optionally implemented by a Signaling service carrying
// offers from the local network only (such as lan.Listener). Offers from a
// LocalSignaling do not grant TURN relay permissions.
type LocalSignaling interface {
	LocalSignaling() bool
}

type orphanCandidates struct {
	addrs []netip.Addr
	at    time.Time
}

var (
	errBusy        = errors.New("nethernet: too many connections opening")
	errSourceBusy  = errors.New("nethernet: too many connections opening from one source")
	errAcceptQueue = errors.New("nethernet: connections are not accepted fast enough")
	errAnonymous   = errors.New("nethernet: offer carries no identity")
	errDisplaced   = errors.New("nethernet: displaced by another offer before it opened")
)

// ListenConfig configures a Listener.
type ListenConfig struct {
	// Key is the P-384 key of the server identity. Clients that join over
	// plain HTTP trust it on first use, so a server keeps it across
	// restarts. A new key is made if nil.
	Key *ecdsa.PrivateKey
	// Certificate is the DTLS certificate of the connections. A new one is
	// made if empty.
	Certificate dtls.Certificate
	// Addresses are announced to clients besides the address a client
	// reached the server at: the public address of a server behind NAT,
	// for one.
	Addresses []netip.Addr
	// Sockets is how many UDP sockets share the port. Zero means one per
	// CPU, up to 8, where the kernel spreads the datagrams of different
	// peers over sockets; one elsewhere.
	Sockets int
	// AllowAnonymous accepts clients whose offer carries no identity.
	AllowAnonymous bool
	// VerifyToken checks the identity token of a client and returns the
	// key it names. Nil reads the cpk claim of the token without checking
	// who issued it: the Login of the client must carry the same key.
	VerifyToken func(token string) (*ecdsa.PublicKey, error)
	// Vouch reports, returning nil, that the authorization service of the
	// game signed the identity token of an offer, whose key proved the
	// token its own. An offer is never refused for it, so that a token of
	// a form it does not know costs no client its join: it only ranks the
	// offer, as MaxPending tells. Nil vouches for none.
	Vouch func(token string) error
	// MaxPending bounds the connections that did not open yet. Zero means
	// 256. Once they are all taken, an offer displaces the oldest of those
	// of the lowest rank, unless that one ranks above it, and is refused
	// then: a connection ranks 2 if Vouch vouched for its offer, and 1
	// more once a check proved an address of its peer. Offers that never
	// connect, vouched for by no one, thus displace each other, not a
	// client whose checks came, nor one vouched for. An open connection is
	// never displaced.
	MaxPending int
	// MaxPendingPerAddress and MaxPendingPerNetwork bound the connections
	// not open yet that one source holds, so that one cannot hold them
	// all: an address, an IPv6 /64 taken as one, or the sender of offers
	// over a signaling service; and a network, an IPv4 /24 or an IPv6
	// /48. Zero means 4 and 32. Loopback is not bounded: a proxy on the
	// host stands for every client.
	MaxPendingPerAddress, MaxPendingPerNetwork int
	// SendBuffer bounds the bytes queued on a connection. Zero means 16
	// MiB.
	SendBuffer int
	// TLSConfig makes the signaling HTTPS as well: a connection that opens
	// with a TLS handshake is served HTTPS, any other plain HTTP, on the
	// same port.
	TLSConfig *tls.Config
	// Datagram, if set, is given the datagrams of other protocols that
	// arrive on the sockets: those whose first byte is of neither STUN nor
	// DTLS, nor of anything else WebRTC multiplexes (RFC 7983), as the
	// requests of the query protocol of server lists. Reply sends an
	// answer back. It runs on the goroutine of the socket, so it must be
	// quick, and neither b nor reply may be kept after it returns.
	Datagram func(b []byte, from netip.AddrPort, reply func([]byte))
}

// Status is what a server tells clients that look it up before joining.
type Status struct {
	ServerName     string `json:"name"`
	Protocol       int    `json:"protocol"`
	Version        string `json:"version"`
	LevelName      string `json:"level"`
	PlayerCount    int    `json:"players"`
	MaxPlayerCount int    `json:"maxPlayers"`
	GameType       int    `json:"gameType"`
}

// Listener accepts NetherNet connections. It answers the HTTP signaling of
// clients on a TCP port and carries every connection over UDP sockets on
// the same port number, a goroutine reading each socket. A connection is
// found by the ICE username of its checks and then by the address they
// proved.
type Listener struct {
	cfg        ListenConfig
	maxPending int
	key        *ecdsa.PrivateKey
	cert       dtls.Certificate
	fps        []Fingerprint
	jws        string
	http       *http.Server
	socks      []*net.UDPConn
	addr       *net.UDPAddr
	port       uint16
	bound      netip.Addr
	ipv4       bool
	nextSock   atomic.Uint32
	// group is the sockets a SendBatch sends on, made once.
	groupOnce sync.Once
	group     *sendGroup

	// perAddress and perNetwork bound the pending connections of a source.
	perAddress, perNetwork int

	ufragMu sync.RWMutex
	ufrags  map[string]*Conn
	addrs   addrTable

	mu      sync.Mutex
	conns   map[*Conn]struct{}
	pending int
	// sources counts the pending connections of each source by its key.
	sources map[string]int
	// signals finds the connections opened over a signaling service by
	// the sender and connection ID of their offers.
	signals map[signalKey]*Conn
	orphans map[signalKey]orphanCandidates
	closed  bool

	httpSem   chan struct{}
	accept    chan *Conn
	done      chan struct{}
	closeOnce sync.Once
	wg        sync.WaitGroup

	status  atomic.Pointer[[]byte]
	relay   atomic.Pointer[relay]
	identMu sync.Mutex
	ident   string
	identAt time.Time
}

// Listen listens for NetherNet clients on address, a host and port taken
// on TCP for the signaling and on UDP for the connections.
func (cfg ListenConfig) Listen(address string) (*Listener, error) {
	l := &Listener{
		cfg:        cfg,
		maxPending: cfg.MaxPending,
		key:        cfg.Key,
		cert:       cfg.Certificate,
		ufrags:     make(map[string]*Conn),
		conns:      make(map[*Conn]struct{}),
		sources:    make(map[string]int),
		signals:    make(map[signalKey]*Conn),
		orphans:    make(map[signalKey]orphanCandidates),
		perAddress: cmp.Or(cfg.MaxPendingPerAddress, defaultMaxPendingPerAddress),
		perNetwork: cmp.Or(cfg.MaxPendingPerNetwork, defaultMaxPendingPerNetwork),
		httpSem:    make(chan struct{}, maxHTTPOffers),
		accept:     make(chan *Conn, acceptQueue),
		done:       make(chan struct{}),
	}
	if l.maxPending == 0 {
		l.maxPending = defaultMaxPending
	}
	var err error
	if l.key == nil {
		if l.key, err = ecdsa.GenerateKey(elliptic.P384(), rand.Reader); err != nil {
			return nil, err
		}
	}
	if len(l.cert.Chain) == 0 {
		if l.cert, err = dtls.GenerateCertificate(); err != nil {
			return nil, err
		}
	}
	// Every connection shares the certificate, so its assertion is signed
	// once.
	l.fps = []Fingerprint{{Algorithm: "sha-256", Digest: dtls.Fingerprint(l.cert.Chain[0])}}
	if l.jws, err = signFingerprints(l.key, l.fps); err != nil {
		return nil, err
	}

	tcp, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		_ = tcp.Close()
		return nil, err
	}
	sockets := cfg.Sockets
	if sockets == 0 {
		sockets = min(runtime.GOMAXPROCS(0), maxSockets)
	}
	port := strconv.Itoa(tcp.Addr().(*net.TCPAddr).Port)
	if l.socks, err = listenUDP(net.JoinHostPort(host, port), sockets); err != nil {
		_ = tcp.Close()
		return nil, err
	}
	l.addr = l.socks[0].LocalAddr().(*net.UDPAddr)
	local := l.addr.AddrPort()
	l.bound, l.port = local.Addr().Unmap(), local.Port()
	l.ipv4 = l.bound.Is4()

	if cfg.TLSConfig != nil {
		tcp = newSniffListener(tcp, cfg.TLSConfig)
	}
	l.http = &http.Server{
		Handler:           l,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	l.wg.Add(1 + len(l.socks))
	go func() {
		defer l.wg.Done()
		defer func() { _ = recover() }()
		_ = l.http.Serve(tcp)
	}()
	for _, s := range l.socks {
		go l.read(s)
	}
	return l, nil
}

// Accept waits for the next connection whose channels opened.
func (l *Listener) Accept() (net.Conn, error) {
	c, err := l.AcceptConn()
	if err != nil {
		return nil, err
	}
	return c, nil
}

// AcceptConn is Accept returning the connection as a *Conn.
func (l *Listener) AcceptConn() (*Conn, error) {
	select {
	case c := <-l.accept:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// Addr returns the UDP address the connections go over.
func (l *Listener) Addr() net.Addr { return l.addr }

// PublicKey returns the public key of the server identity.
func (l *Listener) PublicKey() *ecdsa.PublicKey { return &l.key.PublicKey }

// SetStatus sets the status the server tells clients that look it up.
func (l *Listener) SetStatus(s Status) {
	b, err := json.Marshal(s)
	if err == nil {
		l.status.Store(&b)
	}
}

// Close stops the signaling and closes every connection of the listener.
func (l *Listener) Close() error {
	l.closeOnce.Do(func() {
		l.mu.Lock()
		l.closed = true
		conns := make([]*Conn, 0, len(l.conns))
		for c := range l.conns {
			conns = append(conns, c)
		}
		l.mu.Unlock()
		close(l.done)
		if r := l.relay.Swap(nil); r != nil {
			r.close()
		}
		_ = l.http.Close()
		for _, c := range conns {
			c.abort(net.ErrClosed)
		}
		for _, s := range l.socks {
			_ = s.Close()
		}
		l.wg.Wait()
	})
	return nil
}

// ServeHTTP answers the signaling: GET /v1/join returns the status and
// POST /v1/join/{networkID} takes an SDP offer and returns the answer.
func (l *Listener) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Connection", "close")
	switch {
	case r.URL.Path == "/v1/join" && r.Method == http.MethodGet:
		l.serveStatus(w)
	case strings.HasPrefix(r.URL.Path, "/v1/join/") && r.Method == http.MethodPost:
		l.serveOffer(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (l *Listener) serveStatus(w http.ResponseWriter) {
	b := l.status.Load()
	if b == nil {
		w.WriteHeader(http.StatusOK)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(*b)
}

func (l *Listener) serveOffer(w http.ResponseWriter, r *http.Request) {
	select {
	case l.httpSem <- struct{}{}:
		defer func() { <-l.httpSem }()
	default:
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		return
	}
	var sources []source
	if from, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		sources = l.addressSources(from.Addr())
	}
	if err := l.hasRoom(sources); err != nil {
		if errors.Is(err, errSourceBusy) {
			http.Error(w, "too many connections opening", http.StatusTooManyRequests)
		} else {
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		}
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxDescription+1))
	switch {
	case err != nil || len(body) == 0:
		http.Error(w, "missing SDP offer", http.StatusBadRequest)
		return
	case len(body) > maxDescription:
		http.Error(w, "SDP offer too large", http.StatusRequestEntityTooLarge)
		return
	}
	answer, code, err := l.answer(string(body), l.candidates(r), sources, nil, time.Now())
	switch {
	case errors.Is(err, errBusy) || errors.Is(err, net.ErrClosed):
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		return
	case errors.Is(err, errSourceBusy):
		http.Error(w, "too many connections opening", http.StatusTooManyRequests)
		return
	case err != nil:
		signalError(w, code)
		return
	}
	w.Header().Set("Content-Type", "application/sdp")
	_, _ = io.WriteString(w, answer)
}

// answer makes the connection an offer from sources asks for, announcing
// the candidates passed, and returns its answer, or the code of the error
// the offer is answered with. An offer that came over a signaling service,
// named by signal, may come through the relay.
func (l *Listener) hasRoom(sources []source) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return net.ErrClosed
	}
	if !l.room(sources) {
		return errSourceBusy
	}
	return nil
}

func (l *Listener) answer(offerSDP string, candidates []netip.AddrPort, sources []source, signal *signalKey, now time.Time) (answer string, code int, err error) {
	if err := l.hasRoom(sources); err != nil {
		offersRefused.Inc()
		return "", codeFailedToCreateAnswer, err
	}
	offer, err := parseDescription(offerSDP)
	if err != nil {
		return "", codeFailedToSetRemoteDescription, err
	}
	offers.Inc()
	pub, vouched, err := l.verifyIdentity(offer, now)
	if err != nil {
		offersRefused.Inc()
		return "", codeIdentityNotAllowed, err
	}
	var extra []candidate
	r := l.relay.Load()
	if r != nil && signal != nil {
		if reflexive, relayedAddr, ok := r.candidates(); ok {
			extra = extraCandidates(candidates, reflexive, relayedAddr)
		}
	}
	c, answer, err := l.open(offer, pub, vouched, candidates, extra, sources, now)
	if err != nil {
		offersRefused.Inc()
		return "", codeFailedToCreateAnswer, err
	}
	if signal != nil {
		l.signaled(r, c, *signal, offer.candidates)
	}
	return answer, 0, nil
}

// signalKey names the connection a signal is of: the network of its
// sender and its connection ID.
type signalKey struct {
	network string
	id      uint64
}

// signaled notes a connection opened over a signaling service by the key
// of its offer, which names the candidates its sender trickles for it, and
// has it hold the permissions of the addresses of its offer on r plus any
// buffered orphan candidates that raced ahead of the offer.
func (l *Listener) signaled(r *relay, c *Conn, key signalKey, addrs []netip.AddrPort) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneOrphansLocked(now)
	orphans := l.orphans[key]
	delete(l.orphans, key)
	if !c.pendingSlot {
		// It closed already.
		return
	}
	c.signal = key
	l.signals[key] = c
	for _, a := range addrs {
		l.hold(r, c, a.Addr())
	}
	for _, a := range orphans.addrs {
		l.hold(r, c, a)
	}
}

func (l *Listener) pruneOrphansLocked(now time.Time) {
	for k, o := range l.orphans {
		if now.Sub(o.at) > orphanTTL {
			delete(l.orphans, k)
		}
	}
}

// hold has a connection opening hold the permission of a peer address on
// r: the peer may come through the relay from it. It is called with l.mu
// held.
func (l *Listener) hold(r *relay, c *Conn, addr netip.Addr) {
	if r != nil && c.pendingSlot {
		r.hold(c, addr)
	}
}

// Serve answers the offers that arrive over a signaling service until it
// ends, and returns the error it ended with, which is never nil. Each offer
// is answered with the candidates of the server, as one over HTTP is, which
// clients of Xbox Live take as well; candidates the clients trickle only
// let them through the relay, as the server learns their addresses from
// their checks.
//
// An answer that cannot be sent is lost, as one the peer does not receive
// is: it fails that peer alone, like a LAN peer the service has no address
// for, and leaves the signaling to the others. A service that is gone
// fails its next read.
const (
	signalWorkers = 8
	signalQueue   = 64
)

func (l *Listener) Serve(s Signaling) error {
	local := false
	if ls, ok := s.(LocalSignaling); ok && ls.LocalSignaling() {
		local = true
	}
	offers := make(chan Signal, signalQueue)
	var writeMu sync.Mutex
	var wg sync.WaitGroup
	for range signalWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for sig := range offers {
				func() {
					defer func() { _ = recover() }()
					reply := l.answerSignalWithRelay(sig, !local)
					writeMu.Lock()
					defer writeMu.Unlock()
					_ = s.WriteSignal(reply)
				}()
			}
		}()
	}
	defer func() {
		close(offers)
		wg.Wait()
	}()
	for {
		sig, err := s.ReadSignal()
		if err != nil {
			return err
		}
		switch sig.Type {
		case SignalCandidate:
			if !local {
				l.permitCandidate(sig)
			}
		case SignalOffer:
			select {
			case offers <- sig:
			default:
				reply := Signal{
					Type:         SignalError,
					ConnectionID: sig.ConnectionID,
					NetworkID:    sig.NetworkID,
					Data:         strconv.Itoa(codeFailedToCreateAnswer),
				}
				writeMu.Lock()
				_ = s.WriteSignal(reply)
				writeMu.Unlock()
			}
		}
	}
}

// permitCandidate has the connection the sender of a trickled candidate
// opened with the same connection ID hold the permission of its address,
// which the peer may come through the relay from. Candidates arriving before
// an async SignalOffer finishes registering are buffered briefly per signalKey.
func (l *Listener) permitCandidate(sig Signal) {
	addr, ok := parseCandidate(sig.Data)
	if !ok {
		return
	}
	now := time.Now()
	key := signalKey{sig.NetworkID, sig.ConnectionID}
	l.mu.Lock()
	defer l.mu.Unlock()
	if c := l.signals[key]; c != nil {
		l.hold(l.relay.Load(), c, addr.Addr())
		return
	}
	l.pruneOrphansLocked(now)
	o, exists := l.orphans[key]
	if !exists {
		if l.orphanNetworkCountLocked(sig.NetworkID) >= maxOrphanPerNetwork {
			return
		}
		if len(l.orphans) >= maxOrphanKeys {
			l.evictOldestOrphanLocked()
		}
	}
	ip := addr.Addr().Unmap()
	if len(o.addrs) < maxOrphanAddrs && !slices.Contains(o.addrs, ip) {
		o.addrs = append(o.addrs, ip)
	}
	o.at = now
	l.orphans[key] = o
}

func (l *Listener) orphanNetworkCountLocked(network string) int {
	n := 0
	for k := range l.orphans {
		if k.network == network {
			n++
		}
	}
	return n
}

func (l *Listener) evictOldestOrphanLocked() {
	var oldest signalKey
	var oldestAt time.Time
	first := true
	for k, o := range l.orphans {
		if first || o.at.Before(oldestAt) {
			oldest, oldestAt, first = k, o.at, false
		}
	}
	if !first {
		delete(l.orphans, oldest)
	}
}

// answerSignal returns the answer to an offer that came over a signaling
// service, or the error it is answered with. The offer counts against the
// network it came from, which the service vouches for.
func (l *Listener) answerSignal(sig Signal) Signal {
	return l.answerSignalWithRelay(sig, true)
}

func (l *Listener) answerSignalWithRelay(sig Signal, allowRelay bool) Signal {
	reply := Signal{Type: SignalAnswer, ConnectionID: sig.ConnectionID, NetworkID: sig.NetworkID}
	var sources []source
	if sig.NetworkID != "" {
		sources = []source{{"network " + sig.NetworkID, l.perAddress}}
	}
	var key *signalKey
	if allowRelay {
		key = &signalKey{sig.NetworkID, sig.ConnectionID}
	}
	answer, code, err := l.answer(sig.Data, l.serviceCandidates(), sources, key, time.Now())
	if err != nil {
		reply.Type, reply.Data = SignalError, strconv.Itoa(code)
	} else {
		reply.Data = answer
	}
	return reply
}

// extraCandidates returns the candidates of the relay announced beside
// candidates: the address the TURN server saw the listener at, unless it
// is one of them, and the relayed address, based on it. There are none
// without candidates to base them on.
func extraCandidates(candidates []netip.AddrPort, reflexive, relayed netip.AddrPort) []candidate {
	if len(candidates) == 0 {
		return nil
	}
	var extra []candidate
	if reflexive.IsValid() && !slices.Contains(candidates, reflexive) {
		extra = append(extra, candidate{addr: reflexive, typ: "srflx", base: candidates[0]})
	}
	return append(extra, candidate{addr: relayed, typ: "relay", base: reflexive})
}

// signalError answers an offer with an error code, as BDS does.
func signalError(w http.ResponseWriter, code int) {
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusInternalServerError)
	_, _ = io.WriteString(w, strconv.Itoa(code))
}

// verifyIdentity returns the key the identity of an offer proves, and
// whether Vouch vouched for its token: the token names the key, which
// signed the fingerprints of the offer.
func (l *Listener) verifyIdentity(d *description, now time.Time) (*ecdsa.PublicKey, bool, error) {
	if d.identity == "" {
		if l.cfg.AllowAnonymous {
			return nil, false, nil
		}
		return nil, false, errAnonymous
	}
	token, jws, err := decodeIdentity(d.identity)
	if err != nil {
		return nil, false, err
	}
	var pub *ecdsa.PublicKey
	if l.cfg.VerifyToken != nil {
		pub, err = l.cfg.VerifyToken(token)
	} else {
		pub, err = tokenKey(token, now)
	}
	if err != nil {
		return nil, false, err
	}
	if err := verifyFingerprints(pub, jws, d.fingerprints); err != nil {
		return nil, false, err
	}
	return pub, l.cfg.Vouch != nil && l.cfg.Vouch(token) == nil, nil
}

// identity returns the identity attribute of the answers: a token issued
// for a minute, as BDS issues them, handed out for half of it.
func (l *Listener) identity(now time.Time) (string, error) {
	l.identMu.Lock()
	defer l.identMu.Unlock()
	if l.ident != "" && now.Sub(l.identAt) >= 0 && now.Sub(l.identAt) < identityRefresh {
		return l.ident, nil
	}
	token, err := serverToken(l.key, now)
	if err != nil {
		return "", err
	}
	if l.ident, err = encodeIdentity("self", token, l.jws); err != nil {
		return "", err
	}
	l.identAt = now
	return l.ident, nil
}

// open makes the connection an offer from sources asks for, of the key
// its identity proves and vouched for or not, and returns it with the
// answer. The server takes the DTLS client role unless the offer takes it,
// as BDS does.
func (l *Listener) open(offer *description, pub *ecdsa.PublicKey, vouched bool, candidates []netip.AddrPort, extra []candidate, sources []source, now time.Time) (*Conn, string, error) {
	identity, err := l.identity(now)
	if err != nil {
		return nil, "", err
	}
	setup := SetupActive
	if offer.setup == SetupActive {
		setup = SetupPassive
	}
	local := &description{
		ufrag:          randomString(8),
		pwd:            randomString(24),
		fingerprints:   l.fps,
		setup:          setup,
		maxMessageSize: maxMessageSize,
		sctpPort:       5000,
		identity:       identity,
		candidates:     candidates,
		extra:          extra,
	}
	sock := l.socks[int(l.nextSock.Add(1))%len(l.socks)]
	out, outBatch := l.writers(sock)
	direct := l.direct()
	c := newConn(connConfig{
		local:       local,
		remote:      offer,
		dtlsClient:  setup == SetupActive,
		certificate: l.cert,
		sendBuffer:  l.cfg.SendBuffer,
		out:         out,
		outBatch:    outBatch,
		direct:      direct,
		localAddr:   l.addr,
	}, now)
	c.publicKey, c.vouched = pub, vouched
	c.onReady = l.ready
	c.onClose = l.remove
	c.onMove = l.moved
	victim, err := l.admit(c, local.ufrag, sources, now)
	if err != nil {
		c.abort(err)
		return nil, "", err
	}
	if victim != nil {
		victim.abort(errDisplaced)
	}
	c.mu.Lock()
	c.schedule()
	c.release()
	return c, encodeDescription(local), nil
}

// admit counts a connection pending, found by its ufrag, within the bounds
// of its sources and of the listener, and returns the connection opening
// it displaced, if any.
func (l *Listener) admit(c *Conn, ufrag string, sources []source, now time.Time) (*Conn, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	victim, err := l.slot(c, sources)
	if err != nil {
		return nil, err
	}
	l.ufragMu.Lock()
	_, taken := l.ufrags[ufrag]
	if !taken {
		l.ufrags[ufrag] = c
	}
	l.ufragMu.Unlock()
	if taken {
		return nil, errBusy
	}
	if victim != nil {
		l.displace(victim)
	}
	c.ufrag, c.pendingSlot, c.answered = ufrag, true, now
	l.pending++
	connectionsPending.Add(1)
	for _, s := range sources {
		l.sources[s.key]++
		c.sources = append(c.sources, s.key)
	}
	l.conns[c] = struct{}{}
	return victim, nil
}

// writers returns the functions a connection sends with on sock: to a peer
// heard through the relay last, through the relay.
func (l *Listener) writers(sock *net.UDPConn) (out func([]byte, netip.AddrPort), outBatch func([]byte, int, netip.AddrPort)) {
	batch := batchWriter(sock)
	idx := l.socketIndex(sock)
	sent, sentBytes := datagramsSent.At(idx), bytesSent.At(idx)
	count := func(datagrams, n int) {
		if sent != nil {
			sent.Add(uint64(datagrams))
			sentBytes.Add(uint64(n))
		}
	}
	out = func(b []byte, to netip.AddrPort) {
		count(1, len(b))
		if r := l.relay.Load(); r != nil && r.via(to) {
			r.send(to, b)
			return
		}
		_, _ = sock.WriteToUDPAddrPort(b, to)
	}
	if batch == nil {
		return out, nil
	}
	return out, func(b []byte, size int, to netip.AddrPort) {
		count((len(b)+size-1)/size, len(b))
		if r := l.relay.Load(); r != nil && r.via(to) {
			for len(b) > 0 {
				n := min(size, len(b))
				r.send(to, b[:n])
				b = b[n:]
			}
			return
		}
		batch(b, size, to)
	}
}

// direct returns what a connection gathers its datagrams for a SendBatch
// with: the sockets of the listener for a peer reached without the relay,
// nil for one reached through it, and nil itself where a SendBatch sends
// each message on its own anyway. A datagram goes out alike on any of the
// sockets, which share the address of the listener.
func (l *Listener) direct() func(netip.AddrPort) *sendGroup {
	if !sendBatchSupported {
		return nil
	}
	l.groupOnce.Do(func() {
		g := &sendGroup{socks: l.socks}
		for i := range l.socks {
			sent, sentBytes := datagramsSent.At(i), bytesSent.At(i)
			g.count = append(g.count, func(datagrams, n int) {
				if sent != nil {
					sent.Add(uint64(datagrams))
					sentBytes.Add(uint64(n))
				}
			})
		}
		l.group = g
	})
	g := l.group
	return func(to netip.AddrPort) *sendGroup {
		if r := l.relay.Load(); r != nil && r.via(to) {
			return nil
		}
		return g
	}
}

// candidates returns the addresses announced to the client of a request:
// the address the sockets are bound to or the one the client reached, the
// address the client asked for, which holds the public address of a server
// behind NAT, and the configured ones.
func (l *Listener) candidates(r *http.Request) []netip.AddrPort {
	var out []netip.AddrPort
	add := l.adder(&out)
	if !l.bound.IsUnspecified() {
		add(l.bound, l.port)
	} else if la, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok {
		add(la.AddrPort().Addr(), l.port)
	}
	if host, port, err := net.SplitHostPort(r.Host); err == nil {
		if a, err := netip.ParseAddr(host); err == nil {
			// A port forwarded for TCP is forwarded for UDP alike.
			if p, err := strconv.ParseUint(port, 10, 16); err == nil && p != 0 {
				add(a, uint16(p))
			}
		}
	} else if a, err := netip.ParseAddr(strings.Trim(r.Host, "[]")); err == nil {
		add(a, l.port)
	}
	for _, a := range l.cfg.Addresses {
		add(a, l.port)
	}
	if len(out) == 0 {
		l.addInterfaces(add)
	}
	return out
}

// serviceCandidates returns the addresses announced in answers to offers
// that came over a signaling service, which says nothing of the address a
// client reaches the server at: the address the sockets are bound to, or
// those of the interfaces, and the configured ones.
func (l *Listener) serviceCandidates() []netip.AddrPort {
	var out []netip.AddrPort
	add := l.adder(&out)
	if !l.bound.IsUnspecified() {
		add(l.bound, l.port)
	} else {
		l.addInterfaces(add)
	}
	for _, a := range l.cfg.Addresses {
		add(a, l.port)
	}
	return out
}

// adder returns a function adding an address a client may reach the server
// at to out, once.
func (l *Listener) adder(out *[]netip.AddrPort) func(a netip.Addr, port uint16) {
	return func(a netip.Addr, port uint16) {
		a = a.Unmap()
		if !a.IsValid() || a.IsUnspecified() || a.Zone() != "" || l.ipv4 && !a.Is4() {
			return
		}
		if ap := netip.AddrPortFrom(a, port); !slices.Contains(*out, ap) {
			*out = append(*out, ap)
		}
	}
}

// addInterfaces adds the addresses of the interfaces, but for link-local
// ones, with the port of the listener.
func (l *Listener) addInterfaces(add func(a netip.Addr, port uint16)) {
	addrs, _ := net.InterfaceAddrs()
	for _, ia := range addrs {
		if n, ok := ia.(*net.IPNet); ok {
			if a, ok := netip.AddrFromSlice(n.IP); ok && !a.IsLinkLocalUnicast() {
				add(a, l.port)
			}
		}
	}
}

// ready queues a connection whose channels opened for Accept. It is called
// with the connection locked.
func (l *Listener) ready(c *Conn) {
	l.mu.Lock()
	if c.displaced {
		// An offer displaced it as it opened.
		l.mu.Unlock()
		c.fail(errDisplaced)
		return
	}
	l.releasePending(c)
	if r := l.relay.Load(); r != nil {
		// Of the permissions of the peer's addresses, it holds that of the
		// one it uses alone.
		r.use(c, c.remote)
	}
	c.counted = true
	connectionsOpen.Add(1)
	if !c.answered.IsZero() {
		openSeconds.Observe(time.Since(c.answered).Seconds())
	}
	closed := l.closed
	l.mu.Unlock()
	if closed {
		c.fail(net.ErrClosed)
		return
	}
	select {
	case l.accept <- c:
	default:
		c.fail(errAcceptQueue)
	}
}

// moved has an open connection that goes to another address of its peer
// hold the permission of that address alone. It is called with the
// connection locked.
func (l *Listener) moved(c *Conn) {
	r := l.relay.Load()
	if r == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if c.counted {
		r.use(c, c.remote)
	}
}

// remove forgets a connection whose transport ended. It is called with the
// connection locked.
func (l *Listener) remove(c *Conn) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.conns[c]; !ok {
		return
	}
	delete(l.conns, c)
	l.releasePending(c)
	if c.counted {
		c.counted = false
		connectionsOpen.Add(-1)
	}
	l.ufragMu.Lock()
	if l.ufrags[c.ufrag] == c {
		delete(l.ufrags, c.ufrag)
	}
	l.ufragMu.Unlock()
	l.forget(c)
}

// forget forgets the routes of a connection that closed: the addresses it
// proved, the way back to them through the relay, its offer over a
// signaling service and the permissions it held. It is called with l.mu
// held.
func (l *Listener) forget(c *Conn) {
	r := l.relay.Load()
	for _, a := range c.addrs {
		if l.addrs.remove(a, c) && r != nil {
			r.unroute(a)
		}
	}
	c.addrs = nil
	if l.signals[c.signal] == c {
		delete(l.signals, c.signal)
	}
	if r != nil {
		r.keep(c, netip.Addr{})
	}
}

// source is what a connection not open yet counts against, by its key,
// with how many such connections it may hold.
type source struct {
	key string
	max int
}

// addressSources returns the sources an offer from addr counts against:
// its address, an IPv6 /64 taken as one, and its network, an IPv4 /24 or
// an IPv6 /48. Loopback counts against none.
func (l *Listener) addressSources(addr netip.Addr) []source {
	addr = addr.Unmap()
	if !addr.IsValid() || addr.IsLoopback() {
		return nil
	}
	host, network := 32, 24
	if addr.Is6() {
		host, network = 64, 48
	}
	return []source{
		{netip.PrefixFrom(addr, host).Masked().String(), l.perAddress},
		{netip.PrefixFrom(addr, network).Masked().String(), l.perNetwork},
	}
}

// room reports whether every source may hold another pending connection.
// It is called with l.mu held.
func (l *Listener) room(sources []source) bool {
	for _, s := range sources {
		if l.sources[s.key] >= s.max {
			return false
		}
	}
	return true
}

// releasePending gives back the pending slot of a connection, and its
// sources theirs. It is called with l.mu held.
func (l *Listener) releasePending(c *Conn) {
	if !c.pendingSlot {
		return
	}
	c.pendingSlot = false
	l.pending--
	connectionsPending.Add(-1)
	for _, key := range c.sources {
		if l.sources[key]--; l.sources[key] == 0 {
			delete(l.sources, key)
		}
	}
	c.sources = nil
}

// slot finds a slot for a connection opening from sources: none once the
// listener closed or a source holds its bound; one free; or, every slot
// being taken, that of the connection it displaces, which it returns.
// It is called with l.mu held.
func (l *Listener) slot(c *Conn, sources []source) (victim *Conn, err error) {
	switch {
	case l.closed:
		return nil, net.ErrClosed
	case !l.room(sources):
		return nil, errSourceBusy
	case l.pending < l.maxPending:
		return nil, nil
	}
	if victim = l.victim(c.rank()); victim == nil {
		return nil, errBusy
	}
	return victim, nil
}

// rank ranks a connection opening for its slot: 2 if Vouch vouched for
// its offer, and 1 more once a check proved an address of its peer. It is
// called with l.mu held.
func (c *Conn) rank() int {
	rank := 0
	if c.vouched {
		rank = 2
	}
	if len(c.addrs) > 0 {
		rank++
	}
	return rank
}

// victim returns the connection opening an offer of rank displaces: the
// oldest of those of the lowest rank, unless it ranks above the offer. It
// is called with l.mu held.
func (l *Listener) victim(rank int) *Conn {
	var victim *Conn
	for c := range l.conns {
		if c.pendingSlot && (victim == nil || displacedBefore(c, victim)) {
			victim = c
		}
	}
	if victim == nil || victim.rank() > rank {
		return nil
	}
	return victim
}

// displacedBefore reports whether a connection opening is displaced before
// another: it ranks lower, or as low and is older.
func displacedBefore(a, b *Conn) bool {
	if ra, rb := a.rank(), b.rank(); ra != rb {
		return ra < rb
	}
	return a.answered.Before(b.answered)
}

// displace takes the slot of a connection opening, which the caller closes
// as its open timeout would. It is called with l.mu held.
func (l *Listener) displace(c *Conn) {
	c.displaced = true
	l.releasePending(c)
}

// bind routes the datagrams from an address the peer proved to its
// connection, and reports whether they are.
func (l *Listener) bind(a netip.AddrPort, c *Conn) bool {
	if l.addrs.get(a) == c {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.conns[c]; !ok || len(c.addrs) >= maxPairs {
		return false
	}
	c.addrs = append(c.addrs, a)
	l.addrs.set(a, c)
	return true
}

// maxPairs bounds the addresses of one connection, as the ICE agent does.
const maxPairs = 8

func (l *Listener) read(sock *net.UDPConn) {
	defer l.wg.Done()
	defer func() { _ = recover() }()
	buf := make([]byte, 1<<16)
	var msg stun.Message
	idx := l.socketIndex(sock)
	received, receivedBytes := datagramsReceived.At(idx), bytesReceived.At(idx)
	for {
		n, from, err := sock.ReadFromUDPAddrPort(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		if received != nil {
			received.Inc()
			receivedBytes.Add(uint64(n))
		}
		addr := netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
		// RFC 7983 leaves the first bytes from 192 on to others than WebRTC.
		if n > 0 && buf[0] >= 192 {
			if l.cfg.Datagram != nil {
				l.datagram(sock, buf[:n], addr)
			} else {
				droppedDatagrams.Add(dropOtherProtocol, 1)
			}
			continue
		}
		if r := l.relay.Load(); r != nil && addr == r.server {
			l.handleRelay(r, buf[:n], &msg)
			continue
		}
		l.dispatch(buf[:n], addr, nil, &msg)
	}
}

func (l *Listener) handleRelay(r *relay, b []byte, msg *stun.Message) {
	defer func() { _ = recover() }()
	r.handle(b, msg)
}

// datagram hands a datagram of another protocol to the Datagram of the
// config. A panic there drops the datagram, not the socket.
func (l *Listener) datagram(sock *net.UDPConn, b []byte, from netip.AddrPort) {
	defer func() { _ = recover() }()
	l.cfg.Datagram(b, from, func(answer []byte) {
		_, _ = sock.WriteToUDPAddrPort(answer, from)
	})
}

// dispatch hands a datagram to its connection: a check by the ICE username
// it carries, anything else by the address it came from. Via is the relay
// it came through, nil for one that reached the sockets.
func (l *Listener) dispatch(b []byte, from netip.AddrPort, via *relay, msg *stun.Message) {
	var c *Conn
	defer func() {
		// A panic reading a datagram fails the connection it was for, not
		// the listener; one before a connection was found drops it.
		if v := recover(); v != nil && c != nil {
			c.broken(v)
		}
	}()
	if len(b) >= 20 && b[0] < 2 && stun.Parse(b, msg) == nil && msg.Type == stun.BindingRequest {
		user, _ := msg.Get(stun.AttrUsername)
		local, _, _ := bytes.Cut(user, []byte{':'})
		l.ufragMu.RLock()
		c = l.ufrags[string(local)]
		l.ufragMu.RUnlock()
		if c == nil {
			droppedDatagrams.Add(dropUnknownUfrag, 1)
		} else {
			l.check(c, b, from, via)
		}
		return
	}
	if c = l.addrs.get(from); c != nil {
		r := l.relay.Load()
		checkDirect := via == nil && r != nil && r.via(from)
		isDTLS := len(b) > 0 && b[0] >= 20 && b[0] <= 63
		var before uint64
		if checkDirect && isDTLS {
			c.mu.Lock()
			before = c.bytesReceived + c.unreliableReceived
			c.mu.Unlock()
		}
		proved := c.handleDatagram(b, from, time.Now())
		if checkDirect {
			if proved {
				r.heardDirect(from)
				c.mu.Lock()
				remote := c.remote
				c.mu.Unlock()
				l.mu.Lock()
				if c.counted {
					r.use(c, remote)
				}
				l.mu.Unlock()
			} else if isDTLS {
				c.mu.Lock()
				after := c.bytesReceived + c.unreliableReceived
				closed := c.finished
				remote := c.remote
				c.mu.Unlock()
				if !closed && after > before {
					r.heardDirect(from)
					l.mu.Lock()
					if c.counted {
						r.use(c, remote)
					}
					l.mu.Unlock()
				}
			}
		}
	} else {
		droppedDatagrams.Add(dropUnknownAddress, 1)
	}
}

// check hands a check to its connection and routes the datagrams from an
// address it proved to it. A check that came through the relay via is
// answered through it, and what goes to the address goes on through it
// once the check proved the connection.
func (l *Listener) check(c *Conn, b []byte, from netip.AddrPort, via *relay) {
	routed, proved := via != nil && via.route(from), false
	defer func() {
		if routed && !proved {
			via.unroute(from)
		}
	}()
	proved = c.handleDatagram(b, from, time.Now()) && l.bind(from, c)
	if via == nil && proved {
		if r := l.relay.Load(); r != nil && r.via(from) {
			r.heardDirect(from)
			c.mu.Lock()
			remote := c.remote
			c.mu.Unlock()
			l.mu.Lock()
			if c.counted {
				r.use(c, remote)
			}
			l.mu.Unlock()
		}
	}
}

// addrTable maps the addresses peers proved to their connections, in
// stripes so that the goroutines of the sockets rarely wait on each other.
type addrTable struct {
	stripes [16]struct {
		sync.RWMutex
		m map[netip.AddrPort]*Conn
	}
}

func (t *addrTable) stripe(a netip.AddrPort) int {
	b := a.Addr().As16()
	h := uint32(2166136261)
	for _, x := range b[8:] {
		h = (h ^ uint32(x)) * 16777619
	}
	h = (h ^ uint32(a.Port())) * 16777619
	return int(h % uint32(len(t.stripes)))
}

func (t *addrTable) get(a netip.AddrPort) *Conn {
	s := &t.stripes[t.stripe(a)]
	s.RLock()
	defer s.RUnlock()
	return s.m[a]
}

func (t *addrTable) set(a netip.AddrPort, c *Conn) {
	s := &t.stripes[t.stripe(a)]
	s.Lock()
	defer s.Unlock()
	if s.m == nil {
		s.m = make(map[netip.AddrPort]*Conn)
	}
	s.m[a] = c
}

// remove forgets an address unless another connection took it since, and
// reports whether it did.
func (t *addrTable) remove(a netip.AddrPort, c *Conn) bool {
	s := &t.stripes[t.stripe(a)]
	s.Lock()
	defer s.Unlock()
	if s.m[a] != c {
		return false
	}
	delete(s.m, a)
	return true
}
