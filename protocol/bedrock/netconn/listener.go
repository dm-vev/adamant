package netconn

import (
	"cmp"
	"compress/flate"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dm-vev/adamant/internal/faultcheck"
	"github.com/dm-vev/adamant/net/bedrock"
	bedrocklogin "github.com/dm-vev/adamant/net/bedrock/login"
	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/net/bedrock/resource"
	"github.com/dm-vev/adamant/net/bedrock/text"
	"github.com/dm-vev/adamant/net/bedrock/wire"
	"github.com/dm-vev/adamant/net/nethernet"
	"github.com/dm-vev/adamant/net/proxy"
	"github.com/dm-vev/adamant/net/turn"
	"github.com/dm-vev/adamant/protocol/bedrock/internal/versions"
)

const (
	// defaultPacketRate and defaultPacketBurst bound the packets a client
	// sends a second: the game sends PlayerAuthInput 20 times a second and
	// a few more around it, a flood is cut off.
	defaultPacketRate, defaultPacketBurst = 500, 2048
	// defaultByteRate and defaultByteBurst bound the bytes a client sends
	// once decompressed: a login carries a skin of up to a few MiB.
	defaultByteRate, defaultByteBurst = 2 << 20, 16 << 20
	// loginTimeout bounds the login of a client, resource packs included.
	loginTimeout = time.Minute
	// statusInterval paces the updates of the status clients look up.
	statusInterval = 4 * time.Second
	// packChunkSize is the size of the chunks of a resource pack sent.
	packChunkSize = 128 << 10
	// keysTimeout bounds the fetch of the keys of the authorization
	// service a login may make.
	keysTimeout = 10 * time.Second
	// vouchTimeout bounds the fetch of the keys a vouch for an offer may
	// make: offers over a signaling service are answered one at a time.
	vouchTimeout = 2 * time.Second
)

// Config configures a Listener.
type Config struct {
	// Log receives what goes wrong with connections. Nil discards it.
	Log *slog.Logger
	// MaximumPlayers bounds the players connected. A client is told the
	// server is full once it logged in and was allowed, unless
	// BypassesPlayerLimit says it joins a full server. Zero means no
	// bound.
	MaximumPlayers int
	// BypassesPlayerLimit reports whether a client that logged in, and was
	// allowed, joins a server that has MaximumPlayers players, as an
	// operator of Java's bypassesPlayerLimit does. xboxLive is as for
	// Allow. Nil lets no one.
	BypassesPlayerLimit func(identity bedrocklogin.Identity, xboxLive bool) bool
	// MaxLogins bounds the clients logging in at once, from the opening
	// of their connection to the end of their resource packs, so that
	// connections that never log in cannot hold the server. A client over
	// it is told the server is full. Zero means no bound.
	MaxLogins int
	// MaxPerAddress bounds the clients of one address, logging in or
	// joined: an IPv4 address, or an IPv6 /64 taken as one. A client over
	// it is disconnected with a message that says so. A player of a proxy
	// counts against the address the proxy saw it at. Loopback and
	// clients of no address count against none. Zero means no bound.
	MaxPerAddress int
	// StatusProvider gives the status of the server clients look up.
	StatusProvider StatusProvider
	// AuthenticationDisabled lets clients join without Xbox Live.
	AuthenticationDisabled bool
	// ResourcePacks are offered to every client; TexturePacksRequired makes
	// clients take them.
	ResourcePacks        []*resource.Pack
	TexturePacksRequired bool
	// Validate checks the identity and the client data of a client that
	// logged in, before Allow: the rules of the server for names, skins and
	// the rest. Nil takes them as they are.
	Validate func(identity bedrocklogin.Identity, client bedrocklogin.ClientData) error
	// Allow decides whether a client that logged in may join, and the
	// message of a refusal. xboxLive reports that Xbox Live vouched for
	// the identity, directly or through a proxy that holds the secret of
	// the links; otherwise the client named itself.
	Allow func(addr net.Addr, identity bedrocklogin.Identity, client bedrocklogin.ClientData, xboxLive bool) (string, bool)
	// Batches configures the batches of every connection: Compression is
	// announced to clients, Threshold and Incompressible decide which
	// batches are compressed, the rates bound what a client sends. Zero
	// values mean flate at level 1, a threshold of 256 bytes, every batch
	// over it compressed, and 500 packets and 2 MiB a second with bursts of
	// 2048 packets and 16 MiB.
	Batches     bedrock.Config
	Compression bedrock.Compression
	// Protocols are the protocols clients may join with. Empty allows every
	// protocol a config may name (versions.Configurable).
	Protocols []*versions.Protocol
	// Primary is the protocol the server speaks, the one of Protocols it
	// tells clients that look the server up. Nil or a protocol that is none
	// of Protocols tells the newest of Protocols.
	Primary *versions.Protocol
}

// Listener accepts the clients of a nethernet.Listener and logs them in.
// A client logs in on a goroutine of its own, which ends once Accept can
// return it.
type Listener struct {
	cfg     Config
	batches bedrock.Config
	// protocols are those of Config.Protocols, oldest first, each once.
	protocols []*versions.Protocol
	nn        *nethernet.Listener
	// keys verify the tokens of Xbox Live logins; nil without Xbox Live.
	keys     *bedrocklogin.Keys
	incoming chan *Conn
	players  atomic.Int32
	done     chan struct{}

	// admitMu guards logins and addresses: the clients logging in, and
	// those of each address, logging in or joined.
	admitMu   sync.Mutex
	logins    int
	addresses map[netip.Prefix]int
	once      sync.Once
	wg        sync.WaitGroup

	staticMu sync.Mutex
	statics  map[staticKey][]byte

	// key signs the salt of the handshake: the key of the server identity,
	// or one made for the listener.
	key *ecdsa.PrivateKey
}

// Static is a packet that is the same for every connection, such as the
// recipes or the creative inventory. Its batch is encoded and compressed
// once and kept, by the identity of the packet, as long as the listener
// lives: a Static must not change after it is written.
type Static interface {
	proto.Packet
	// StaticPacket marks the packet; it does nothing.
	StaticPacket()
}

// staticKey names the batch of a Static encoded for a protocol with a
// shield ID, which the items in it depend on, in the compression of alg:
// the clients of the listener read it compressed, the players of a proxy
// as it is.
type staticKey struct {
	pk     Static
	proto  *versions.Protocol
	shield int32
	alg    uint16
}

// staticCompression compresses the batches of Statics: compressed once,
// they take the best level.
var staticCompression = bedrock.Flate{Level: flate.BestCompression, FixedBelow: -1}

// static returns the batch of a Static for a connection of a protocol
// compressing with comp, encoding it the first time: the packets of the
// protocol that carry it, nil if there are none.
func (l *Listener) static(pk Static, p *versions.Protocol, shield int32, comp bedrock.Compression) ([]byte, error) {
	l.staticMu.Lock()
	defer l.staticMu.Unlock()
	key := staticKey{pk: pk, proto: p, shield: shield, alg: comp.Algorithm()}
	if msg, ok := l.statics[key]; ok {
		return msg, nil
	}
	pks := []proto.Packet{pk}
	if p != nil && p.Out != nil {
		pks = p.Out(Unwrap(pk))
	}
	var msg []byte
	if len(pks) > 0 {
		encoded := make([][]byte, len(pks))
		for i, pk := range pks {
			w := wire.Writer{B: bedrock.AppendHeader(nil, bedrock.Header{ID: pk.ID()})}
			pk.Encode(&w)
			encoded[i] = w.B
		}
		if _, ok := comp.(bedrock.Flate); ok {
			comp = staticCompression
		}
		var err error
		if msg, err = bedrock.EncodeBatch(comp, encoded...); err != nil {
			return nil, err
		}
	}
	if l.statics == nil {
		l.statics = make(map[staticKey][]byte)
	}
	l.statics[key] = msg
	return msg, nil
}

// Listen listens for clients on address with the transport configured by
// nn.
func (cfg Config) Listen(nn nethernet.ListenConfig, address string) (*Listener, error) {
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if cfg.StatusProvider == nil {
		cfg.StatusProvider = NewStatusProvider("Minecraft Server", "")
	}
	if cfg.Compression == nil {
		cfg.Compression = bedrock.Flate{Level: 1}
	}
	l := &Listener{cfg: cfg, batches: cfg.Batches, protocols: sortProtocols(cfg.Protocols), incoming: make(chan *Conn), done: make(chan struct{}), addresses: make(map[netip.Prefix]int)}
	if l.batches.PacketRate == 0 {
		l.batches.PacketRate, l.batches.PacketBurst = defaultPacketRate, defaultPacketBurst
	}
	if l.batches.ByteRate == 0 {
		l.batches.ByteRate, l.batches.ByteBurst = defaultByteRate, defaultByteBurst
	}
	if l.batches.Cache == nil {
		// The clients of one place are sent alike on a tick: their batches
		// are compressed once.
		l.batches.Cache = bedrock.NewBatchCache()
	}
	if l.key = nn.Key; l.key == nil {
		var err error
		if l.key, err = ecdsa.GenerateKey(elliptic.P384(), rand.Reader); err != nil {
			return nil, err
		}
	}
	if !cfg.AuthenticationDisabled {
		var err error
		if l.keys, err = xboxKeys(l.Advertised().Version); err != nil {
			return nil, fmt.Errorf("netconn: keys of Xbox Live logins: %w", err)
		}
		if nn.Vouch == nil {
			nn.Vouch = l.vouch
		}
	}
	var err error
	if l.nn, err = nn.Listen(address); err != nil {
		return nil, err
	}
	l.updateStatus()
	l.wg.Add(2)
	go l.accept()
	go l.refreshStatus()
	return l, nil
}

// sortProtocols returns the protocols passed oldest first, each once, or
// every protocol a config may name if none is.
func sortProtocols(ps []*versions.Protocol) []*versions.Protocol {
	if len(ps) == 0 {
		return versions.Configurable()
	}
	ps = slices.Clone(ps)
	slices.SortFunc(ps, func(a, b *versions.Protocol) int { return cmp.Compare(a.Number, b.Number) })
	return slices.CompactFunc(ps, func(a, b *versions.Protocol) bool { return a.Number == b.Number })
}

// protocol returns the protocol of a number clients may join with, or the
// status of the PlayStatus that refuses a client of another: as BDS
// refuses a client of a protocol other than its own, LoginFailedServer if
// the protocol is newer than every protocol allowed, and LoginFailedClient
// if it is older than the oldest or between two, as such a client may
// update to one allowed.
func (l *Listener) protocol(n int32) (*versions.Protocol, int32, bool) {
	for _, p := range l.protocols {
		if p.Number == n {
			return p, 0, true
		}
	}
	if n > l.protocols[len(l.protocols)-1].Number {
		return nil, mc.PlayStatusLoginFailedServer, false
	}
	return nil, mc.PlayStatusLoginFailedClient, false
}

// xboxKeys returns the keys of the authorization service of the game,
// which signs the tokens of Xbox Live logins. Tests stand in for the
// service through it. The version is that of the primary protocol.
var xboxKeys = func(version string) (*bedrocklogin.Keys, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return bedrocklogin.Discover(ctx, nil, version)
}

// vouch reports whether the authorization service of the game signed the
// identity token of an offer, as it signs those of clients of Xbox Live.
func (l *Listener) vouch(token string) error {
	ctx, cancel := context.WithTimeout(context.Background(), vouchTimeout)
	defer cancel()
	return l.keys.VerifyIssued(ctx, token, time.Now())
}

// Accept returns the next client that logged in.
func (l *Listener) Accept() (*Conn, error) {
	select {
	case c := <-l.incoming:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// Disconnect disconnects a client with a message; an empty message hides
// the screen of the disconnection.
func (l *Listener) Disconnect(c *Conn, message string) error {
	_ = c.WritePacket(&mc.DisconnectPacket{HideDisconnectionScreen: message == "", Message: message})
	_ = c.Flush()
	return c.Close()
}

// Addr returns the address of the transport.
func (l *Listener) Addr() net.Addr { return l.nn.Addr() }

// Close stops accepting clients and closes the transport.
func (l *Listener) Close() error {
	l.once.Do(func() {
		close(l.done)
		_ = l.nn.Close()
		l.wg.Wait()
	})
	return nil
}

func (l *Listener) accept() {
	defer l.wg.Done()
	defer func() {
		if v := recover(); v != nil {
			faultcheck.Report("netconn accept", v)
			l.cfg.Log.Error("accept loop panicked", "panic", v)
		}
	}()
	for {
		nn, err := l.nn.AcceptConn()
		if err != nil {
			return
		}
		go l.run(newConn(l, nn, nn), (*Conn).login)
	}
}

// ServeProxy logs in the players that proxies open on links to ln, as it
// does clients of its own, until ln closes. The proxy logged a player in
// already: what the player is, it names in the token it signed, and the
// server goes on from the resource packs. Batches on a link go
// uncompressed, which the proxy compresses for its clients as it does.
func (l *Listener) ServeProxy(ln *proxy.Listener) error {
	for {
		p, err := ln.Accept()
		if err != nil {
			return err
		}
		go l.run(newConn(l, p, nil), func(c *Conn) error { return c.loginProxied(p.Token()) })
	}
}

func (l *Listener) refreshStatus() {
	defer l.wg.Done()
	defer func() {
		if v := recover(); v != nil {
			faultcheck.Report("netconn refresh status", v)
			l.cfg.Log.Error("status refresh panicked", "panic", v)
		}
	}()
	t := time.NewTicker(statusInterval)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			l.updateStatus()
		case <-l.done:
			return
		}
	}
}

// Serve answers the offers that arrive over a signaling service, such as
// that of Xbox Live, until it ends.
func (l *Listener) Serve(s nethernet.Signaling) error { return l.nn.Serve(s) }

// Relay allocates a relayed address on a TURN server that clients behind
// other networks join through, announced in the answers of Serve. A relay
// that holds its allocation on the same server is kept.
func (l *Listener) Relay(ctx context.Context, cfg turn.Config) error { return l.nn.Relay(ctx, cfg) }

// RelayDone returns a channel closed once the allocation of the relay
// failed, nil without a relay.
func (l *Listener) RelayDone() <-chan struct{} { return l.nn.RelayDone() }

// RelayErr returns why the allocation of the relay failed, or nil.
func (l *Listener) RelayErr() error { return l.nn.RelayErr() }

// ServerStatus returns the status the server shows clients.
func (l *Listener) ServerStatus() ServerStatus { return l.status() }

// Closed is closed once the listener closed.
func (l *Listener) Closed() <-chan struct{} { return l.done }

func (l *Listener) status() ServerStatus {
	s := l.cfg.StatusProvider.ServerStatus(int(l.players.Load()), l.cfg.MaximumPlayers)
	if s.MaxPlayers == 0 {
		s.MaxPlayers = s.PlayerCount + 1
	}
	return s
}

func (l *Listener) updateStatus() {
	s := l.status()
	p := l.Advertised()
	l.nn.SetStatus(nethernet.Status{
		ServerName:     s.ServerName,
		Protocol:       int(p.Number),
		Version:        p.Version,
		LevelName:      s.ServerSubName,
		PlayerCount:    s.PlayerCount,
		MaxPlayerCount: s.MaxPlayers,
		GameType:       1,
	})
}

// Advertised returns the protocol the listener shows clients that look the
// server up, in its status and on LAN and Xbox Live: the primary, the
// protocol the server speaks, or the newest it allows if the config names
// none.
func (l *Listener) Advertised() *versions.Protocol {
	if p := l.cfg.Primary; p != nil && slices.Contains(l.protocols, p) {
		return p
	}
	return l.protocols[len(l.protocols)-1]
}

// Protocols returns the protocols clients may join with, oldest first.
func (l *Listener) Protocols() []*versions.Protocol { return slices.Clone(l.protocols) }

// allowed lists the numbers of the protocols clients may join with.
func (l *Listener) allowed() string {
	s := make([]string, len(l.protocols))
	for i, p := range l.protocols {
		s[i] = strconv.Itoa(int(p.Number))
	}
	return strings.Join(s, ", ")
}

// left counts a client out, of the players if it held a slot, and of its
// address.
func (l *Listener) left(c *Conn) {
	if c.slot {
		l.players.Add(-1)
	}
	if c.source.IsValid() {
		l.admitMu.Lock()
		if l.addresses[c.source]--; l.addresses[c.source] <= 0 {
			delete(l.addresses, c.source)
		}
		l.admitMu.Unlock()
	}
	l.updateStatus()
}

// errAddressBusy is the message of a client refused for its address holds
// MaxPerAddress clients already.
const errAddressBusy = "Too many connections from your address."

// enter counts a client that begins to log in among the logins and the
// clients of its address. It reports false, counting it nowhere, if
// either is full, and busy if the logins are.
func (l *Listener) enter(c *Conn) (ok, busy bool) {
	source := addressSource(c.t.RemoteAddr())
	l.admitMu.Lock()
	defer l.admitMu.Unlock()
	if max := l.cfg.MaxLogins; max != 0 && l.logins >= max {
		return false, true
	}
	if max := l.cfg.MaxPerAddress; max != 0 && source.IsValid() && l.addresses[source] >= max {
		return false, false
	}
	l.logins++
	if source.IsValid() {
		l.addresses[source]++
		c.source = source
	}
	return true, false
}

// loggedIn counts a client out of the logins, its login done or failed.
func (l *Listener) loggedIn() {
	l.admitMu.Lock()
	l.logins--
	l.admitMu.Unlock()
}

// addressSource returns what a client of addr counts against for
// MaxPerAddress: its IPv4 address, or its IPv6 /64. It is the zero Prefix
// for loopback, where a proxy on the host stands for every client, and
// for no address.
func addressSource(addr net.Addr) netip.Prefix {
	var ip netip.Addr
	switch a := addr.(type) {
	case *net.UDPAddr:
		ip, _ = netip.AddrFromSlice(a.IP)
	case *net.TCPAddr:
		ip, _ = netip.AddrFromSlice(a.IP)
	default:
		return netip.Prefix{}
	}
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsUnspecified() || ip.IsLoopback() {
		return netip.Prefix{}
	}
	bits := 32
	if ip.Is6() {
		bits = 64
	}
	return netip.PrefixFrom(ip, bits).Masked()
}

// claim takes a player slot for c, which logged in and was allowed. It
// reports false, taking none, if MaximumPlayers players hold slots and c
// does not bypass the limit.
func (l *Listener) claim(c *Conn) bool {
	checked, bypass := false, false
	for {
		n := l.players.Load()
		if max := l.cfg.MaximumPlayers; max != 0 && int(n) >= max {
			if !checked {
				checked = true
				bypass = l.cfg.BypassesPlayerLimit != nil && l.cfg.BypassesPlayerLimit(c.identity, c.xboxLive)
			}
			if !bypass {
				return false
			}
		}
		if l.players.CompareAndSwap(n, n+1) {
			c.slot = true
			l.updateStatus()
			return true
		}
	}
}

// run logs a client in with login and queues it for Accept.
func (l *Listener) run(c *Conn, login func(*Conn) error) {
	loginsStarted.Inc()
	if ok, busy := l.enter(c); !ok {
		if busy {
			loginsBusy.Inc()
			c.refuse(&mc.PlayStatusPacket{Status: mc.PlayStatusLoginFailedServerFull})
		} else {
			loginsAddress.Inc()
			c.refuse(&mc.DisconnectPacket{Message: errAddressBusy})
		}
		return
	}
	defer l.loggedIn()
	defer func() {
		// A panic is a bug of the login, which no client may use to take
		// the server down: the client is dropped.
		if v := recover(); v != nil {
			faultcheck.Report("netconn login", v)
			l.cfg.Log.Error("login panicked", "raddr", c.t.RemoteAddr(), "panic", v)
			_ = c.Close()
		}
	}()
	_ = c.t.SetReadDeadline(time.Now().Add(loginTimeout))
	if err := login(c); err != nil {
		var closed DisconnectError
		if !errors.As(err, &closed) && !errors.Is(err, net.ErrClosed) {
			l.cfg.Log.Debug("login failed", "raddr", c.t.RemoteAddr(), "err", err)
		}
		loginsFailed.Inc()
		_ = c.Close()
		return
	}
	loginsDone.Inc()
	loginSeconds.Observe(time.Since(c.connected).Seconds())
	_ = c.t.SetReadDeadline(time.Time{})
	select {
	case l.incoming <- c:
	case <-l.done:
		_ = c.Close()
	}
}

// refuse refuses a client before its login began with pk and closes its
// transport, counted in nowhere. A player of a proxy reads batches
// uncompressed from the first, a client of its own before the network
// settings.
func (c *Conn) refuse(pk proto.Packet) {
	if c.nn == nil {
		c.comp = bedrock.None{}
		c.b.EnableCompression(c.comp)
	}
	_ = c.WritePacket(pk)
	_ = c.Flush()
	_ = c.t.Close()
}

// login runs the login of a client: network settings, the login request,
// the resource packs.
func (c *Conn) login() error {
	pk, err := c.read(mc.IDRequestNetworkSettings)
	if err != nil {
		return err
	}
	// The layout of RequestNetworkSettings, NetworkSettings, Login and
	// PlayStatus is the same in every protocol: the protocol of a client is
	// read before it is known.
	n := pk.(*mc.RequestNetworkSettingsPacket).ClientProtocol
	p, status, ok := c.l.protocol(n)
	if !ok {
		_ = c.WritePacket(&mc.PlayStatusPacket{Status: status})
		_ = c.Flush()
		return fmt.Errorf("netconn: client speaks protocol %d, not one of %s", n, c.l.allowed())
	}
	c.proto = p
	threshold := c.l.batches.Threshold
	if threshold == 0 {
		threshold = 256
	}
	_ = c.WritePacket(&mc.NetworkSettingsPacket{
		CompressionThreshold: uint16(threshold),
		CompressionAlgorithm: c.l.cfg.Compression.Algorithm(),
	})
	if err := c.Flush(); err != nil {
		return err
	}
	c.comp = c.l.cfg.Compression
	c.b.EnableCompression(c.comp)

	if pk, err = c.read(mc.IDLogin); err != nil {
		return err
	}
	if n := pk.(*mc.LoginPacket).ClientProtocol; n != c.proto.Number {
		// BDS cannot be asked what it sends a client whose Login names
		// another protocol than it asked for: it is refused as outdated.
		_ = c.WritePacket(&mc.PlayStatusPacket{Status: mc.PlayStatusLoginFailedClient})
		_ = c.Flush()
		return fmt.Errorf("netconn: client logs in with protocol %d, not %d", n, c.proto.Number)
	}
	if err := c.authenticate(pk.(*mc.LoginPacket)); err != nil {
		_ = c.Flush()
		return err
	}
	if err := c.handshake(); err != nil {
		return err
	}
	return c.join()
}

// loginProxied runs the login of a player a proxy logged in, as the token
// of the proxy names it, then the resource packs.
func (c *Conn) loginProxied(t proxy.Token) error {
	c.comp = bedrock.None{}
	c.b.EnableCompression(c.comp)
	p, status, ok := c.l.protocol(t.Protocol)
	if !ok {
		_ = c.WritePacket(&mc.PlayStatusPacket{Status: status})
		_ = c.Flush()
		return fmt.Errorf("netconn: proxied client speaks protocol %d, not one of %s", t.Protocol, c.l.allowed())
	}
	c.proto = p
	if err := json.Unmarshal(t.Identity, &c.identity); err != nil {
		return fmt.Errorf("netconn: identity of proxied client: %w", err)
	}
	if err := json.Unmarshal(t.ClientData, &c.client); err != nil {
		return fmt.Errorf("netconn: client data of proxied client: %w", err)
	}
	c.xboxLive = t.XboxLive
	if err := c.admit(); err != nil {
		_ = c.Flush()
		return err
	}
	return c.join()
}

// join tells a client that logged in that it did and hands it the
// resource packs.
func (c *Conn) join() error {
	_ = c.WritePacket(&mc.PlayStatusPacket{Status: mc.PlayStatusLoginSuccess})
	_ = c.WritePacket(c.l.packsInfo())
	if err := c.Flush(); err != nil {
		return err
	}
	return c.sendPacks()
}

// handshake asks for the handshake that turns encryption on over RakNet,
// as BDS does over NetherNet too, where the connection is encrypted
// already: neither end turns anything on.
func (c *Conn) handshake() error {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	token, err := bedrocklogin.HandshakeToken(c.l.key, salt)
	if err != nil {
		return err
	}
	_ = c.WritePacket(&mc.ServerToClientHandshakePacket{JWT: []byte(token)})
	if err := c.Flush(); err != nil {
		return err
	}
	_, err = c.read(mc.IDClientToServerHandshake)
	return err
}

// authenticate checks the login request: the Xbox Live token if the server
// asks for it, the key the transport proved, and the server's own rules.
// The request is read by package login of the net module, which trusts
// none of it; the identity and the client data then pass the rules of the
// server, Validate.
func (c *Conn) authenticate(pk *mc.LoginPacket) error {
	ctx, cancel := context.WithTimeout(context.Background(), keysTimeout)
	defer cancel()
	l, err := bedrocklogin.Parse(ctx, pk.ConnectionRequest, c.l.keys, time.Now())
	if err != nil {
		return fmt.Errorf("netconn: parse login request: %w", err)
	}
	c.identity = bedrocklogin.Identity{
		XUID:           l.Identity.XUID,
		Identity:       l.Identity.Identity,
		DisplayName:    l.Identity.DisplayName,
		TitleID:        l.Identity.TitleID,
		PlayFabID:      l.Identity.PlayFabID,
		PlayFabTitleID: l.Identity.PlayFabTitleID,
	}
	if err := json.Unmarshal(l.ClientDataJSON, &c.client); err != nil {
		return fmt.Errorf("netconn: client data: %w", err)
	}
	c.client.ServerAddress = l.ClientData.ServerAddress
	if pub := c.nn.PublicKey(); pub != nil && !l.Key.Equal(pub) {
		// The transport proved another key: a login replayed elsewhere.
		_ = c.WritePacket(&mc.DisconnectPacket{Reason: mc.DisconnectReasonNotAuthenticated})
		return errors.New("netconn: login key is not the key of the transport identity")
	}
	c.xboxLive = l.XboxLive
	return c.admit()
}

// admit decides whether a client that logged in, with Xbox Live or not,
// may join: the rules of the server, Validate, then Allow, then whether a
// player slot is free, or the client bypasses the limit of players.
func (c *Conn) admit() error {
	if validate := c.l.cfg.Validate; validate != nil {
		if err := validate(c.identity, c.client); err != nil {
			return fmt.Errorf("netconn: validate login: %w", err)
		}
	}
	if !c.xboxLive && !c.l.cfg.AuthenticationDisabled {
		_ = c.WritePacket(&mc.DisconnectPacket{Message: text.Colourf("<red>You must be logged in with XBOX Live to join.</red>")})
		return errors.New("netconn: client is not logged in with Xbox Live")
	}
	if allow := c.l.cfg.Allow; allow != nil {
		if reason, ok := allow(c.RemoteAddr(), c.identity, c.client, c.xboxLive); !ok {
			_ = c.WritePacket(&mc.DisconnectPacket{Reason: mc.DisconnectReasonKicked, Message: reason})
			return DisconnectError("refused: " + reason)
		}
	}
	if !c.l.claim(c) {
		loginsFull.Inc()
		_ = c.WritePacket(&mc.PlayStatusPacket{Status: mc.PlayStatusLoginFailedServerFull})
		return DisconnectError("refused: the server is full")
	}
	return nil
}

// packsInfo returns the resource packs offered.
func (l *Listener) packsInfo() *mc.ResourcePacksInfoPacket {
	pk := &mc.ResourcePacksInfoPacket{TexturePackRequired: l.cfg.TexturePacksRequired}
	for _, pack := range l.cfg.ResourcePacks {
		info := mc.TexturePackInfo{UUID: pack.UUID(), Version: pack.Version(), Size: uint64(pack.Len()), DownloadURL: pack.DownloadURL()}
		if pack.Encrypted() {
			info.ContentKey = pack.ContentKey()
			info.ContentIdentity = pack.Manifest().Header.UUID.String()
		}
		pk.TexturePacks = append(pk.TexturePacks, info)
	}
	return pk
}

type packStage uint8

const (
	packStageAwaitingResponse packStage = iota
	packStageSendingChunks
	packStageAwaitingCompleted
)

type packTransfer struct {
	c       *Conn
	stage   packStage
	queue   []*resource.Pack
	current *resource.Pack
	offset  uint64
	buf     []byte
}

func (p *packTransfer) next() error {
	if len(p.queue) == 0 {
		return errors.New("netconn: no resource pack left to send")
	}
	p.current, p.offset, p.queue = p.queue[0], 0, p.queue[1:]
	checksum := p.current.Checksum()
	_ = p.c.WritePacket(&mc.ResourcePackDataInfoPacket{
		UUID:          p.current.UUID().String() + "_" + p.current.Version(),
		DataChunkSize: packChunkSize,
		ChunkCount:    uint32(p.current.DataChunkCount(packChunkSize)),
		Size:          uint64(p.current.Len()),
		Hash:          checksum[:],
		PackType:      packType(p.current),
	})
	return p.c.Flush()
}

func (p *packTransfer) handleResponse(pk *mc.ResourcePackClientResponsePacket) (done bool, err error) {
	switch pk.Response {
	case mc.PackResponseRefused:
		return false, DisconnectError("refused the resource packs")
	case mc.PackResponseSendPacks:
		if p.stage != packStageAwaitingResponse {
			return false, errors.New("netconn: repeated resource pack download request")
		}
		if p.queue, err = p.c.l.packs(pk.PacksToDownload); err != nil {
			return false, err
		}
		if len(p.queue) == 0 {
			return false, errors.New("netconn: no resource pack left to send")
		}
		p.stage = packStageSendingChunks
		return false, p.next()
	case mc.PackResponseAllPacksDownloaded:
		if p.stage == packStageAwaitingCompleted {
			return false, errors.New("netconn: repeated resource pack downloaded response")
		}
		if p.stage == packStageSendingChunks && (p.current == nil || p.offset < uint64(p.current.Len()) || len(p.queue) > 0) {
			return false, errors.New("netconn: client declared packs downloaded before transfer finished")
		}
		p.stage = packStageAwaitingCompleted
		_ = p.c.WritePacket(p.c.l.packStack(p.c.proto))
		return false, p.c.Flush()
	case mc.PackResponseCompleted:
		if p.stage != packStageAwaitingCompleted {
			return false, errors.New("netconn: premature resource pack completion")
		}
		return true, nil
	default:
		return false, fmt.Errorf("netconn: unknown resource pack response %d", pk.Response)
	}
}

func (p *packTransfer) handleChunk(pk *mc.ResourcePackChunkRequestPacket) error {
	id, _, _ := strings.Cut(pk.UUID, "_")
	if p.stage != packStageSendingChunks || pk.ChunkIndex < 0 || p.current == nil || p.current.UUID().String() != id || p.offset >= uint64(p.current.Len()) || uint64(pk.ChunkIndex)*packChunkSize != p.offset {
		return fmt.Errorf("netconn: unexpected request for chunk %d of resource pack %s", pk.ChunkIndex, pk.UUID)
	}
	if p.buf == nil {
		p.buf = make([]byte, packChunkSize)
	}
	n, err := p.current.ReadAt(p.buf, int64(p.offset))
	if err != nil && n == 0 {
		return fmt.Errorf("netconn: read resource pack: %w", err)
	}
	_ = p.c.WritePacket(&mc.ResourcePackChunkDataPacket{UUID: pk.UUID, ChunkIndex: uint32(pk.ChunkIndex), DataOffset: p.offset, Data: p.buf[:n]})
	if err := p.c.Flush(); err != nil {
		return err
	}
	if p.offset += uint64(n); p.offset >= uint64(p.current.Len()) && len(p.queue) > 0 {
		return p.next()
	}
	return nil
}

// sendPacks hands the client the resource packs it asks for, then the
// stack of packs, until it completes the login.
func (c *Conn) sendPacks() error {
	tr := packTransfer{c: c}
	for {
		pk, err := c.read(mc.IDResourcePackClientResponse, mc.IDClientCacheStatus, mc.IDResourcePackChunkRequest)
		if err != nil {
			return err
		}
		switch pk := pk.(type) {
		case *mc.ClientCacheStatusPacket:
			c.cacheEnabled.Store(pk.Enabled)
		case *mc.ResourcePackClientResponsePacket:
			done, err := tr.handleResponse(pk)
			if err != nil || done {
				return err
			}
		case *mc.ResourcePackChunkRequestPacket:
			if err := tr.handleChunk(pk); err != nil {
				return err
			}
		}
	}
}

// packs returns the resource packs a client asks for by UUID, with or
// without a version, deduplicated in request order.
func (l *Listener) packs(ids []string) ([]*resource.Pack, error) {
	var out []*resource.Pack
	seen := make(map[*resource.Pack]struct{}, len(ids))
	for _, id := range ids {
		uuid, version, _ := strings.Cut(id, "_")
		found := false
		for _, pack := range l.cfg.ResourcePacks {
			if pack.UUID().String() == uuid && (version == "" || version == pack.Version()) {
				if _, dup := seen[pack]; !dup {
					seen[pack] = struct{}{}
					out = append(out, pack)
				}
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("netconn: client asks for unknown resource pack %s", id)
		}
	}
	return out, nil
}

// packStack returns the stack of resource packs a client of a protocol is
// sent: the server's, then the ones every client has, as gophertunnel lists
// them, on the version of the game the protocol tells its clients.
func (l *Listener) packStack(p *versions.Protocol) *mc.ResourcePackStackPacket {
	pk := &mc.ResourcePackStackPacket{BaseGameVersion: p.Version, Experiments: []mc.ExperimentData{{Name: "cameras", Enabled: true}}}
	for _, pack := range l.cfg.ResourcePacks {
		pk.TexturePacks = append(pk.TexturePacks, mc.StackResourcePack{UUID: pack.UUID().String(), Version: pack.Version()})
	}
	for _, p := range builtinPacks {
		pk.TexturePacks = append(pk.TexturePacks, mc.StackResourcePack{UUID: p[0], Version: p[1]})
	}
	return pk
}

// builtinPacks are the resource packs every client has, by UUID and
// version.
var builtinPacks = [][2]string{
	{"d34cfa4b-2ad1-453d-a0db-668b429a3ea0", "1.26.40"},
	{"b41c2785-c512-4a49-af56-3a87afd47c57", "1.21.30"},
	{"a4df0cb3-17be-4163-88d7-fcf7002b935d", "1.21.20"},
	{"d19adffe-a2e1-4b02-8436-ca4583368c89", "1.21.10"},
	{"85d5603d-2824-4b21-8044-34f441f4fce1", "1.21.0"},
	{"e977cd13-0a11-4618-96fb-03dfe9c43608", "1.20.60"},
	{"0674721c-a0aa-41a1-9ba8-1ed33ea3e7ed", "1.20.50"},
	{"0fba4063-dba1-4281-9b89-ff9390653530", "1.0.0"},
}

// packType returns the type of a resource pack, as ResourcePackDataInfo
// names it.
func packType(pack *resource.Pack) byte {
	switch {
	case pack.HasWorldTemplate():
		return mc.ResourcePackTypeWorldTemplate
	case pack.HasTextures() && (pack.HasBehaviours() || pack.HasScripts()):
		return mc.ResourcePackTypeAddon
	case !pack.HasTextures() && (pack.HasBehaviours() || pack.HasScripts()):
		return mc.ResourcePackTypeBehaviour
	case pack.HasTextures():
		return mc.ResourcePackTypeResources
	}
	return mc.ResourcePackTypeSkins
}
