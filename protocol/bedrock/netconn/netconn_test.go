package netconn

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/bedrock"
	ourclient "github.com/dm-vev/adamant/net/bedrock/client"
	ourlogin "github.com/dm-vev/adamant/net/bedrock/login"
	"github.com/dm-vev/adamant/net/bedrock/proto"
	"github.com/dm-vev/adamant/net/bedrock/proto/codec"
	"github.com/dm-vev/adamant/net/bedrock/proto/v2193"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/net/bedrock/wire"
	"github.com/dm-vev/adamant/net/nethernet"
	"github.com/dm-vev/adamant/protocol/bedrock/internal/versions"
	"github.com/google/uuid"
)

func listen(t *testing.T, cfg Config) *Listener {
	t.Helper()
	cfg.AuthenticationDisabled = true
	l, err := cfg.Listen(nethernet.ListenConfig{}, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func gameData() GameData {
	return GameData{
		WorldName:       "netconn",
		EntityUniqueID:  1,
		EntityRuntimeID: 1,
		PlayerPosition:  [3]float32{0, 64, 0},
		BaseGameVersion: v2193.Version,
		Items:           []mc.ItemEntry{{Name: "minecraft:shield", RuntimeID: 355}},
	}
}

// serve accepts one client, spawns it and answers each Text with an echo.
func serve(t *testing.T, l *Listener) <-chan *Conn {
	spawned := make(chan *Conn, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := c.StartGameContext(ctx, gameData()); err != nil {
			t.Errorf("start game: %v", err)
			_ = c.Close()
			return
		}
		spawned <- c
		for {
			pk, err := c.ReadPacket()
			if err != nil {
				return
			}
			if text, ok := pk.(*mc.TextPacket); ok {
				_ = c.WritePacket(&mc.TextPacket{TextType: mc.TextTypeRaw, Message: "echo " + text.Message})
				_ = c.Flush()
			}
		}
	}()
	return spawned
}

// TestLoginKeyMustMatchTransport refuses a Login whose key is not the one
// the transport identity proved: a login replayed on another connection.
func TestLoginKeyMustMatchTransport(t *testing.T) {
	l := listen(t, Config{})
	serve(t, l)
	b := rawClient(t, l)
	writeRaw(t, b, &v2193.RequestNetworkSettingsPacket{ClientProtocol: v2193.Protocol})
	if raw, err := b.ReadPacket(); err != nil {
		t.Fatal(err)
	} else if h, _, _ := bedrock.ReadHeader(raw); h.ID != mc.IDNetworkSettings {
		t.Fatalf("packet %d instead of NetworkSettings", h.ID)
	}
	b.EnableCompression(bedrock.Flate{})
	other, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	request, err := ourlogin.EncodeOffline(ourlogin.Identity{DisplayName: "Replay", Identity: uuid.NewString()},
		ourlogin.DefaultClientData("127.0.0.1:19132", "Replay", v2193.Version), other, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	writeRaw(t, b, &v2193.LoginPacket{ClientProtocol: v2193.Protocol, ConnectionRequest: request})
	for {
		raw, err := b.ReadPacket()
		if err != nil {
			t.Fatalf("connection ended without a disconnect: %v", err)
		}
		h, _, _ := bedrock.ReadHeader(raw)
		if h.ID == mc.IDDisconnect {
			break
		}
		if h.ID == mc.IDPlayStatus || h.ID == mc.IDStartGame {
			t.Fatalf("packet %d to a login the transport did not prove", h.ID)
		}
	}
}

// rawClient opens a NetherNet connection that speaks batches directly.
func rawClient(t *testing.T, l *Listener) *bedrock.Conn {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	nn, err := nethernet.Dialer{Key: key}.DialContext(ctx, l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = nn.Close() })
	_ = nn.SetReadDeadline(time.Now().Add(10 * time.Second))
	return bedrock.NewConn(nn, bedrock.Config{})
}

func writeRaw(t *testing.T, b *bedrock.Conn, pk proto.Packet) {
	t.Helper()
	w := wire.Writer{B: bedrock.AppendHeader(nil, bedrock.Header{ID: pk.ID()})}
	pk.Encode(&w)
	if err := b.WritePacket(w.B); err != nil {
		t.Fatal(err)
	}
	if err := b.Flush(); err != nil {
		t.Fatal(err)
	}
}

func readStatus(t *testing.T, b *bedrock.Conn) int32 {
	t.Helper()
	raw, err := b.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	h, fields, err := bedrock.ReadHeader(raw)
	if err != nil || h.ID != mc.IDPlayStatus {
		t.Fatalf("packet %d, %v", h.ID, err)
	}
	var pk mc.PlayStatusPacket
	r := wire.NewReader(fields)
	pk.Decode(r)
	if r.Err() != nil {
		t.Fatal(r.Err())
	}
	return pk.Status
}

func TestProtocolMismatch(t *testing.T) {
	l := listen(t, Config{Protocols: []*versions.Protocol{oldProtocol()}})
	for proto, want := range map[int32]int32{1: v2193.PlayStatusLoginFailedClient, v2193.Protocol + 1: v2193.PlayStatusLoginFailedServer} {
		b := rawClient(t, l)
		writeRaw(t, b, &mc.RequestNetworkSettingsPacket{ClientProtocol: proto})
		if got := readStatus(t, b); got != want {
			t.Fatalf("protocol %d: status %d, want %d", proto, got, want)
		}
	}
}

// TestClientOfANewerProtocolIsRefused joins a listener that allows 2193
// alone, as a config of 1.26.50 does, as a client of 2225: it is told the server is
// outdated, PlayStatus LoginFailedServer, as BDS 1.26.52 tells it
// (TestBDSRefusesOtherProtocols of the client).
func TestClientOfANewerProtocolIsRefused(t *testing.T) {
	l := listen(t, Config{Protocols: []*versions.Protocol{oldProtocol()}})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := ourclient.Dial(ctx, l.Addr().String(), ourclient.Config{Protocol: codec.V2225})
	var status ourclient.StatusError
	if !errors.As(err, &status) || int32(status) != mc.PlayStatusLoginFailedServer {
		t.Fatalf("a client of 2225: %v", err)
	}
	if conn != nil {
		_ = conn.Close()
	}
}

// fakeProtocol is a protocol newer than the model with the codecs of the
// model, as a listener may allow two protocols apart.
var fakeProtocol = &versions.Protocol{Codec: codec.Codec{Number: 2300, Version: "1.26.90", New: mc.New, FromClient: mc.FromClient}, Names: []string{"1.26.90", "26.90"}}

// TestProtocolNegotiation checks the refusals of protocols a listener does
// not allow: a client older than every protocol allowed, or between two,
// is told it is outdated, and a client newer than all is told the server
// is.
func TestProtocolNegotiation(t *testing.T) {
	l := listen(t, Config{Protocols: []*versions.Protocol{fakeProtocol, oldProtocol(), fakeProtocol}})
	if got := l.allowed(); got != "2193, 2300" {
		t.Fatalf("allowed %s", got)
	}
	for proto, want := range map[int32]int32{
		1:                       mc.PlayStatusLoginFailedClient,
		v2193.Protocol - 1:      v2193.PlayStatusLoginFailedClient,
		2250:                    mc.PlayStatusLoginFailedClient,
		fakeProtocol.Number + 1: mc.PlayStatusLoginFailedServer,
	} {
		b := rawClient(t, l)
		writeRaw(t, b, &mc.RequestNetworkSettingsPacket{ClientProtocol: proto})
		if got := readStatus(t, b); got != want {
			t.Errorf("protocol %d: status %d, want %d", proto, got, want)
		}
	}
	for _, p := range []*versions.Protocol{oldProtocol(), fakeProtocol} {
		b := rawClient(t, l)
		writeRaw(t, b, &mc.RequestNetworkSettingsPacket{ClientProtocol: p.Number})
		raw, err := b.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		if h, _, _ := bedrock.ReadHeader(raw); h.ID != mc.IDNetworkSettings {
			t.Errorf("protocol %d: packet %d instead of NetworkSettings", p.Number, h.ID)
		}
	}
}

// TestLoginProtocolMismatch refuses a Login that names another protocol
// than the RequestNetworkSettings before it, allowed or not.
func TestLoginProtocolMismatch(t *testing.T) {
	l := listen(t, Config{Protocols: []*versions.Protocol{oldProtocol(), fakeProtocol}})
	for _, n := range []int32{fakeProtocol.Number, v2193.Protocol + 1} {
		b := rawClient(t, l)
		writeRaw(t, b, &v2193.RequestNetworkSettingsPacket{ClientProtocol: v2193.Protocol})
		if _, err := b.ReadPacket(); err != nil {
			t.Fatal(err)
		}
		b.EnableCompression(bedrock.Flate{})
		key, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
		request, err := ourlogin.EncodeOffline(ourlogin.Identity{DisplayName: "Mismatch", Identity: uuid.NewString()},
			ourlogin.DefaultClientData("127.0.0.1:19132", "Mismatch", v2193.Version), key, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		writeRaw(t, b, &mc.LoginPacket{ClientProtocol: n, ConnectionRequest: request})
		if got := readStatus(t, b); got != mc.PlayStatusLoginFailedClient {
			t.Errorf("Login of protocol %d after 2193: status %d", n, got)
		}
		if _, err := b.ReadPacket(); err == nil {
			t.Errorf("Login of protocol %d after 2193: the connection goes on", n)
		}
	}
}

// TestServerFull checks that a client of a full server is told so once it
// logged in, and that it held no slot: the server still counts one player.
func TestServerFull(t *testing.T) {
	l := listen(t, Config{MaximumPlayers: 1})
	serve(t, l)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := ourclient.Dial(ctx, l.Addr().String(), ourclient.Config{Identity: ourlogin.Identity{DisplayName: "First"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, err = ourclient.Dial(ctx, l.Addr().String(), ourclient.Config{Identity: ourlogin.Identity{DisplayName: "Second"}})
	if want := ourclient.StatusError(mc.PlayStatusLoginFailedServerFull); !errors.Is(err, want) {
		t.Fatalf("the second client: %v, want %v", err, want)
	}
	if n := l.ServerStatus().PlayerCount; n != 1 {
		t.Errorf("%d players counted, want 1", n)
	}
}

// TestOurClientJoins logs in and spawns with the client of the net module,
// which codes packets with the generated codecs, and exchanges packets
// after. It dials a signaling URL, which the client data must not name.
func TestOurClientJoins(t *testing.T) {
	l := listen(t, Config{})
	spawned := serve(t, l)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := ourclient.Dial(ctx, "http://"+l.Addr().String(), ourclient.Config{Identity: ourlogin.Identity{DisplayName: "Bot"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var srv *Conn
	select {
	case srv = <-spawned:
	case <-ctx.Done():
		t.Fatal("server did not spawn the client")
	}
	if got := conn.StartGame().WorldName; got != "netconn" {
		t.Fatalf("world name %q", got)
	}
	if srv.IdentityData().DisplayName != "Bot" || srv.ChunkRadius() != 8 {
		t.Fatalf("server sees %q with chunk radius %d", srv.IdentityData().DisplayName, srv.ChunkRadius())
	}
	if srv.Authenticated() {
		t.Fatal("a client that logged in without Xbox Live is authenticated")
	}
	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()
	for _, msg := range []string{"hello", strings.Repeat("long ", 300)} {
		if err := conn.WritePacket(&mc.TextPacket{TextType: 1, SourceName: "Bot", Message: msg}); err != nil {
			t.Fatal(err)
		}
		if err := conn.Flush(); err != nil {
			t.Fatal(err)
		}
		for {
			pk, err := conn.ReadPacket()
			if err != nil {
				t.Fatal(err)
			}
			if text, ok := pk.(*mc.TextPacket); ok {
				if text.Message != "echo "+msg {
					t.Fatalf("echo %q", text.Message)
				}
				break
			}
		}
	}
	if err := l.Disconnect(srv, "bye"); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := conn.ReadPacket(); err != nil {
			if !errors.Is(err, ourclient.DisconnectError("bye")) {
				t.Fatalf("read after the disconnect: %v", err)
			}
			break
		}
	}
}

// staticText is a Text the same for every connection.
type staticText struct{ proto.Packet }

func (*staticText) StaticPacket() {}

func (p *staticText) Unwrap() proto.Packet { return p.Packet }

// TestStaticPacketsEncodeOnce sends one Static to two clients: both read
// it, from a batch encoded once.
func TestStaticPacketsEncodeOnce(t *testing.T) {
	l := listen(t, Config{})
	st := &staticText{&mc.TextPacket{TextType: mc.TextTypeRaw, Message: strings.Repeat("static ", 100)}}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				if err := c.StartGameContext(ctx, gameData()); err != nil {
					_ = c.Close()
					return
				}
				_ = c.WritePacket(&mc.TextPacket{TextType: mc.TextTypeRaw, Message: "first"})
				_ = c.WritePacket(st)
				_ = c.Flush()
			}()
		}
	}()
	for range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		conn, err := ourclient.Dial(ctx, l.Addr().String(), ourclient.Config{})
		if err != nil {
			t.Fatal(err)
		}
		stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
		var got []string
		for len(got) < 2 {
			pk, err := conn.ReadPacket()
			if err != nil {
				t.Fatal(err)
			}
			if text, ok := pk.(*mc.TextPacket); ok {
				got = append(got, text.Message)
			}
		}
		stop()
		cancel()
		_ = conn.Close()
		if got[0] != "first" || got[1] != st.Packet.(*mc.TextPacket).Message {
			t.Fatalf("read %q", got)
		}
	}
	l.staticMu.Lock()
	defer l.staticMu.Unlock()
	if len(l.statics) != 1 {
		t.Fatalf("%d static batches, want 1", len(l.statics))
	}
}

// converting is protocol 2193, which the step c2225 converts, but for a
// Text, which it converts as a step of its own would: a Text a client
// sends reaches the session in capitals, one the session writes goes as
// two, the second marked, and a Text whose message is "none" does not go
// at all.
func converting() *versions.Protocol {
	base := oldProtocol()
	p := *base
	p.Same = func(id uint32) bool { return id != mc.IDText && base.Same(id) }
	p.Keeps = func(pk proto.Packet) bool { return pk.ID() != mc.IDText && base.Keeps(pk) }
	p.In = func(pk proto.Packet) []proto.Packet {
		if text, ok := pk.(*v2193.TextPacket); ok {
			return []proto.Packet{&mc.TextPacket{
				TextType:         text.TextType,
				NeedsTranslation: text.NeedsTranslation,
				SourceName:       text.SourceName,
				Message:          strings.ToUpper(text.Message),
				Parameters:       text.Parameters,
				XUID:             text.XUID,
				PlatformChatID:   text.PlatformChatID,
				FilteredMessage:  text.FilteredMessage,
			}}
		}
		return base.In(pk)
	}
	p.Out = func(pk proto.Packet) []proto.Packet {
		if text, ok := pk.(*mc.TextPacket); ok {
			if text.Message == "none" {
				return nil
			}
			down := v2193.TextPacket{
				TextType:         text.TextType,
				NeedsTranslation: text.NeedsTranslation,
				SourceName:       text.SourceName,
				Message:          text.Message,
				Parameters:       text.Parameters,
				XUID:             text.XUID,
				PlatformChatID:   text.PlatformChatID,
				FilteredMessage:  text.FilteredMessage,
			}
			again := down
			again.Message += " again"
			return []proto.Packet{&down, &again}
		}
		return base.Out(pk)
	}
	return &p
}

// TestConvertingProtocol checks a connection of a protocol other than the
// model writes and reads through its Out and In, Statics included, which
// are encoded once for their protocol.
func TestConvertingProtocol(t *testing.T) {
	p := converting()
	l := listen(t, Config{Protocols: []*versions.Protocol{p}})
	spawned := serve(t, l)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := ourclient.Dial(ctx, "http://"+l.Addr().String(), ourclient.Config{Identity: ourlogin.Identity{DisplayName: "Bot"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	srv := <-spawned
	if srv.Protocol() != p {
		t.Fatalf("protocol %v", srv.Protocol())
	}
	texts := func(n int) []string {
		var got []string
		for len(got) < n {
			pk, err := conn.ReadPacket()
			if err != nil {
				t.Fatal(err)
			}
			if text, ok := pk.(*mc.TextPacket); ok {
				got = append(got, text.Message)
			}
		}
		return got
	}
	_ = conn.WritePacket(&mc.TextPacket{TextType: mc.TextTypeChat, SourceName: "Bot", Message: "hi"})
	_ = conn.Flush()
	if got := texts(2); got[0] != "echo HI" || got[1] != "echo HI again" {
		t.Fatalf("read %q", got)
	}
	st := &staticText{&mc.TextPacket{TextType: mc.TextTypeRaw, Message: "static"}}
	for range 2 {
		_ = srv.WritePacket(&staticText{&mc.TextPacket{TextType: mc.TextTypeRaw, Message: "none"}})
		_ = srv.WritePacket(st)
		_ = srv.WritePacket(&mc.TextPacket{TextType: mc.TextTypeRaw, Message: "none"})
		_ = srv.WritePacket(&mc.TextPacket{TextType: mc.TextTypeRaw, Message: "last"})
		_ = srv.Flush()
		if got := texts(4); got[0] != "static" || got[1] != "static again" || got[2] != "last" || got[3] != "last again" {
			t.Fatalf("read %q", got)
		}
	}
	l.staticMu.Lock()
	defer l.staticMu.Unlock()
	if msg, ok := l.statics[staticKey{pk: st, proto: p, shield: 355, alg: srv.comp.Algorithm()}]; !ok || msg == nil {
		t.Fatalf("the Static is not kept for its protocol: %v", l.statics)
	}
}

// TestFloodingClientIsCut reads a client that sends far more packets than
// a game does until the read fails.
func TestFloodingClientIsCut(t *testing.T) {
	l := listen(t, Config{})
	result := make(chan error, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := c.StartGameContext(ctx, gameData()); err != nil {
			result <- err
			return
		}
		for {
			if _, err := c.ReadPacket(); err != nil {
				result <- err
				return
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := ourclient.Dial(ctx, l.Addr().String(), ourclient.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for range 100 {
		for range 100 {
			_ = conn.WritePacket(&mc.TextPacket{TextType: mc.TextTypeChat, SourceName: "Player", Message: "spam"})
		}
		if err := conn.Flush(); err != nil {
			break
		}
	}
	select {
	case err := <-result:
		if !errors.Is(err, bedrock.ErrRateLimited) {
			t.Fatalf("read ended with %v, want %v", err, bedrock.ErrRateLimited)
		}
	case <-ctx.Done():
		t.Fatal("the flood was not cut off")
	}
}

// TestChatOverItsBucketIsDropped reads 100 Text packets sent at once: as
// BDS does, the server takes the 50 their bucket holds and drops the rest,
// and reads the packets of other kinds after them.
func TestChatOverItsBucketIsDropped(t *testing.T) {
	l := listen(t, Config{})
	texts := make(chan int, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := c.StartGameContext(ctx, gameData()); err != nil {
			_ = c.Close()
			return
		}
		n := 0
		for {
			pk, err := c.ReadPacket()
			if err != nil {
				return
			}
			switch pk.(type) {
			case *mc.TextPacket:
				n++
			case *mc.EmotePacket:
				texts <- n
				return
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := ourclient.Dial(ctx, l.Addr().String(), ourclient.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for range 100 {
		_ = conn.WritePacket(&mc.TextPacket{TextType: mc.TextTypeChat, SourceName: "Player", Message: "spam"})
	}
	_ = conn.WritePacket(&mc.EmotePacket{EntityRuntimeID: 1, EmoteID: "wave"})
	if err := conn.Flush(); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-texts:
		// The bucket drains 10 a second while the packets go.
		if n < 50 || n > 55 {
			t.Fatalf("read %d of 100 Text packets, want 50", n)
		}
	case <-ctx.Done():
		t.Fatal("the server did not read past the chat")
	}
}

// TestHostileLoginRequests sends connection requests a client may forge:
// each fails the login of that client alone, and the server logs others
// in after them.
func TestHostileLoginRequests(t *testing.T) {
	l := listen(t, Config{})
	spawned := serve(t, l)
	head := []byte(`{"Certificate":"{\"chain\":[\"\"]}","AuthenticationType":2,"Token":"x"}`)
	part := func(b []byte, n uint32, data []byte) []byte {
		return append(binary.LittleEndian.AppendUint32(b, n), data...)
	}
	for name, req := range map[string][]byte{
		// gophertunnel's login.Parse panics on a negative length.
		"negative client data length": part(part(nil, uint32(len(head)), head), 0xffffffff, nil),
		"client data past the end":    part(part(nil, uint32(len(head)), head), 1<<20, []byte("x")),
		"negative certificate length": part(nil, 0x80000000, head),
		"empty":                       nil,
		"garbage":                     []byte("\x05\x00\x00\x00{}{}{"),
	} {
		if err := loginWith(t, l, req); err == nil {
			t.Fatalf("%s: logged in", name)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := ourclient.Dial(ctx, l.Addr().String(), ourclient.Config{})
	if err != nil {
		t.Fatalf("dial after the hostile logins: %v", err)
	}
	defer conn.Close()
	select {
	case <-spawned:
	case <-ctx.Done():
		t.Fatal("server did not spawn the client after the hostile logins")
	}
}

// TestLargeLoginDecodes decodes a Login of a connection request past the
// bound strings have by default: a skin the game makes can take that much.
func TestLargeLoginDecodes(t *testing.T) {
	req := make([]byte, 3<<20)
	w := wire.Writer{B: bedrock.AppendHeader(nil, bedrock.Header{ID: mc.IDLogin})}
	(&mc.LoginPacket{ClientProtocol: mc.Protocol, ConnectionRequest: req}).Encode(&w)
	pk, err := DecodePacket(w.B)
	if err != nil {
		t.Fatal(err)
	}
	if l := pk.(*mc.LoginPacket); len(l.ConnectionRequest) != len(req) {
		t.Fatalf("connection request of %d bytes", len(l.ConnectionRequest))
	}
	// A length past the packet is still refused.
	if _, err := DecodePacket(w.B[:len(w.B)-1]); err == nil {
		t.Fatal("decoded a connection request past the end of its packet")
	}
}

// loginWith sends a Login of a connection request and returns the error
// that ends the connection, nil if the server went on with the login.
func loginWith(t *testing.T, l *Listener, req []byte) error {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	nn, err := nethernet.Dialer{Key: key}.DialContext(ctx, l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer nn.Close()
	_ = nn.SetReadDeadline(time.Now().Add(10 * time.Second))
	b := bedrock.NewConn(nn, bedrock.Config{})
	send := func(pk proto.Packet) {
		w := wire.Writer{B: bedrock.AppendHeader(nil, bedrock.Header{ID: pk.ID()})}
		pk.Encode(&w)
		_ = b.WritePacket(w.B)
		_ = b.Flush()
	}
	send(&v2193.RequestNetworkSettingsPacket{ClientProtocol: v2193.Protocol})
	if _, err := b.ReadPacket(); err != nil {
		t.Fatal(err)
	}
	b.EnableCompression(bedrock.Flate{})
	send(&v2193.LoginPacket{ClientProtocol: v2193.Protocol, ConnectionRequest: req})
	for {
		raw, err := b.ReadPacket()
		if err != nil {
			return err
		}
		if h, _, _ := bedrock.ReadHeader(raw); h.ID == mc.IDServerToClientHandshake {
			return nil
		}
	}
}

// TestHandshakeAsBDS logs in packet by packet: as BDS does, the server
// asks for the handshake after the login, with a salt signed by the key it
// names, and goes on once the client answers.
func TestHandshakeAsBDS(t *testing.T) {
	l := listen(t, Config{})
	serve(t, l)
	key, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	nn, err := nethernet.Dialer{Key: key}.DialContext(ctx, l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer nn.Close()
	_ = nn.SetReadDeadline(time.Now().Add(10 * time.Second))
	b := bedrock.NewConn(nn, bedrock.Config{})
	send := func(pk proto.Packet) {
		w := wire.Writer{B: bedrock.AppendHeader(nil, bedrock.Header{ID: pk.ID()})}
		pk.Encode(&w)
		if err := b.WritePacket(w.B); err != nil {
			t.Fatal(err)
		}
		if err := b.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	next := func() proto.Packet {
		raw, err := b.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		h, body, _ := bedrock.ReadHeader(raw)
		pk := v2193.New(h.ID)
		r := wire.NewReader(body)
		pk.Decode(r)
		if r.Err() != nil {
			t.Fatalf("decode %T: %v", pk, r.Err())
		}
		return pk
	}
	send(&v2193.RequestNetworkSettingsPacket{ClientProtocol: v2193.Protocol})
	if _, ok := next().(*v2193.NetworkSettingsPacket); !ok {
		t.Fatal("no NetworkSettings")
	}
	b.EnableCompression(bedrock.Flate{})
	req, err := ourlogin.EncodeOffline(ourlogin.Identity{DisplayName: "Bot", Identity: ourlogin.NewUUID()},
		ourlogin.DefaultClientData(l.Addr().String(), "Bot", v2193.Version), key, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	send(&v2193.LoginPacket{ClientProtocol: v2193.Protocol, ConnectionRequest: req})
	pk := next()
	hs, ok := pk.(*v2193.ServerToClientHandshakePacket)
	if !ok {
		t.Fatalf("%T after the login, want ServerToClientHandshake", pk)
	}
	parts := strings.Split(string(hs.JWT), ".")
	if len(parts) != 3 {
		t.Fatalf("token %q", hs.JWT)
	}
	header, _ := base64.RawURLEncoding.DecodeString(parts[0])
	var h struct{ Alg, X5U string }
	_ = json.Unmarshal(header, &h)
	der, _ := base64.StdEncoding.DecodeString(h.X5U)
	pub, err := x509.ParsePKIXPublicKey(der)
	server, isKey := pub.(*ecdsa.PublicKey)
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha512.Sum384([]byte(parts[0] + "." + parts[1]))
	if h.Alg != "ES384" || err != nil || !isKey || len(sig) != 96 ||
		!ecdsa.Verify(server, sum[:], new(big.Int).SetBytes(sig[:48]), new(big.Int).SetBytes(sig[48:])) {
		t.Fatalf("token not signed by the key it names: header %s", header)
	}
	payload, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct{ Salt string }
	_ = json.Unmarshal(payload, &claims)
	if salt, err := base64.RawStdEncoding.DecodeString(claims.Salt); err != nil || len(salt) != 16 {
		t.Fatalf("salt %q", claims.Salt)
	}
	send(&v2193.ClientToServerHandshakePacket{})
	if ps, ok := next().(*v2193.PlayStatusPacket); !ok || ps.Status != 0 {
		t.Fatalf("no login success after the handshake")
	}
}

// TestReceive hands the packets of a spawned client to a function on the
// goroutine of the transport, in order and the ones read during the spawn
// first, and tells of the close once the client left.
func TestReceive(t *testing.T) {
	l := listen(t, Config{})
	got := make(chan string, 16)
	closed := receive(l, func(pk proto.Packet, cost int) {
		if text, ok := pk.(*mc.TextPacket); ok {
			if cost < len(text.Message) {
				text.Message = fmt.Sprintf("a cost of %d", cost)
			}
			got <- text.Message
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := ourclient.Dial(ctx, l.Addr().String(), ourclient.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		_ = conn.WritePacket(&mc.TextPacket{TextType: mc.TextTypeChat, Message: fmt.Sprint(i)})
		if i%2 == 0 {
			_ = conn.Flush()
		}
	}
	_ = conn.Flush()
	for i := range 5 {
		select {
		case msg := <-got:
			if msg != fmt.Sprint(i) {
				t.Fatalf("message %d is %q", i, msg)
			}
		case <-ctx.Done():
			t.Fatal("packets did not arrive")
		}
	}
	_ = conn.Close()
	select {
	case err := <-closed:
		if err == nil {
			t.Fatal("closed without a reason")
		}
	case <-ctx.Done():
		t.Fatal("the close was not told")
	}
}

// TestReceiveConverts checks the packets handed to the session of a
// connection of a protocol other than the model are those its In gives.
func TestReceiveConverts(t *testing.T) {
	l := listen(t, Config{Protocols: []*versions.Protocol{converting()}})
	got := make(chan string, 16)
	receive(l, func(pk proto.Packet, cost int) {
		if text, ok := pk.(*mc.TextPacket); ok {
			got <- text.Message
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := ourclient.Dial(ctx, l.Addr().String(), ourclient.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.WritePacket(&mc.TextPacket{TextType: mc.TextTypeChat, Message: "quiet"})
	_ = conn.Flush()
	select {
	case msg := <-got:
		if msg != "QUIET" {
			t.Fatalf("message %q", msg)
		}
	case <-ctx.Done():
		t.Fatal("the packet did not arrive")
	}
}

// receive spawns the client that connects to l next and has the packets it
// sends handed to handle, telling on the channel returned why its
// connection closed.
func receive(l *Listener, handle func(pk proto.Packet, cost int)) <-chan error {
	closed := make(chan error, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := c.StartGameContext(ctx, gameData()); err != nil {
			_ = c.Close()
			return
		}
		c.Receive(handle, func(err error) { closed <- err })
	}()
	return closed
}

// TestReceiveEnds has spawned clients send what ends their connection: a
// Disconnect, told with its message, and a packet only a server sends,
// refused. Neither is handed on.
func TestReceiveEnds(t *testing.T) {
	for name, c := range map[string]struct {
		pk   proto.Packet
		want func(error) bool
	}{
		"disconnect": {&mc.DisconnectPacket{Message: "bye"}, func(err error) bool {
			var d DisconnectError
			return errors.As(err, &d) && d == "bye"
		}},
		"server packet": {&mc.SubChunkPacket{}, func(err error) bool { return errors.As(err, new(errUnknownPacket)) }},
	} {
		l := listen(t, Config{})
		handed := make(chan proto.Packet, 1)
		closed := receive(l, func(pk proto.Packet, _ int) { handed <- pk })
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		conn, err := ourclient.Dial(ctx, l.Addr().String(), ourclient.Config{})
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.WritePacket(c.pk)
		_ = conn.Flush()
		select {
		case err := <-closed:
			if !c.want(err) {
				t.Errorf("%s: closed for %v", name, err)
			}
		case <-ctx.Done():
			t.Errorf("%s: the close was not told", name)
		}
		select {
		case pk := <-handed:
			t.Errorf("%s: handed %T on", name, pk)
		default:
		}
		_ = conn.Close()
		cancel()
	}
}

// held returns what decoding raw returns and the bytes of memory it holds.
func held(raw []byte) (proto.Packet, uint64, error) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	pk, err := DecodePacket(raw)
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(pk)
	if after.HeapAlloc < before.HeapAlloc {
		return pk, 0, err
	}
	return pk, after.HeapAlloc - before.HeapAlloc, err
}

// blockActorData returns a BlockActorData of NBT of n lists of 1024 empty
// compounds, each a byte to send and 64 bytes to hold.
func blockActorData(n int) []byte {
	w := wire.Writer{B: bedrock.AppendHeader(nil, bedrock.Header{ID: mc.IDBlockActorData})}
	w.Bytes([]byte{0, 0, 0})      // position
	w.Bytes([]byte{10, 0})        // root compound
	w.Bytes([]byte{9, 1, 'a', 9}) // "a", a list of lists
	w.Varint32(int32(n))
	for range n {
		w.Bytes([]byte{10})
		w.Varint32(1024)
		w.Bytes(make([]byte, 1024))
	}
	w.Uint8(0)
	return w.B
}

// TestDecodeCost decodes packets that take memory of each kind: their
// bytes, NBT, lists and strings. The cost decodePacket tells is about what
// each holds, at least half of it, and no more than its bytes and the
// memory a packet may take past them.
func TestDecodeCost(t *testing.T) {
	text := wire.Writer{B: bedrock.AppendHeader(nil, bedrock.Header{ID: mc.IDText})}
	(&mc.TextPacket{TextType: mc.TextTypeChat, Message: strings.Repeat("x", 1<<20)}).Encode(&text)
	for name, raw := range map[string][]byte{
		"empty compounds":     blockActorData(56),
		"item stack requests": itemStackRequest(8),
		"item NBT":            mobEquipment(map[string]any{"a": emptyCompounds(16)}, make([]string, maxList)),
		"long text":           text.B,
	} {
		_, n, err := held(raw)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_, cost, err := decodePacket(versions.Model(), raw)
		if err != nil || uint64(cost) < n/2 || cost > maxAlloc+len(raw) {
			t.Errorf("%s: %d bytes held, a cost of %d: %v", name, n, cost, err)
		}
	}
}

// TestNBTMemoryBound decodes BlockActorData of NBT that takes 64 times its
// bytes to hold, as 8 MiB of empty compounds held 512 MiB: past the memory
// a packet may take it is refused, within it it decodes.
func TestNBTMemoryBound(t *testing.T) {
	raw := blockActorData(128)
	_, n, err := held(raw)
	if !errors.Is(err, wire.ErrAlloc) {
		t.Errorf("decoded %d bytes into %d held: %v", len(raw), n, err)
	}
	if n > 1<<20 {
		t.Errorf("a refused packet of %d bytes holds %d", len(raw), n)
	}
	pk, err := DecodePacket(blockActorData(16))
	if err != nil {
		t.Fatal(err)
	}
	if l := pk.(*mc.BlockActorDataPacket).NBTData["a"].([]any); len(l) != 16 {
		t.Fatalf("decoded %d lists", len(l))
	}
	// One list of more compounds than a list may hold.
	w := wire.Writer{B: bedrock.AppendHeader(nil, bedrock.Header{ID: mc.IDBlockActorData})}
	w.Bytes([]byte{0, 0, 0, 10, 0, 9, 1, 'a', 10})
	w.Varint32(maxList + 1)
	w.Bytes(make([]byte, maxList+2))
	if _, err := DecodePacket(w.B); !errors.Is(err, wire.ErrTooLarge) {
		t.Fatalf("decoded a list of %d compounds: %v", maxList+1, err)
	}
}

// TestServerPacketsRefused decodes packets only a server sends, crafted to
// hold far more than their bytes: they are refused for their ID, as a
// ClientBoundDataStore of 1 KiB held 248 KiB and a SubChunk 57 times its
// bytes.
func TestServerPacketsRefused(t *testing.T) {
	store := wire.Writer{B: bedrock.AppendHeader(nil, bedrock.Header{ID: mc.IDClientBoundDataStore})}
	store.Varuint32(1024)
	store.Bytes(bytes.Repeat([]byte{3}, 1024))
	sub := wire.Writer{B: bedrock.AppendHeader(nil, bedrock.Header{ID: mc.IDSubChunk})}
	sub.Bytes(make([]byte, 14))
	sub.Varuint32(1024)
	sub.Bytes(make([]byte, 10*1024))
	for _, raw := range [][]byte{store.B, sub.B} {
		pk, n, err := held(raw)
		if !errors.As(err, new(errUnknownPacket)) {
			t.Errorf("decoded %T of %d bytes into %d held: %v", pk, len(raw), n, err)
		}
	}
}

// TestLoginPacketsDecode decodes each packet the connection reads of a
// client itself, from the login to the spawn: none is refused for its ID.
func TestLoginPacketsDecode(t *testing.T) {
	for _, pk := range []proto.Packet{
		&mc.RequestNetworkSettingsPacket{ClientProtocol: mc.Protocol},
		&mc.LoginPacket{ClientProtocol: mc.Protocol},
		&mc.ClientToServerHandshakePacket{},
		&mc.ClientCacheStatusPacket{},
		&mc.ResourcePackClientResponsePacket{Response: mc.PackResponseCompleted},
		&mc.ResourcePackChunkRequestPacket{},
		&mc.RequestChunkRadiusPacket{ChunkRadius: 8},
		&mc.SetLocalPlayerAsInitialisedPacket{},
		&mc.DisconnectPacket{Message: "bye"},
	} {
		w := wire.Writer{B: bedrock.AppendHeader(nil, bedrock.Header{ID: pk.ID()})}
		pk.Encode(&w)
		got, err := DecodePacket(w.B)
		if err != nil || got.ID() != pk.ID() {
			t.Errorf("%T: %v", pk, err)
		}
	}
}

// itemStackRequest returns an ItemStackRequest of n requests, each of an
// action of 1024 empty craft results and of 1024 empty filter strings:
// 7 bytes to send an item and a string, 112 to hold them.
func itemStackRequest(n int) []byte {
	w := wire.Writer{B: bedrock.AppendHeader(nil, bedrock.Header{ID: mc.IDItemStackRequest})}
	w.Varuint32(uint32(n))
	for range n {
		w.Varint32(0)                 // request ID
		w.Varuint32(1)                // one action
		w.Bytes([]byte{18, 20})       // of craft results, deprecated, as 2225 numbers it
		w.Varuint32(1024)             // results
		w.Bytes(make([]byte, 6*1024)) // each empty
		w.Uint8(0)                    // times crafted
		w.Varuint32(1024)             // filter strings
		w.Bytes(make([]byte, 1024))   // each empty
		w.Int32(0)                    // filter cause
	}
	return w.B
}

// craftActions returns an ItemStackRequest of n requests of 1024 actions of
// no craft results: 4 bytes to send an action, a slot of 16 bytes and a
// struct of 32 to hold it.
func craftActions(n int) []byte {
	w := wire.Writer{B: bedrock.AppendHeader(nil, bedrock.Header{ID: mc.IDItemStackRequest})}
	w.Varuint32(uint32(n))
	for range n {
		w.Varint32(0)
		w.Varuint32(1024)
		for range 1024 {
			w.Bytes([]byte{18, 20, 0, 0})
		}
		w.Varuint32(0)
		w.Int32(0)
	}
	return w.B
}

// TestListMemoryBound decodes ItemStackRequests of lists in lists, each
// within maxList, that hold 12 to 16 times their bytes, as 7 MiB of them
// held 114 MiB: past the memory a packet may take they are refused,
// within it they decode.
func TestListMemoryBound(t *testing.T) {
	for _, raw := range [][]byte{itemStackRequest(80), craftActions(128)} {
		_, n, err := held(raw)
		if !errors.Is(err, wire.ErrAlloc) {
			t.Errorf("decoded %d bytes into %d held: %v", len(raw), n, err)
		}
		if n > 1<<20 {
			t.Errorf("a refused packet of %d bytes holds %d", len(raw), n)
		}
	}
	if _, err := DecodePacket(craftActions(16)); err != nil {
		t.Fatal(err)
	}
	pk, err := DecodePacket(itemStackRequest(8))
	if err != nil {
		t.Fatal(err)
	}
	if req := pk.(*mc.ItemStackRequestPacket).Requests; len(req) != 8 || len(req[7].FilterStrings) != 1024 {
		t.Fatalf("decoded %d requests", len(req))
	}
}

// mobEquipment returns a MobEquipment of an item of the NBT and the blocks
// to be placed on passed, as a client sends it.
func mobEquipment(data map[string]any, placeOn []string) []byte {
	pk := &mc.MobEquipmentPacket{NewItem: mc.ItemInstance{Stack: mc.ItemStack{
		NetworkID: 1, Count: 1, NBTData: data, CanBePlacedOn: placeOn,
	}}}
	w := wire.Writer{B: bedrock.AppendHeader(nil, bedrock.Header{ID: pk.ID()})}
	pk.Encode(&w)
	return w.B
}

// emptyCompounds returns n lists of 1024 empty compounds.
func emptyCompounds(n int) []any {
	l := make([]any, n)
	for i := range l {
		c := make([]any, 1024)
		for j := range c {
			c[j] = map[string]any{}
		}
		l[i] = c
	}
	return l
}

// TestItemDataBound decodes MobEquipments of items whose user data holds
// far more than its bytes, as 8 MiB of it held 512 MiB of empty compounds
// or 65 MiB of empty strings: the data is read with the limits and the
// memory budget of its packet.
func TestItemDataBound(t *testing.T) {
	for name, raw := range map[string][]byte{
		"compounds": mobEquipment(map[string]any{"a": emptyCompounds(128)}, nil),
		"strings":   mobEquipment(nil, make([]string, maxList+1)),
	} {
		_, n, err := held(raw)
		if err == nil {
			t.Errorf("%s: decoded %d bytes into %d held", name, len(raw), n)
		}
		if n > 1<<20 {
			t.Errorf("%s: a refused packet of %d bytes holds %d", name, len(raw), n)
		}
	}
	pk, err := DecodePacket(mobEquipment(map[string]any{"a": emptyCompounds(16)}, make([]string, maxList)))
	if err != nil {
		t.Fatal(err)
	}
	st := pk.(*mc.MobEquipmentPacket).NewItem.Stack
	if len(st.NBTData["a"].([]any)) != 16 || len(st.CanBePlacedOn) != maxList {
		t.Fatalf("decoded %d lists, %d blocks", len(st.NBTData["a"].([]any)), len(st.CanBePlacedOn))
	}
}

// TestSubChunkRequestBound decodes requests for more sub-chunks than a
// list may hold, as a client that sees far asks for at once and was cut
// off for: its offsets hold the bytes they take, and the memory budget of
// the packet still bounds them.
func TestSubChunkRequestBound(t *testing.T) {
	request := func(n int) []byte {
		pk := &mc.SubChunkRequestPacket{Offsets: make([]mc.SubChunkOffset, n)}
		w := wire.Writer{B: bedrock.AppendHeader(nil, bedrock.Header{ID: pk.ID()})}
		pk.Encode(&w)
		return w.B
	}
	pk, err := DecodePacket(request(16 * maxList))
	if err != nil || len(pk.(*mc.SubChunkRequestPacket).Offsets) != 16*maxList {
		t.Fatalf("decoded a request of %d sub-chunks: %v", 16*maxList, err)
	}
	if _, err := DecodePacket(request(maxAlloc/3 + 1)); !errors.Is(err, wire.ErrAlloc) {
		t.Fatalf("decoded a request of %d sub-chunks: %v", maxAlloc/3+1, err)
	}
}

// TestShortErrors decodes a CommandRequest of an origin of a name of 1 MiB
// that no origin has: the error names it short, as one that quoted it
// whole took 29 times its bytes to build, 231 MiB for 8 MiB.
func TestShortErrors(t *testing.T) {
	w := wire.Writer{B: bedrock.AppendHeader(nil, bedrock.Header{ID: mc.IDCommandRequest})}
	w.String("/help")
	w.ByteSlice(make([]byte, 1<<20)) // the name of the origin
	w.Bytes(make([]byte, 16+1+8+1+1))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := DecodePacket(w.B)
	runtime.ReadMemStats(&after)
	if err == nil || !strings.Contains(err.Error(), "commandOrigin") {
		t.Fatalf("decoded an unknown origin: %v", err)
	}
	if len(err.Error()) > 512 {
		t.Errorf("an error of %d bytes", len(err.Error()))
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 2*uint64(len(w.B)) {
		t.Errorf("decoding %d bytes allocated %d", len(w.B), n)
	}
}
