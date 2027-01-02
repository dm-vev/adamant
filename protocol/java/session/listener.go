package session

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/codec"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	javatext "github.com/dm-vev/adamant/protocol/java/text"
	"github.com/dm-vev/adamant/server"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/identity"
	"github.com/dm-vev/adamant/server/logging"
	"github.com/dm-vev/adamant/server/player/skin"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/google/uuid"
	"golang.org/x/text/language"
)

const (
	loginConfigTimeout       = 30 * time.Second
	maxConcurrentHandshakes  = 64
	maxConcurrentLoginsPerIP = 8
	maxIgnoredPackets        = 32
	maxLoginConfigPacket     = 32 << 10
	maxC2SPlayPacket         = 1 << 20
	hasJoinedGlobalRate      = 32.0
	hasJoinedGlobalBurst     = 64.0
	hasJoinedPerIPRate       = 4.0
	hasJoinedPerIPBurst      = 8.0
	maxHasJoinedIPs          = 4096
	hasJoinedSweepInterval   = 30 * time.Second
	hasJoinedEntryTTL        = 2 * time.Minute
	rejectWriteTimeout       = 250 * time.Millisecond
	initialPlayWriteTimeout  = 5 * time.Second
)

// Listener implements server.Listener for Java Edition 26.3 (protocol 777),
// running the Login and Configuration state machines before handing clients
// to the server.
type Listener struct {
	jl        *java.Listener
	conf      ListenConfig
	key       *java.ServerKey
	x25519Key *java.X25519ServerKey
	sessions  *java.SessionClient

	ctx    context.Context
	cancel context.CancelFunc
	ready  chan client.Join
	done   chan struct{}
	once   sync.Once
	wg     sync.WaitGroup

	slotsMu      sync.Mutex
	activeSlots  int
	handshakeSem chan struct{}

	loginIPMu          sync.Mutex
	loginByIP          map[string]int
	hasJoinedMu        sync.Mutex
	hasJoinedGlob      tokenBucket
	hasJoinedIP        map[string]*ipRateBucket
	hasJoinedLastSweep time.Time
}

type ipRateBucket struct {
	bucket tokenBucket
	last   time.Time
}

// Listen starts a Java Edition TCP listener at addr and pre-warms conf.Blocks if set.
func Listen(addr string, conf ListenConfig) (*Listener, error) {
	if conf.Log == nil {
		conf.Log = slog.Default()
	}
	conf.Log = logging.Sub(conf.Log, logging.Network)
	if len(conf.Allowed) == 0 {
		conf.Allowed = versions.Configurable()
	}
	if conf.Primary == nil {
		conf.Primary = versions.NewestPrimary()
	}
	if conf.Blocks != nil {
		for _, p := range conf.Allowed {
			warmBlockMapForProtocol(p.Table(), conf.Blocks)
		}
	}
	var key *java.ServerKey
	var x25519Key *java.X25519ServerKey
	if conf.AuthEnabled {
		var err error
		if key, err = java.GenerateServerKey(); err != nil {
			return nil, fmt.Errorf("listen for Java Edition: %w", err)
		}
		if x25519Key, err = java.GenerateX25519ServerKey(); err != nil {
			return nil, fmt.Errorf("listen for Java Edition: %w", err)
		}
	}
	sc := buildSessionClient(conf)
	jl, err := java.Listen(addr, conf.StatusProvider)
	if err != nil {
		return nil, fmt.Errorf("listen for Java Edition: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &Listener{
		jl:           jl,
		conf:         conf,
		key:          key,
		x25519Key:    x25519Key,
		sessions:     sc,
		ctx:          ctx,
		cancel:       cancel,
		ready:        make(chan client.Join, 32),
		done:         make(chan struct{}),
		handshakeSem: make(chan struct{}, maxConcurrentHandshakes),
		loginByIP:    make(map[string]int),
		hasJoinedIP:  make(map[string]*ipRateBucket),
	}
	l.wg.Add(1)
	go l.acceptLoop()
	if conf.AuthEnabled && conf.SessionHTTPClient == nil && (conf.SessionServerURL == "" || conf.SessionServerURL == java.DefaultSessionServerURL) {
		l.wg.Add(1)
		go func() {
			defer l.wg.Done()
			l.sessions.Warm(l.ctx)
		}()
	}
	conf.Log.Info("Clients of Java Edition see the server.", "addr", jl.Addr())
	return l, nil
}

func buildSessionClient(conf ListenConfig) *java.SessionClient {
	sc := java.NewSessionClient()
	if conf.SessionServerURL != "" {
		sc.BaseURL = conf.SessionServerURL
	}
	if conf.SessionHTTPClient != nil {
		sc.HTTPClient = conf.SessionHTTPClient
	}
	return sc
}

// Accept blocks until the next configured Java client is ready to join, or the listener closes.
func (l *Listener) Accept() (client.Join, error) {
	select {
	case j := <-l.ready:
		return j, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// Close shuts down the listener and waits for active handshake goroutines to stop.
func (l *Listener) Close() error {
	l.once.Do(func() {
		close(l.done)
		l.cancel()
		_ = l.jl.Close()
		l.wg.Wait()
		for {
			select {
			case c := <-l.ready:
				if c != nil {
					c.Reject(text.Literal("Server closed"))
				}
			default:
				return
			}
		}
	})
	return nil
}

// Addr returns the local TCP address of the listener.
func (l *Listener) Addr() net.Addr {
	return l.jl.Addr()
}

// GameVersions returns the primary and joinable Java Edition game versions.
func (l *Listener) GameVersions() (string, []string) {
	primary := versions.NewestPrimary()
	if l.conf.Primary != nil {
		primary = l.conf.Primary
	}
	allowed := l.conf.Allowed
	if len(allowed) == 0 {
		allowed = versions.Configurable()
	}
	joinable := make([]string, len(allowed))
	for i, p := range allowed {
		joinable[i] = p.Range()
	}
	return primary.Version, joinable
}

func (l *Listener) matchProtocol(num int32) *versions.Protocol {
	for _, p := range l.conf.Allowed {
		if p != nil && p.Number == num {
			return p
		}
	}
	return nil
}

func writeWirePacket(wire *codec.Codec, conn *java.Conn, state codec.State, pk v777.Packet) error {
	if wire == nil {
		wire = codec.V777
	}
	return wire.WritePacket(conn, state, pk)
}

func loginRemoteIP(addr net.Addr) string {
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

func (l *Listener) acquireLoginIP(ip string) bool {
	l.loginIPMu.Lock()
	defer l.loginIPMu.Unlock()
	if l.loginByIP[ip] >= maxConcurrentLoginsPerIP {
		return false
	}
	l.loginByIP[ip]++
	return true
}

func (l *Listener) releaseLoginIP(ip string) {
	l.loginIPMu.Lock()
	if n := l.loginByIP[ip]; n <= 1 {
		delete(l.loginByIP, ip)
	} else {
		l.loginByIP[ip] = n - 1
	}
	l.loginIPMu.Unlock()
}

func (l *Listener) allowHasJoined(addr net.Addr) bool {
	now := time.Now()
	ip := loginRemoteIP(addr)
	l.hasJoinedMu.Lock()
	defer l.hasJoinedMu.Unlock()
	if entry := l.hasJoinedIP[ip]; entry != nil {
		if !entry.bucket.canAllow(now, hasJoinedPerIPRate, hasJoinedPerIPBurst) {
			return false
		}
		if !l.hasJoinedGlob.allow(now, hasJoinedGlobalRate, hasJoinedGlobalBurst) {
			return false
		}
		entry.last = now
		entry.bucket.tokens--
		return true
	}
	if !l.hasJoinedGlob.canAllow(now, hasJoinedGlobalRate, hasJoinedGlobalBurst) {
		return false
	}
	l.ensureHasJoinedCapacityLocked(now)
	if !l.hasJoinedGlob.allow(now, hasJoinedGlobalRate, hasJoinedGlobalBurst) {
		return false
	}
	entry := &ipRateBucket{last: now}
	entry.bucket.allow(now, hasJoinedPerIPRate, hasJoinedPerIPBurst)
	l.hasJoinedIP[ip] = entry
	return true
}

func (l *Listener) ensureHasJoinedCapacityLocked(now time.Time) {
	atCap := len(l.hasJoinedIP) >= maxHasJoinedIPs
	shouldSweep := atCap || (len(l.hasJoinedIP) > 256 && (l.hasJoinedLastSweep.IsZero() || now.Sub(l.hasJoinedLastSweep) >= hasJoinedSweepInterval))
	if shouldSweep {
		l.hasJoinedLastSweep = now
		for k, v := range l.hasJoinedIP {
			if now.Sub(v.last) > hasJoinedEntryTTL {
				delete(l.hasJoinedIP, k)
			}
		}
	}
	if len(l.hasJoinedIP) < maxHasJoinedIPs {
		return
	}
	var oldestKey string
	var oldestTime time.Time
	first := true
	for k, v := range l.hasJoinedIP {
		if first || v.last.Before(oldestTime) {
			oldestKey = k
			oldestTime = v.last
			first = false
		}
	}
	if !first {
		delete(l.hasJoinedIP, oldestKey)
	}
}

func (l *Listener) acceptLoop() {
	defer l.wg.Done()
	defer func() {
		if r := recover(); r != nil {
			if l.conf.Log != nil {
				l.conf.Log.Error("Java acceptLoop panicked", "panic", r)
			}
			go func() { _ = l.Close() }()
		}
	}()
	for {
		login, err := l.jl.Accept()
		if err != nil {
			return
		}
		select {
		case l.handshakeSem <- struct{}{}:
		default:
			_ = login.Conn.Close()
			continue
		}
		ip := loginRemoteIP(login.Conn.RemoteAddr())
		if !l.acquireLoginIP(ip) {
			<-l.handshakeSem
			_ = login.Conn.Close()
			continue
		}
		l.wg.Add(1)
		go func() {
			defer func() {
				l.releaseLoginIP(ip)
				<-l.handshakeSem
				l.wg.Done()
			}()
			l.handleLogin(login)
		}()
	}
}

func (l *Listener) handleLogin(login *java.Login) {
	defer login.Release()
	conn := login.Conn
	conn.SetMaxUncompressedPacket(maxLoginConfigPacket)
	_ = conn.SetDeadline(time.Now().Add(loginConfigTimeout))
	loginCtx, loginCancel := context.WithTimeout(l.ctx, loginConfigTimeout)
	var handedOff bool
	stopClose := context.AfterFunc(loginCtx, func() {
		_ = conn.Close()
	})
	defer func() {
		if r := recover(); r != nil {
			l.conf.Log.Error("Java handleLogin panicked", "panic", r, "name", login.Name)
		}
		stopClose()
		loginCancel()
		if !handedOff {
			_ = conn.Close()
		}
	}()

	proto := l.matchProtocol(login.Protocol)
	if proto == nil {
		disconnectLogin(conn, l.conf.Primary.Wire, "Outdated client! Please use Minecraft: Java Edition "+versions.RangeString(l.conf.Allowed)+".")
		return
	}
	id, wireProfile, ok := l.authenticateLogin(loginCtx, login, proto)
	if !ok {
		return
	}
	if !l.admitPlayer(conn, proto, id) {
		return
	}
	slotReleased := false
	releaseSlot := l.slotReleaser(&slotReleased)
	if !l.finishLoginPhase(conn, proto, wireProfile) {
		releaseSlot()
		return
	}
	info, ok := l.runConfigurationExchange(conn, proto)
	if !ok {
		releaseSlot()
		return
	}

	j := &javaJoin{
		l:           l,
		conn:        conn,
		proto:       proto,
		id:          id,
		profile:     client.Profile{SelfSignedID: id.UUID.String()},
		wireProfile: wireProfile,
		clientInfo:  info,
		releaseFn:   releaseSlot,
	}
	if !stopClose() {
		j.Reject(text.Literal("Timed out joining server."))
		return
	}
	_ = conn.SetDeadline(time.Time{})
	select {
	case l.ready <- j:
		handedOff = true
	case <-loginCtx.Done():
		j.Reject(text.Literal("Timed out joining server."))
	case <-l.done:
		j.Reject(text.Literal("Server closed."))
	}
}

func (l *Listener) authenticateLogin(ctx context.Context, login *java.Login, proto *versions.Protocol) (client.Identity, v777.GameProfile, bool) {
	if !l.conf.AuthEnabled {
		if _, err := identity.OfName(login.Name); err != nil {
			disconnectLogin(login.Conn, proto.Wire, "Invalid username.")
			return client.Identity{}, v777.GameProfile{}, false
		}
		offUID := java.OfflineUUID(login.Name)
		id := client.Identity{Name: login.Name, UUID: uuid.UUID(offUID)}
		return id, v777.GameProfile{ID: offUID, Name: login.Name}, true
	}

	if proto.Number >= 778 {
		return l.authenticateLogin264(ctx, login, proto)
	}

	verifyToken, err := java.GenerateVerifyToken()
	if err != nil {
		disconnectLogin(login.Conn, proto.Wire, "Internal authentication error.")
		return client.Identity{}, v777.GameProfile{}, false
	}
	hello := &v777.LoginHelloS2CPacket{
		PublicKey:          l.key.PublicDER,
		Challenge:          verifyToken,
		ShouldAuthenticate: true,
	}
	if err := writeWirePacket(proto.Wire, login.Conn, codec.StateLogin, hello); err != nil {
		return client.Identity{}, v777.GameProfile{}, false
	}
	keyPk, ok := readExpectedLoginKey(login.Conn, proto.Wire)
	if !ok {
		return client.Identity{}, v777.GameProfile{}, false
	}
	secret, err := l.key.VerifyEncryptionResponse(keyPk.KeyBytes, keyPk.EncryptedChallenge, verifyToken)
	if err != nil {
		disconnectLogin(login.Conn, proto.Wire, "Failed to verify encryption.")
		return client.Identity{}, v777.GameProfile{}, false
	}
	if err := login.Conn.EnableEncryption(secret); err != nil {
		return client.Identity{}, v777.GameProfile{}, false
	}

	if !l.allowHasJoined(login.Conn.RemoteAddr()) {
		disconnectLogin(login.Conn, proto.Wire, "Too many login attempts. Please wait and try again.")
		return client.Identity{}, v777.GameProfile{}, false
	}
	serverHash := java.ServerHash("", secret, l.key.PublicDER)
	gp, err := l.sessions.HasJoined(ctx, login.Name, serverHash, "")
	if err != nil {
		l.conf.Log.Debug("Java session verification failed", "name", login.Name, "err", err)
		disconnectLogin(login.Conn, proto.Wire, "Failed to verify username!")
		return client.Identity{}, v777.GameProfile{}, false
	}
	uid := uuid.UUID(gp.UUID)
	if _, err := identity.OfJavaUUID(uid); err != nil {
		disconnectLogin(login.Conn, proto.Wire, "Invalid Mojang account UUID.")
		return client.Identity{}, v777.GameProfile{}, false
	}
	return client.Identity{Name: gp.Name, UUID: uid, Authenticated: true}, toWireProfile(gp), true
}

func (l *Listener) authenticateLogin264(ctx context.Context, login *java.Login, proto *versions.Protocol) (client.Identity, v777.GameProfile, bool) {
	salt, err := java.GenerateLoginSalt()
	if err != nil {
		disconnectLogin(login.Conn, proto.Wire, "Internal authentication error.")
		return client.Identity{}, v777.GameProfile{}, false
	}
	const serverName = "server"
	keyReq := &codec.LoginKeyS2C264Packet{
		Salt:               salt,
		ServerID:           serverName,
		ServerKey:          l.x25519Key.PublicDER,
		ShouldAuthenticate: true,
	}
	if err := writeWirePacket(proto.Wire, login.Conn, codec.StateLogin, keyReq); err != nil {
		return client.Identity{}, v777.GameProfile{}, false
	}
	keyResp, ok := readExpectedLoginPacket264[*codec.LoginKeyC2S264Packet](login.Conn, proto.Wire)
	if !ok {
		return client.Identity{}, v777.GameProfile{}, false
	}
	keys, err := l.x25519Key.DeriveServerSessionKeys264(keyResp.ClientKey, login.Name, serverName, proto.Number, salt, true)
	if err != nil {
		disconnectLogin(login.Conn, proto.Wire, "Failed to verify encryption.")
		return client.Identity{}, v777.GameProfile{}, false
	}
	if err := keys.VerifyIntegritySignature(keyResp.Signature[:]); err != nil {
		disconnectLogin(login.Conn, proto.Wire, "Failed to verify encryption.")
		return client.Identity{}, v777.GameProfile{}, false
	}
	if !l.allowHasJoined(login.Conn.RemoteAddr()) {
		disconnectLogin(login.Conn, proto.Wire, "Too many login attempts. Please wait and try again.")
		return client.Identity{}, v777.GameProfile{}, false
	}
	gp, err := l.sessions.HasJoined(ctx, login.Name, keys.AuthDigest, "")
	if err != nil {
		l.conf.Log.Debug("Java session verification failed", "name", login.Name, "err", err)
		disconnectLogin(login.Conn, proto.Wire, "Failed to verify username!")
		return client.Identity{}, v777.GameProfile{}, false
	}
	uid := uuid.UUID(gp.UUID)
	if _, err := identity.OfJavaUUID(uid); err != nil {
		disconnectLogin(login.Conn, proto.Wire, "Invalid Mojang account UUID.")
		return client.Identity{}, v777.GameProfile{}, false
	}
	if err := writeWirePacket(proto.Wire, login.Conn, codec.StateLogin, &codec.LoginApplyOptionsPacket{
		Options: codec.LoginOptionEncryption,
	}); err != nil {
		return client.Identity{}, v777.GameProfile{}, false
	}
	if _, ok := readExpectedLoginPacket264[*codec.LoginOptionsAppliedPacket](login.Conn, proto.Wire); !ok {
		return client.Identity{}, v777.GameProfile{}, false
	}
	if err := login.Conn.EnableEncryptionPair(
		keys.ClientToServerKey[:],
		keys.ClientToServerIV[:],
		keys.ServerToClientKey[:],
		keys.ServerToClientIV[:],
	); err != nil {
		return client.Identity{}, v777.GameProfile{}, false
	}
	return client.Identity{Name: gp.Name, UUID: uid, Authenticated: true}, toWireProfile(gp), true
}

func readExpectedLoginPacket264[T v777.Packet](conn *java.Conn, wire *codec.Codec) (T, bool) {
	var zero T
	ignored := 0
	for {
		id, body, err := conn.ReadPacketMax(maxLoginConfigPacket)
		if err != nil {
			return zero, false
		}
		pk, derr := wire.DecodePacket(codec.StateLogin, id, body)
		if derr != nil {
			return zero, false
		}
		if match, ok := pk.(T); ok {
			return match, true
		}
		if pk != nil && pk.ID() == v777.LoginC2SCookieResp {
			ignored++
			if ignored > maxIgnoredPackets {
				return zero, false
			}
			continue
		}
		return zero, false
	}
}

func readExpectedLoginKey(conn *java.Conn, wire *codec.Codec) (v777.LoginKeyPacket, bool) {
	ignored := 0
	for {
		id, body, err := conn.ReadPacketMax(maxLoginConfigPacket)
		if err != nil {
			return v777.LoginKeyPacket{}, false
		}
		if wire != nil {
			pk, derr := wire.DecodePacket(codec.StateLogin, id, body)
			if derr != nil {
				return v777.LoginKeyPacket{}, false
			}
			if keyPk, ok := pk.(*v777.LoginKeyPacket); ok {
				return *keyPk, true
			}
			if pk != nil {
				if pk.ID() == v777.LoginC2SCookieResp {
					ignored++
					if ignored > maxIgnoredPackets {
						return v777.LoginKeyPacket{}, false
					}
					continue
				}
				return v777.LoginKeyPacket{}, false
			}
		}
		if id == v777.LoginC2SCookieResp {
			ignored++
			if ignored > maxIgnoredPackets {
				return v777.LoginKeyPacket{}, false
			}
			continue
		}
		if id != v777.LoginC2SKey {
			return v777.LoginKeyPacket{}, false
		}
		r := java.NewReader(body)
		var pk v777.LoginKeyPacket
		pk.Decode(r)
		if r.Err() != nil || r.Len() != 0 {
			return v777.LoginKeyPacket{}, false
		}
		return pk, true
	}
}

func toWireProfile(gp *java.GameProfile) v777.GameProfile {
	props := make([]v777.ProfileProperty, len(gp.Properties))
	for i, p := range gp.Properties {
		var sig java.Optional[string]
		if p.Signature != "" {
			sig = java.Some(p.Signature)
		}
		props[i] = v777.ProfileProperty{Name: p.Name, Value: p.Value, Signature: sig}
	}
	return v777.GameProfile{ID: gp.UUID, Name: gp.Name, Properties: props}
}

func (l *Listener) admitPlayer(conn *java.Conn, proto *versions.Protocol, id client.Identity) bool {
	if err := server.ValidateName(id); err != nil {
		disconnectLogin(conn, proto.Wire, "Invalid username: "+err.Error())
		return false
	}
	prof := client.Profile{SelfSignedID: id.UUID.String()}
	if l.conf.Allower != nil {
		if msg, ok := l.conf.Allower.Allow(conn.RemoteAddr(), id, prof); !ok {
			if msg == "" {
				msg = "You are not allowed to join this server."
			}
			disconnectLogin(conn, proto.Wire, msg)
			return false
		}
	}
	if !l.acquireSlot(id) {
		disconnectLogin(conn, proto.Wire, "The server is full.")
		return false
	}
	return true
}

func (l *Listener) acquireSlot(id client.Identity) bool {
	l.slotsMu.Lock()
	defer l.slotsMu.Unlock()
	if l.conf.MaxPlayers > 0 && l.activeSlots >= l.conf.MaxPlayers {
		if b, ok := l.conf.Allower.(server.PlayerLimitBypasser); !ok || !b.BypassesPlayerLimit(id) {
			return false
		}
	}
	l.activeSlots++
	return true
}

func (l *Listener) slotReleaser(released *bool) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			*released = true
			l.slotsMu.Lock()
			l.activeSlots--
			l.slotsMu.Unlock()
		})
	}
}

func (l *Listener) finishLoginPhase(conn *java.Conn, proto *versions.Protocol, wp v777.GameProfile) bool {
	is264 := proto.Number >= 778
	var opts uint8
	if l.conf.CompressionThreshold >= 0 {
		if err := writeWirePacket(proto.Wire, conn, codec.StateLogin, &v777.LoginCompressionPacket{
			Threshold: int32(l.conf.CompressionThreshold),
		}); err != nil {
			return false
		}
		if is264 {
			opts |= codec.LoginOptionCompression
		} else {
			conn.SetCompression(l.conf.CompressionThreshold)
		}
	}
	var sid [16]byte
	_, _ = rand.Read(sid[:])
	var finishPk v777.Packet = &v777.LoginFinishedPacket{Profile: wp, SessionID: sid}
	if is264 {
		finishPk = &codec.LoginFinished264Packet{Profile: wp, SessionID: sid, Options: opts}
	}
	if err := writeWirePacket(proto.Wire, conn, codec.StateLogin, finishPk); err != nil {
		return false
	}
	ignored := 0
	for {
		id, body, err := conn.ReadPacketMax(maxLoginConfigPacket)
		if err != nil {
			return false
		}
		if proto.Wire != nil {
			pk, derr := proto.Wire.DecodePacket(codec.StateLogin, id, body)
			if derr != nil {
				return false
			}
			if pk != nil {
				switch pk.ID() {
				case v777.LoginC2SAcknowledged:
					if is264 && opts&codec.LoginOptionCompression != 0 {
						conn.SetCompression(l.conf.CompressionThreshold)
					}
					return true
				case v777.LoginC2SCookieResp:
					ignored++
					if ignored > maxIgnoredPackets {
						return false
					}
					continue
				default:
					return false
				}
			}
		}
		if id == v777.LoginC2SCookieResp {
			ignored++
			if ignored > maxIgnoredPackets {
				return false
			}
			continue
		}
		if id == v777.LoginC2SAcknowledged && len(body) == 0 {
			if is264 && opts&codec.LoginOptionCompression != 0 {
				conn.SetCompression(l.conf.CompressionThreshold)
			}
			return true
		}
		return false
	}
}

func (l *Listener) runConfigurationExchange(conn *java.Conn, proto *versions.Protocol) (v777.ConfigClientInformationPacket, bool) {
	brand := &v777.ConfigCustomPayloadS2CPacket{
		Channel: "minecraft:brand",
		Data:    java.AppendString(nil, "Adamant"),
	}
	if err := writeWirePacket(proto.Wire, conn, codec.StateConfig, brand); err != nil {
		return v777.ConfigClientInformationPacket{}, false
	}
	core := proto.Table().CoreKnownPack()
	kp := &v777.ConfigSelectKnownPacksS2CPacket{
		Packs: []v777.KnownPack{{Namespace: core.Namespace, ID: core.ID, Version: core.Version}},
	}
	if err := writeWirePacket(proto.Wire, conn, codec.StateConfig, kp); err != nil {
		return v777.ConfigClientInformationPacket{}, false
	}

	info := defaultClientInfo()
	var clientPacks []javadata.KnownPack
	ignored := 0
	for {
		id, body, err := conn.ReadPacketMax(maxLoginConfigPacket)
		if err != nil {
			return info, false
		}
		handled, packs, ok := handleConfigPacket(proto.Wire, id, body, &info)
		if !ok {
			return info, false
		}
		if handled {
			clientPacks = packs
			break
		}
		ignored++
		if ignored > maxIgnoredPackets {
			return info, false
		}
	}

	if err := sendRegistriesAndTags(conn, proto, clientPacks); err != nil {
		return info, false
	}
	return info, true
}

func defaultClientInfo() v777.ConfigClientInformationPacket {
	return v777.ConfigClientInformationPacket{
		Language:     "en_us",
		ViewDistance: defaultRadius,
		MainHand:     v777.ArmRight,
	}
}

func handleConfigPacket(wire *codec.Codec, id int32, body []byte, info *v777.ConfigClientInformationPacket) (gotKnownPacks bool, packs []javadata.KnownPack, ok bool) {
	if wire.CanonicalC2SID(codec.StateConfig, id) == v777.ConfigC2SCustomClickAction {
		return false, nil, true
	}
	if wire != nil {
		pk, derr := wire.DecodePacket(codec.StateConfig, id, body)
		if derr != nil {
			return false, nil, false
		}
		switch p := pk.(type) {
		case *v777.ConfigClientInformationPacket:
			*info = *p
			return false, nil, true
		case *v777.ConfigSelectKnownPacksC2SPacket:
			return true, convertKnownPacks(p.Packs), true
		}
		if pk != nil {
			return false, nil, true
		}
	}
	r := java.NewReader(body)
	switch id {
	case v777.ConfigC2SClientInformation:
		var pk v777.ConfigClientInformationPacket
		pk.Decode(r)
		if r.Err() != nil {
			return false, nil, false
		}
		*info = pk
		return false, nil, true
	case v777.ConfigC2SSelectKnownPacks:
		var pk v777.ConfigSelectKnownPacksC2SPacket
		pk.Decode(r)
		if r.Err() != nil {
			return false, nil, false
		}
		return true, convertKnownPacks(pk.Packs), true
	case v777.ConfigC2SKeepAlive, v777.ConfigC2SPong:
		return false, nil, true
	default:
		return false, nil, true
	}
}

func convertKnownPacks(wirePacks []v777.KnownPack) []javadata.KnownPack {
	packs := make([]javadata.KnownPack, len(wirePacks))
	for i, p := range wirePacks {
		packs[i] = javadata.KnownPack{Namespace: p.Namespace, ID: p.ID, Version: p.Version}
	}
	return packs
}

func sendRegistriesAndTags(conn *java.Conn, proto *versions.Protocol, knownPacks []javadata.KnownPack) error {
	for _, reg := range proto.Table().SynchronizedRegistries(knownPacks) {
		entries := make([]v777.PackedRegistryEntry, len(reg.Entries))
		for i, e := range reg.Entries {
			var data java.Optional[any]
			if len(e.Data) > 0 {
				data = java.Some[any](java.RawNetworkNBT(e.Data))
			}
			entries[i] = v777.PackedRegistryEntry{ID: e.Name, Data: data}
		}
		if err := writeWirePacket(proto.Wire, conn, codec.StateConfig, &v777.ConfigRegistryDataPacket{
			Registry: reg.Name,
			Entries:  entries,
		}); err != nil {
			return err
		}
	}

	return writeWirePacket(proto.Wire, conn, codec.StateConfig, buildUpdateTagsPacket(proto.Table()))
}

func buildUpdateTagsPacket(data *javadata.Table) *v777.ConfigUpdateTagsPacket {
	vanillaTags := data.VanillaTags()
	wireTags := make([]v777.RegistryTags, len(vanillaTags))
	for i, tr := range vanillaTags {
		entries := make([]v777.TagEntry, len(tr.Tags))
		for j, tag := range tr.Tags {
			ids := tag.IDs
			if tr.Registry == "minecraft:painting_variant" && tag.Name == "minecraft:placeable" {
				ids = nil
			}
			entries[j] = v777.TagEntry{Name: tag.Name, IDs: ids}
		}
		wireTags[i] = v777.RegistryTags{Registry: tr.Registry, Tags: entries}
	}
	return &v777.ConfigUpdateTagsPacket{Registries: wireTags}
}

func disconnectLogin(conn *java.Conn, wire *codec.Codec, msg string) {
	b, _ := json.Marshal(map[string]string{"text": msg})
	_ = conn.SetWriteDeadline(time.Now().Add(rejectWriteTimeout))
	_ = writeWirePacket(wire, conn, codec.StateLogin, &v777.LoginDisconnectPacket{ReasonJSON: string(b)})
	_ = conn.Close()
}

type javaJoin struct {
	l           *Listener
	conn        *java.Conn
	proto       *versions.Protocol
	id          client.Identity
	profile     client.Profile
	wireProfile v777.GameProfile
	clientInfo  v777.ConfigClientInformationPacket
	releaseFn   func()
	finishOnce  sync.Once
}

func (j *javaJoin) Login() client.Login {
	loc, _ := language.Parse(strings.ReplaceAll(j.clientInfo.Language, "_", "-"))
	if loc == language.Und {
		loc = language.English
	}
	return client.Login{
		Identity: j.id,
		Profile:  j.profile,
		Locale:   loc,
		Addr:     j.conn.RemoteAddr(),
	}
}

func (j *javaJoin) Reject(reason text.Text) {
	j.finishOnce.Do(func() {
		var wire *codec.Codec
		if j.proto != nil {
			wire = j.proto.Wire
		}
		if j.conn != nil {
			_ = j.conn.SetWriteDeadline(time.Now().Add(rejectWriteTimeout))
			_ = writeWirePacket(wire, j.conn, codec.StateConfig, &v777.ConfigDisconnectPacket{Reason: javatext.NBT(reason)})
			_ = j.conn.Close()
		}
		if j.releaseFn != nil {
			j.releaseFn()
		}
	})
}

func (j *javaJoin) Start(ctx context.Context, g client.Game) (client.Joining, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stopClose := context.AfterFunc(ctx, func() {
		_ = j.conn.Close()
	})
	defer stopClose()

	if err := j.runFinishConfiguration(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	s := j.newSession(g)

	var transferredSlot bool
	j.finishOnce.Do(func() {
		transferredSlot = true
		registerSessionCleanup(s, j.releaseFn)
	})
	if !transferredSlot {
		s.CloseConnection()
		return nil, net.ErrClosed
	}

	_ = j.conn.SetWriteDeadline(time.Now().Add(initialPlayWriteTimeout))
	if err := j.sendInitialPlayState(s, g); err != nil {
		s.CloseConnection()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if !stopClose() {
		s.CloseConnection()
		return nil, ctx.Err()
	}
	_ = j.conn.SetWriteDeadline(time.Time{})
	j.conn.SetMaxUncompressedPacket(maxC2SPlayPacket)
	return s, nil
}

func (j *javaJoin) runFinishConfiguration() (err error) {
	defer func() {
		if r := recover(); r != nil {
			if j.l != nil && j.l.conf.Log != nil {
				j.l.conf.Log.Error("Java finishConfiguration panicked", "panic", r, "name", j.id.Name)
			}
			_ = j.conn.Close()
			err = fmt.Errorf("java: finishConfiguration panicked: %v", r)
		}
	}()
	return j.finishConfiguration()
}

func (j *javaJoin) newSession(g client.Game) *Session {
	loc, _ := language.Parse(strings.ReplaceAll(j.clientInfo.Language, "_", "-"))
	opts := Options{
		Identity:      j.id,
		Profile:       j.profile,
		Properties:    j.wireProfile.Properties,
		Skin:          skin.Skin{},
		Locale:        loc,
		ViewDistance:  int32(j.clientInfo.ViewDistance),
		MainHand:      j.clientInfo.MainHand,
		SkinParts:     j.clientInfo.ModelCustomisation,
		HasClientInfo: true,
		Protocol:      j.proto,
	}
	var reg world.BlockRegistry
	if g.World != nil {
		reg = g.World.BlockRegistry()
	}
	return New(j.conn, Config{
		Log:            j.l.conf.Log,
		MaxChunkRadius: g.MaxChunkRadius,
		BlockRegistry:  reg,
		Roster:         g.Roster,
		Permissions:    g.PermissionsOf,
		RequestRole:    g.RequestRole,
		Protocol:       j.proto,
	}, opts)
}

func (j *javaJoin) finishConfiguration() error {
	var wire *codec.Codec
	if j.proto != nil {
		wire = j.proto.Wire
	}
	if err := writeWirePacket(wire, j.conn, codec.StateConfig, &v777.ConfigFinishPacket{}); err != nil {
		return err
	}
	ignored := 0
	for {
		id, body, err := j.conn.ReadPacketMax(maxLoginConfigPacket)
		if err != nil {
			return err
		}
		if wire.CanonicalC2SID(codec.StateConfig, id) == v777.ConfigC2SCustomClickAction {
			ignored++
			if ignored > maxIgnoredPackets {
				return fmt.Errorf("java: too many packets before finish configuration")
			}
			continue
		}
		if wire != nil {
			pk, derr := wire.DecodePacket(codec.StateConfig, id, body)
			if derr != nil {
				return derr
			}
			if pk != nil {
				if pk.ID() == v777.ConfigC2SFinishConfiguration {
					return nil
				}
				if ci, ok := pk.(*v777.ConfigClientInformationPacket); ok {
					j.clientInfo = *ci
				}
				ignored++
				if ignored > maxIgnoredPackets {
					return fmt.Errorf("java: too many packets before finish configuration")
				}
				continue
			}
		}
		if id == v777.ConfigC2SFinishConfiguration {
			return nil
		}
		_, _, ok := handleConfigPacket(wire, id, body, &j.clientInfo)
		if !ok {
			return fmt.Errorf("java: invalid config packet %#x during finish", id)
		}
		ignored++
		if ignored > maxIgnoredPackets {
			return fmt.Errorf("java: too many packets before finish configuration")
		}
	}
}

func (j *javaJoin) sendInitialPlayState(s *Session, g client.Game) error {
	w := g.World
	cp := chunkPosFromVec(g.Position)
	s.dimMu.Lock()
	s.dim = w.Dimension()
	s.spawnPos = w.Spawn()
	s.spawnDim = w.Dimension()
	if s.blockReg == nil {
		s.blockReg = w.BlockRegistry()
	}
	s.lastWorldSeed = w.Seed()
	s.hasWorldSeed = true
	s.lastChunkPos = cp
	s.dimMu.Unlock()

	maxPlayers := int32(j.l.conf.MaxPlayers)
	if maxPlayers <= 0 {
		maxPlayers = 20
	}
	gm := w.DefaultGameMode()
	s.cachedGameMode.Store(GameTypeFromMode(gm))
	diffID, _ := world.DifficultyID(w.Difficulty())
	spawn := w.Spawn()
	dimKey := dimensionIdentifier(w.Dimension())

	packets := []v777.Packet{
		&v777.PlayS2CLoginPacket{
			PlayerID:              selfEntityID,
			Hardcore:              w.GameRuleBool("hardcore"),
			Levels:                []string{"minecraft:overworld", "minecraft:the_nether", "minecraft:the_end"},
			MaxPlayers:            maxPlayers,
			ChunkRadius:           s.ChunkRadius(),
			SimulationDistance:    s.ChunkRadius(),
			ReducedDebugInfo:      w.GameRuleBool("reduced_debug_info"),
			ShowDeathScreen:       !w.GameRuleBool("immediate_respawn"),
			DoLimitedCrafting:     w.GameRuleBool("limited_crafting"),
			CommonPlayerSpawnInfo: buildCommonSpawnInfo(s.table(), w, gm),
			OnlineMode:            j.l.conf.AuthEnabled,
			EnforcesSecureChat:    false,
		},
		&v777.PlayS2CSetDefaultSpawnPositionPacket{
			RespawnData: v777.GlobalPos{
				Dimension: dimKey,
				Pos:       java.Position{X: int32(spawn[0]), Y: int32(spawn[1]), Z: int32(spawn[2])},
			},
		},
		&v777.PlayS2CChangeDifficultyPacket{Difficulty: uint8(diffID)},
		&v777.PlayS2CPlayerAbilitiesPacket{
			Flags:        abilitiesFlagsForGameMode(gm),
			FlyingSpeed:  0.05,
			WalkingSpeed: 0.1,
		},
		&v777.PlayS2CSetHeldSlotPacket{Slot: 0},
		stonecutterUpdateRecipesPacket(s.table()),
		&v777.PlayS2CRecipeBookSettingsPacket{},
		craftingRecipeBookPacket(s.table()),
		&v777.PlayS2CSetChunkCacheCenterPacket{X: cp.X(), Z: cp.Z()},
		&v777.PlayS2CGameEventPacket{Event: v777.GameEventLevelChunksStart},
	}
	for _, pk := range packets {
		if err := writeWirePacket(s.codec(), j.conn, codec.StatePlay, pk); err != nil {
			return err
		}
	}
	return nil
}

func abilitiesFlagsForGameMode(gm world.GameMode) uint8 {
	var flags uint8
	if !gm.AllowsTakingDamage() {
		flags |= 0x01
	}
	if gm.AllowsFlying() {
		flags |= 0x04
		if !gm.HasCollision() {
			flags |= 0x02
		}
	}
	if gm.CreativeInventory() {
		flags |= 0x08
	}
	return flags
}
