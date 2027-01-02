package crossplay_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/bedrock/login"
	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/codec"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/bedrock/netconn"
	bedrocksession "github.com/dm-vev/adamant/protocol/bedrock/session"
	javasession "github.com/dm-vev/adamant/protocol/java/session"
	"github.com/dm-vev/adamant/server"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/biome"
	"github.com/dm-vev/adamant/server/world/generator"
	"github.com/go-gl/mathgl/mgl32"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

type memBedrockConn struct {
	name string
	xuid string
	uid  uuid.UUID
	addr net.Addr

	in        chan proto.Packet
	out       chan proto.Packet
	closeOnce sync.Once
	closed    chan struct{}

	mu       sync.Mutex
	auth     bool
	gameData *netconn.GameData
}

func newMemBedrockConn(name, xuid string, uid uuid.UUID) *memBedrockConn {
	return &memBedrockConn{
		name:   name,
		xuid:   xuid,
		uid:    uid,
		addr:   &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 19132},
		in:     make(chan proto.Packet, 64),
		out:    make(chan proto.Packet, 4096),
		closed: make(chan struct{}),
	}
}

func (c *memBedrockConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return nil
}

func (c *memBedrockConn) IdentityData() login.Identity {
	return login.Identity{Identity: c.uid.String(), DisplayName: c.name, XUID: c.xuid}
}

var cpBedrockSkinB64 = base64.StdEncoding.EncodeToString(make([]byte, 64*32*4))

func (c *memBedrockConn) ClientData() login.ClientData {
	return login.ClientData{
		LanguageCode:    "en_US",
		SkinID:          "crossplay-skin",
		PlayFabID:       "crossplay-playfab",
		SkinData:        cpBedrockSkinB64,
		SkinImageWidth:  64,
		SkinImageHeight: 32,
	}
}

func (*memBedrockConn) ClientCacheEnabled() bool { return false }
func (c *memBedrockConn) Authenticated() bool    { return c.auth }
func (*memBedrockConn) ChunkRadius() int         { return 2 }
func (*memBedrockConn) Latency() time.Duration   { return 0 }
func (*memBedrockConn) Flush() error             { return nil }
func (c *memBedrockConn) RemoteAddr() net.Addr   { return c.addr }
func (c *memBedrockConn) StartGameContext(_ context.Context, d netconn.GameData) error {
	c.mu.Lock()
	c.gameData = &d
	c.mu.Unlock()
	return nil
}

func (c *memBedrockConn) ReadPacket() (proto.Packet, error) {
	select {
	case pk := <-c.in:
		return pk, nil
	case <-c.closed:
		return nil, io.EOF
	}
}

func (c *memBedrockConn) WritePacket(pk proto.Packet) error {
	select {
	case <-c.closed:
		return net.ErrClosed
	default:
	}
	if sh, ok := pk.(*netconn.Shared); ok {
		pk = sh.Packet
	}
	select {
	case c.out <- pk:
	default:
	}
	return nil
}

type memBedrockConnListener struct {
	ch     chan bedrocksession.Conn
	closed chan struct{}
	once   sync.Once
}

func (l *memBedrockConnListener) Accept() (bedrocksession.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *memBedrockConnListener) Disconnect(c bedrocksession.Conn, _ string) error {
	return c.Close()
}

func (l *memBedrockConnListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func dialJavaCrossTCP(t *testing.T, addr, name string) (*java.Conn, net.Conn) {
	t.Helper()
	nc, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	_ = nc.SetDeadline(time.Now().Add(15 * time.Second))
	t.Cleanup(func() { _ = nc.Close() })
	c := java.NewConn(nc)

	if err := v777.WritePacket(c, &v777.HandshakeIntentionPacket{
		ProtocolVersion: v777.ProtocolVersion, HostName: "127.0.0.1", Port: 25565, Intention: v777.IntentionLogin,
	}); err != nil {
		t.Fatal(err)
	}
	if err := v777.WritePacket(c, &v777.LoginHelloC2SPacket{Name: name, ProfileID: uuid.New()}); err != nil {
		t.Fatal(err)
	}
	id, body, err := c.ReadPacket()
	if err != nil || id != v777.LoginS2CFinished {
		t.Fatalf("LoginFinished read: id=%#x err=%v", id, err)
	}
	var fin v777.LoginFinishedPacket
	fin.Decode(java.NewReader(body))
	if err := v777.WritePacket(c, &v777.LoginAcknowledgedPacket{}); err != nil {
		t.Fatal(err)
	}
	if err := v777.WritePacket(c, &v777.ConfigClientInformationPacket{
		Language: "en_us", ViewDistance: 3, MainHand: v777.ArmRight,
	}); err != nil {
		t.Fatal(err)
	}
	for {
		pid, pbody, err := c.ReadPacket()
		if err != nil {
			t.Fatalf("config read: %v", err)
		}
		switch pid {
		case v777.ConfigS2CSelectKnownPacks:
			var pk v777.ConfigSelectKnownPacksS2CPacket
			pk.Decode(java.NewReader(pbody))
			if err := v777.WritePacket(c, &v777.ConfigSelectKnownPacksC2SPacket{Packs: pk.Packs}); err != nil {
				t.Fatal(err)
			}
		case v777.ConfigS2CFinishConfiguration:
			if err := v777.WritePacket(c, &v777.ConfigFinishAckPacket{}); err != nil {
				t.Fatal(err)
			}
			return c, nc
		}
	}
}

func TestRealBedrockAndJavaCrossPlay(t *testing.T) {
	dir := t.TempDir()
	uc := server.DefaultConfig()
	uc.World.SaveData, uc.Players.SaveData = false, false
	uc.Server.Name = "Dual Cross-Play Server"
	uc.Server.IdentityKey = "name"
	uc.Whitelist.File = filepath.Join(dir, "white-list.toml")
	conf, err := uc.Config(slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	conf.Log = slog.New(slog.DiscardHandler)
	conf.SaveInterval = -1
	conf.ReadOnlyWorld = true
	conf.RandomTickSpeed = -1
	conf.DisableNether, conf.DisableEnd = true, true
	conf.MaxPlayers = 16
	conf.MaxChunkRadius = 4
	conf.Generator = func(dim world.Dimension, _ int64) world.Generator {
		return generator.NewFlat(biome.Plains{}, []world.Block{block.Grass{}, block.Dirt{}, block.Dirt{}, block.Bedrock{}})
	}

	bLn := &memBedrockConnListener{ch: make(chan bedrocksession.Conn, 4), closed: make(chan struct{})}
	var javaAddr string
	conf.Listeners = []func(server.Config, server.Host) (server.Listener, error){
		func(c server.Config, _ server.Host) (server.Listener, error) {
			return bedrocksession.Listen(bLn, bedrocksession.ListenConfig{
				Log:    c.Log,
				Blocks: c.Blocks,
			}), nil
		},
		func(c server.Config, _ server.Host) (server.Listener, error) {
			l, err := javasession.Listen("127.0.0.1:0", javasession.ListenConfig{
				Log:                  c.Log,
				AuthEnabled:          false,
				CompressionThreshold: -1,
				MaxPlayers:           c.MaxPlayers,
				MaxChunkRadius:       c.MaxChunkRadius,
				Allower:              c.Allower,
				Blocks:               c.Blocks,
			})
			if err != nil {
				return nil, err
			}
			javaAddr = l.Addr().String()
			return l, nil
		},
	}

	srv := conf.New()
	srv.Listen()
	t.Cleanup(func() { _ = srv.Close() })

	joinedNames := make(chan string, 2)
	go func() {
		for p := range srv.Accept() {
			p.Teleport(mgl64.Vec3{0.5, -60, 0.5})
			_ = p.Inventory().SetItem(0, item.NewStack(block.Stone{}, 16))
			p.SetGameMode(world.GameModeCreative)
			joinedNames <- p.Name()
		}
	}()

	// 1. Connect real Bedrock client (through bedrock/session.Listen).
	bedrockUID := uuid.MustParse("00000000-0000-4000-8000-000000008888")
	bedrockConn := newMemBedrockConn("BedrockPlayer", "2535400000000888", bedrockUID)
	bLn.ch <- bedrockConn
	if got := <-joinedNames; got != "BedrockPlayer" {
		t.Fatalf("first join = %q, want BedrockPlayer", got)
	}
	bedrockConn.in <- &mc.RequestChunkRadiusPacket{ChunkRadius: 2}

	// 2. Connect real Java 26.3 TCP client (through java/session.Listen).
	javaConn, _ := dialJavaCrossTCP(t, javaAddr, "JavaPlayer")
	if got := <-joinedNames; got != "JavaPlayer" {
		t.Fatalf("second join = %q, want JavaPlayer", got)
	}
	javaUID := java.OfflineUUID("JavaPlayer")

	// 3. Java receives PlayerInfoUpdate + AddEntity + SetEntityData for BedrockPlayer, and acknowledges teleport to (0.5,-60,0.5).
	var jSawBList, jSawBSpawn, jSawBMeta, jSawPos bool
	var bedrockEID int32 = -1
	var jPos v777.PositionAndRotation
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) && (!jSawBList || !jSawBSpawn || !jSawBMeta || !jSawPos) {
		pid, pbody, err := javaConn.ReadPacket()
		if err != nil {
			t.Fatalf("java read: %v", err)
		}
		r := java.NewReader(pbody)
		switch pid {
		case v777.PlayS2CPlayerInfoUpdate:
			var pk v777.PlayS2CPlayerInfoUpdatePacket
			pk.Decode(r)
			for _, e := range pk.Entries {
				if e.ProfileID == [16]byte(bedrockUID) && e.Name == "BedrockPlayer" {
					jSawBList = true
				}
			}
		case v777.PlayS2CAddEntity:
			var pk v777.PlayS2CAddEntityPacket
			pk.Decode(r)
			if pk.UUID == [16]byte(bedrockUID) {
				bedrockEID = pk.EntityID
				jSawBSpawn = true
			}
		case v777.PlayS2CSetEntityData:
			var pk v777.PlayS2CSetEntityDataPacket
			pk.Decode(r)
			if bedrockEID != -1 && pk.EntityID == bedrockEID && len(pk.Items) > 0 {
				jSawBMeta = true
			}
		case v777.PlayS2CPlayerPosition:
			var pk v777.PlayS2CPlayerPositionPacket
			pk.Decode(r)
			jPos = v777.PositionAndRotation{Pos: pk.Change.Pos, Yaw: pk.Change.Yaw, Pitch: pk.Change.Pitch}
			_ = v777.WritePacket(javaConn, &v777.PlayC2SAcceptTeleportationPacket{IDField: pk.TeleportID, PosRot: jPos})
			if pk.Change.Pos.X == 0.5 && pk.Change.Pos.Y == -60 && pk.Change.Pos.Z == 0.5 {
				jSawPos = true
			}
		case v777.PlayS2CChunkBatchFinished:
			_ = v777.WritePacket(javaConn, &v777.PlayC2SChunkBatchReceivedPacket{DesiredChunksPerTick: 16})
		case v777.PlayS2CKeepAlive:
			var pk v777.PlayS2CKeepAlivePacket
			pk.Decode(r)
			_ = v777.WritePacket(javaConn, &v777.PlayC2SKeepAlivePacket{KeepAliveID: pk.KeepAliveID})
		}
	}
	if !jSawBList || !jSawBSpawn || !jSawBMeta || !jSawPos {
		t.Fatalf("Java missed BedrockPlayer: list=%t spawn=%t meta=%t pos=%t", jSawBList, jSawBSpawn, jSawBMeta, jSawPos)
	}

	// 4. Bedrock receives PlayerList (add) and AddPlayer for JavaPlayer.
	var bSawJList, bSawJSpawn bool
	var javaBedrockRuntimeID uint64
	bDeadline := time.After(8 * time.Second)
	for !bSawJList || !bSawJSpawn {
		select {
		case pk := <-bedrockConn.out:
			switch p := pk.(type) {
			case *mc.PlayerListPacket:
				for _, e := range p.Entries {
					if e.ActionType == mc.PlayerListActionAdd && e.Username == "JavaPlayer" {
						bSawJList = true
					}
				}
			case *mc.AddPlayerPacket:
				if p.Username == "JavaPlayer" || p.UUID == [16]byte(javaUID) {
					javaBedrockRuntimeID = p.EntityRuntimeID
					bSawJSpawn = true
				}
			}
		case <-bDeadline:
			t.Fatalf("Bedrock missed JavaPlayer: list=%t spawn=%t", bSawJList, bSawJSpawn)
		}
	}

	// 5. Java moves, chats, and places Stone at (3, -60, 0) -> Bedrock observes Move, Text, UpdateBlock.
	_ = v777.WritePacket(javaConn, &v777.PlayC2SMovePlayerPosPacket{X: jPos.Pos.X + 0.25, Y: jPos.Pos.Y, Z: jPos.Pos.Z})
	_ = v777.WritePacket(javaConn, &v777.PlayC2SChatPacket{Message: "real java to bedrock chat"})
	_ = v777.WritePacket(javaConn, &v777.PlayC2SUseItemOnPacket{
		Hand: v777.HandMain,
		Hit: v777.BlockHitResult{
			Pos: java.Position{X: 3, Y: -61, Z: 0}, Direction: int32(cube.FaceUp), CursorX: 0.5, CursorY: 1, CursorZ: 0.5,
		},
		Sequence: 1,
	})

	var bSawMove, bSawChat, bSawBlock bool
	bDeadline = time.After(8 * time.Second)
	for !bSawMove || !bSawChat || !bSawBlock {
		select {
		case pk := <-bedrockConn.out:
			switch p := pk.(type) {
			case *mc.MoveActorDeltaPacket:
				if p.EntityRuntimeID == javaBedrockRuntimeID {
					bSawMove = true
				}
			case *mc.MoveActorAbsolutePacket:
				if p.EntityRuntimeID == javaBedrockRuntimeID {
					bSawMove = true
				}
			case *mc.MovePlayerPacket:
				if p.EntityRuntimeID == javaBedrockRuntimeID {
					bSawMove = true
				}
			case *mc.TextPacket:
				if strings.Contains(p.Message, "real java to bedrock chat") {
					bSawChat = true
				}
			case *mc.UpdateBlockPacket:
				if p.Position == [3]int32{3, -60, 0} && p.NewBlockRuntimeID != 0 {
					bSawBlock = true
				}
			}
		case <-bDeadline:
			t.Fatalf("Bedrock missed Java actions: move=%t chat=%t block=%t", bSawMove, bSawChat, bSawBlock)
		}
	}

	// 6. Bedrock acknowledges its teleport position, then sends PlayerAuthInput (move), TextPacket (chat),
	// and InventoryTransaction UseItem (place block at (4,-60,0))
	// -> Java observes MoveEntity/EntityPositionSync, SystemChat, BlockUpdate!
	bedrockConn.in <- &mc.PlayerAuthInputPacket{
		Position: mgl32.Vec3{0.5, float32(-60 + 1.62), 0.5},
		Tick:     1,
	}
	bedrockConn.in <- &mc.PlayerAuthInputPacket{
		Position: mgl32.Vec3{0.5, float32(-60 + 1.62), 0.75},
		Tick:     2,
	}
	bedrockConn.in <- &mc.TextPacket{
		TextType:   mc.TextTypeChat,
		SourceName: "BedrockPlayer",
		XUID:       "2535400000000888",
		Message:    "real bedrock to java chat",
	}
	bedrockConn.in <- &mc.InventoryTransactionPacket{TransactionData: &mc.UseItemTransactionData{
		ActionType:       mc.UseItemActionClickBlock,
		TriggerType:      mc.TriggerTypePlayerInput,
		BlockPosition:    [3]int32{4, -61, 0},
		BlockFace:        int32(cube.FaceUp),
		HotBarSlot:       0,
		Position:         mgl32.Vec3{0.5, float32(-60 + 1.62), 0.75},
		ClickedPosition:  mgl32.Vec3{0.5, 1, 0.5},
		ClientPrediction: mc.ClientPredictionSuccess,
	}}

	var jSawMove, jSawChat, jSawBlock bool
	deadline = time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) && (!jSawMove || !jSawChat || !jSawBlock) {
		pid, pbody, err := javaConn.ReadPacket()
		if err != nil {
			t.Fatalf("java read actions: %v", err)
		}
		r := java.NewReader(pbody)
		switch pid {
		case v777.PlayS2CMoveEntityPos, v777.PlayS2CMoveEntityPosRot, v777.PlayS2CEntityPositionSync:
			jSawMove = true
		case v777.PlayS2CSystemChat:
			var pk v777.PlayS2CSystemChatPacket
			pk.Decode(r)
			if strings.Contains(fmt.Sprint(pk.Content), "real bedrock to java chat") {
				jSawChat = true
			}
		case v777.PlayS2CBlockUpdate:
			var pk v777.PlayS2CBlockUpdatePacket
			pk.Decode(r)
			if pk.Pos == (java.Position{X: 4, Y: -60, Z: 0}) && pk.BlockState != 0 {
				jSawBlock = true
			}
		case v777.PlayS2CKeepAlive:
			var pk v777.PlayS2CKeepAlivePacket
			pk.Decode(r)
			_ = v777.WritePacket(javaConn, &v777.PlayC2SKeepAlivePacket{KeepAliveID: pk.KeepAliveID})
		}
	}
	if !jSawMove || !jSawChat || !jSawBlock {
		t.Fatalf("Java missed Bedrock actions: move=%t chat=%t block=%t", jSawMove, jSawChat, jSawBlock)
	}

	// 7. Disconnect Java -> Bedrock sees PlayerListActionRemove + RemoveActor; verify JavaPlayer leaves server.
	_ = javaConn.Close()
	var bSawRemoveList, bSawRemoveActor bool
	bDeadline = time.After(6 * time.Second)
	for !bSawRemoveList || !bSawRemoveActor {
		select {
		case pk := <-bedrockConn.out:
			switch p := pk.(type) {
			case *mc.PlayerListPacket:
				for _, e := range p.Entries {
					if e.ActionType == mc.PlayerListActionRemove && e.UUID == [16]byte(javaUID) {
						bSawRemoveList = true
					}
				}
			case *mc.RemoveActorPacket:
				if p.EntityUniqueID == int64(javaBedrockRuntimeID) || javaBedrockRuntimeID != 0 {
					bSawRemoveActor = true
				}
			}
		case <-bDeadline:
			t.Fatalf("Bedrock missed Java disconnect: listRemove=%t removeActor=%t", bSawRemoveList, bSawRemoveActor)
		}
	}

	dl := time.Now().Add(2 * time.Second)
	for time.Now().Before(dl) {
		if _, ok := srv.PlayerByName("JavaPlayer"); !ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := srv.PlayerByName("JavaPlayer"); ok {
		t.Fatal("JavaPlayer still listed on server after disconnect")
	}
}

type crossMVJavaClient struct {
	t      *testing.T
	proto  int32
	name   string
	conn   *java.Conn
	raw    net.Conn
	s2cRev map[int32]int32
	notify chan struct{}
	done   chan struct{}

	writeMu  sync.Mutex
	mu       sync.Mutex
	gotLogin bool
	gotPos   bool
	spawnPos v777.Vec3
	chunk00  []v777.LevelChunkSection
	peers    map[string][16]byte
	spawned  map[[16]byte]int32
	moved    map[int32]bool
	chats    []string
}

func codecForCrossProto(proto int32) (*codec.Codec, string) {
	switch proto {
	case 775:
		return codec.V775, "26.1.2"
	case 776:
		return codec.V776, "26.2"
	case 777:
		return codec.V777, "26.3"
	default:
		panic(fmt.Sprintf("unsupported crossplay proto %d", proto))
	}
}

func dialCrossMVJava(t *testing.T, addr, name string, proto int32) *crossMVJavaClient {
	t.Helper()
	wireCodec, packVer := codecForCrossProto(proto)
	nc, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial %s for %s: %v", addr, name, err)
	}
	_ = nc.SetDeadline(time.Now().Add(15 * time.Second))
	jc := java.NewConn(nc)

	var uid [16]byte
	copy(uid[:], name)
	if err := v777.WritePacket(jc, &v777.HandshakeIntentionPacket{
		ProtocolVersion: proto,
		HostName:        "127.0.0.1",
		Port:            25565,
		Intention:       v777.IntentionLogin,
	}); err != nil {
		t.Fatalf("handshake(%s): %v", name, err)
	}
	if err := v777.WritePacket(jc, &v777.LoginHelloC2SPacket{Name: name, ProfileID: uid}); err != nil {
		t.Fatalf("login hello(%s): %v", name, err)
	}

loginLoop:
	for {
		id, body, err := jc.ReadPacket()
		if err != nil {
			t.Fatalf("login read(%s): %v", name, err)
		}
		switch id {
		case v777.LoginS2CCompression:
			var comp v777.LoginCompressionPacket
			r := java.NewReader(body)
			comp.Decode(r)
			jc.SetCompression(int(comp.Threshold))
		case v777.LoginS2CFinished:
			if err := v777.WritePacket(jc, &v777.LoginAcknowledgedPacket{}); err != nil {
				t.Fatalf("login ack(%s): %v", name, err)
			}
			break loginLoop
		case v777.LoginS2CDisconnect:
			t.Fatalf("login disconnect(%s): %s", name, string(body))
		}
	}

	idKnownPacks, _ := wireCodec.WireID(codec.StateConfig, v777.ConfigS2CSelectKnownPacks)
	idFinishCfg, _ := wireCodec.WireID(codec.StateConfig, v777.ConfigS2CFinishConfiguration)
	for {
		id, _, err := jc.ReadPacket()
		if err != nil {
			t.Fatalf("config read(%s): %v", name, err)
		}
		switch id {
		case idKnownPacks:
			if err := v777.WritePacket(jc, &v777.ConfigSelectKnownPacksC2SPacket{
				Packs: []v777.KnownPack{{Namespace: "minecraft", ID: "core", Version: packVer}},
			}); err != nil {
				t.Fatalf("known packs(%s): %v", name, err)
			}
		case idFinishCfg:
			if err := v777.WritePacket(jc, &v777.ConfigFinishAckPacket{}); err != nil {
				t.Fatalf("finish config(%s): %v", name, err)
			}
			goto joined
		}
	}

joined:
	_ = nc.SetDeadline(time.Time{})
	s2cRev := make(map[int32]int32)
	for v777ID := int32(0); v777ID <= 0x8F; v777ID++ {
		if wID, ok := wireCodec.WireID(codec.StatePlay, v777ID); ok {
			s2cRev[wID] = v777ID
		}
	}
	cl := &crossMVJavaClient{
		t:       t,
		proto:   proto,
		name:    name,
		conn:    jc,
		raw:     nc,
		s2cRev:  s2cRev,
		notify:  make(chan struct{}, 1),
		done:    make(chan struct{}),
		peers:   make(map[string][16]byte),
		spawned: make(map[[16]byte]int32),
		moved:   make(map[int32]bool),
	}
	go cl.readLoop()
	spawned := false
	defer func() {
		if !spawned {
			cl.close()
		}
	}()
	cl.waitSpawn()
	spawned = true
	return cl
}

func (c *crossMVJavaClient) close() {
	_ = c.raw.Close()
	<-c.done
}

func (c *crossMVJavaClient) writePacket(pk v777.Packet) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return v777.WritePacket(c.conn, pk)
}

func (c *crossMVJavaClient) writeRaw(id int32, b []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.conn.WritePacket(id, b)
}

func (c *crossMVJavaClient) signal() {
	select {
	case c.notify <- struct{}{}:
	default:
	}
}

func (c *crossMVJavaClient) readLoop() {
	defer close(c.done)
	for {
		_ = c.raw.SetReadDeadline(time.Now().Add(15 * time.Second))
		wireID, body, err := c.conn.ReadPacket()
		if err != nil {
			return
		}
		v777ID, ok := c.s2cRev[wireID]
		if !ok {
			v777ID = wireID
		}
		switch v777ID {
		case v777.PlayS2CKeepAlive:
			var pk v777.PlayS2CKeepAlivePacket
			r := java.NewReader(body)
			pk.Decode(r)
			_ = c.writePacket(&v777.PlayC2SKeepAlivePacket{KeepAliveID: pk.KeepAliveID})
			continue
		case v777.PlayS2CChunkBatchFinished:
			_ = c.writePacket(&v777.PlayC2SChunkBatchReceivedPacket{DesiredChunksPerTick: 20})
		case v777.PlayS2CLogin:
			c.mu.Lock()
			c.gotLogin = true
			c.mu.Unlock()
			c.signal()
		case v777.PlayS2CPlayerPosition:
			var pk v777.PlayS2CPlayerPositionPacket
			r := java.NewReader(body)
			pk.Decode(r)
			if r.Err() == nil {
				w := java.NewWriter()
				if c.proto >= 777 {
					(&v777.PlayC2SAcceptTeleportationPacket{
						IDField: pk.TeleportID,
						PosRot:  v777.PositionAndRotation{Pos: pk.Change.Pos, Yaw: pk.Change.Yaw, Pitch: pk.Change.Pitch},
					}).Encode(w)
				} else {
					w.VarInt(pk.TeleportID)
				}
				_ = c.writeRaw(v777.PlayC2SAcceptTeleportation, w.B)
				_ = c.writePacket(&v777.PlayC2SPlayerLoadedPacket{})
				c.mu.Lock()
				c.spawnPos = pk.Change.Pos
				c.gotPos = true
				c.mu.Unlock()
				c.signal()
			}
		case v777.PlayS2CLevelChunkWithLight:
			var ck v777.PlayS2CLevelChunkWithLightPacket
			r := java.NewReader(body)
			ck.DecodeWith(r, c.proto >= 777)
			if r.Err() == nil && r.Len() == 0 && ck.X == 0 && ck.Z == 0 {
				secs, err := v777.DecodeChunkSectionsWith(ck.ChunkData.Data, 24, c.proto >= 778)
				if err == nil {
					c.mu.Lock()
					c.chunk00 = secs
					c.mu.Unlock()
					c.signal()
				}
			}
		case v777.PlayS2CPlayerInfoUpdate:
			var pi v777.PlayS2CPlayerInfoUpdatePacket
			r := java.NewReader(body)
			pi.Decode(r)
			if r.Err() == nil {
				c.mu.Lock()
				for _, e := range pi.Entries {
					if e.Name != "" {
						c.peers[e.Name] = e.ProfileID
					}
				}
				c.mu.Unlock()
				c.signal()
			}
		case v777.PlayS2CAddEntity:
			var ae v777.PlayS2CAddEntityPacket
			r := java.NewReader(body)
			ae.Decode(r)
			if r.Err() == nil {
				c.mu.Lock()
				c.spawned[ae.UUID] = ae.EntityID
				c.mu.Unlock()
				c.signal()
			}
		case v777.PlayS2CMoveEntityPos, v777.PlayS2CMoveEntityPosRot, v777.PlayS2CEntityPositionSync:
			r := java.NewReader(body)
			eid := r.VarInt()
			if r.Err() == nil {
				c.mu.Lock()
				c.moved[eid] = true
				c.mu.Unlock()
				c.signal()
			}
		case v777.PlayS2CSystemChat:
			var sc v777.PlayS2CSystemChatPacket
			r := java.NewReader(body)
			sc.Decode(r)
			if r.Err() == nil {
				txt := crossStringifyNBT(sc.Content)
				c.mu.Lock()
				c.chats = append(c.chats, txt)
				c.mu.Unlock()
				c.signal()
			}
		}
	}
}

func (c *crossMVJavaClient) waitUntil(desc string, cond func() bool) {
	c.t.Helper()
	deadline := time.After(8 * time.Second)
	for {
		c.mu.Lock()
		ok := cond()
		c.mu.Unlock()
		if ok {
			return
		}
		select {
		case <-c.notify:
		case <-deadline:
			c.mu.Lock()
			gotLogin, gotPos, hasChunk00 := c.gotLogin, c.gotPos, c.chunk00 != nil
			peers, spawned := len(c.peers), len(c.spawned)
			moved, chats := c.moved, c.chats
			c.mu.Unlock()
			c.t.Fatalf("%s timed out waiting for %s (login=%v pos=%v chunk00=%v peers=%d spawned=%d moved=%v chats=%q)",
				c.name, desc, gotLogin, gotPos, hasChunk00, peers, spawned, moved, chats)
		}
	}
}

func (c *crossMVJavaClient) waitSpawn() {
	c.waitUntil("PlayLogin and PlayerPos", func() bool {
		return c.gotLogin && c.gotPos
	})
}

func crossSectionStateAt(t *testing.T, secs []v777.LevelChunkSection, worldX, worldY, worldZ int) int32 {
	t.Helper()
	secIdx := (worldY - (-64)) >> 4
	bs := secs[secIdx].States
	if bs.BitsPerEntry == 0 {
		return bs.Value
	}
	idx := ((worldY & 15) << 8) | ((worldZ & 15) << 4) | (worldX & 15)
	vals := v777.UnpackPalettedIndices(bs.Data, int(bs.BitsPerEntry), 4096)
	palIdx := vals[idx]
	if len(bs.Palette) > 0 {
		return bs.Palette[palIdx]
	}
	return palIdx
}

func crossStringifyNBT(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any:
		var b strings.Builder
		if txt, ok := x["text"].(string); ok {
			b.WriteString(txt)
		}
		if extra, ok := x["extra"].([]any); ok {
			for _, elem := range extra {
				b.WriteString(crossStringifyNBT(elem))
			}
		}
		return b.String()
	case []any:
		var b strings.Builder
		for _, elem := range x {
			b.WriteString(crossStringifyNBT(elem))
		}
		return b.String()
	}
	return ""
}

func TestFourWayCrossPlayMultiVersion(t *testing.T) {
	uc := server.DefaultConfig()
	uc.World.SaveData = false
	uc.Players.SaveData = false
	conf, err := uc.Config(slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("server config: %v", err)
	}
	conf.Generator = func(world.Dimension, int64) world.Generator {
		return generator.NewFlat(biome.Plains{}, []world.Block{block.Grass{}, block.Dirt{}, block.Dirt{}, block.Bedrock{}})
	}

	bLn := &memBedrockConnListener{ch: make(chan bedrocksession.Conn, 4), closed: make(chan struct{})}
	var jLn *javasession.Listener
	conf.Listeners = []func(server.Config, server.Host) (server.Listener, error){
		func(c server.Config, _ server.Host) (server.Listener, error) {
			return bedrocksession.Listen(bLn, bedrocksession.ListenConfig{
				Log: c.Log, Blocks: c.Blocks,
			}), nil
		},
		func(c server.Config, _ server.Host) (server.Listener, error) {
			l, err := javasession.Listen("127.0.0.1:0", javasession.ListenConfig{
				Log: c.Log, AuthEnabled: false, CompressionThreshold: 256,
				MaxPlayers: c.MaxPlayers, MaxChunkRadius: c.MaxChunkRadius,
				Allower: c.Allower, Blocks: c.Blocks,
			})
			if err != nil {
				return nil, err
			}
			jLn = l
			return l, nil
		},
	}

	srv := conf.New()
	srv.Listen()
	defer func() { _ = srv.Close() }()

	// Place poplar_log, straw_bed (foot+head), and sulfur at (2..5, -60, 2) before clients join.
	<-srv.World().Exec(func(tx *world.Tx) {
		opts := &world.SetOpts{DisableBlockUpdates: true}
		tx.SetBlock(cube.Pos{2, -60, 2}, block.Log{Wood: block.PoplarWood(), Axis: cube.Y}, opts)
		tx.SetBlock(cube.Pos{3, -60, 2}, block.StrawBed{Facing: cube.East, Head: false}, opts)
		tx.SetBlock(cube.Pos{4, -60, 2}, block.StrawBed{Facing: cube.East, Head: true}, opts)
		tx.SetBlock(cube.Pos{5, -60, 2}, block.Sulfur{}, opts)
	})

	joinedNames := make(chan string, 8)
	go func() {
		for p := range srv.Accept() {
			p.Teleport(mgl64.Vec3{0.5, -60, 0.5})
			joinedNames <- p.Name()
		}
	}()

	javaAddr := jLn.Addr().String()
	bedrockUID := uuid.New()
	bConn := newMemBedrockConn("Bedrock4Way", "2535400000004444", bedrockUID)
	defer func() { _ = bConn.Close() }()
	bLn.ch <- bConn
	if got := <-joinedNames; got != "Bedrock4Way" {
		t.Fatalf("first join = %q, want Bedrock4Way", got)
	}
	bConn.in <- &mc.RequestChunkRadiusPacket{ChunkRadius: 2}

	c775 := dialCrossMVJava(t, javaAddr, "Java775", 775)
	defer c775.close()
	c776 := dialCrossMVJava(t, javaAddr, "Java776", 776)
	defer c776.close()
	c777 := dialCrossMVJava(t, javaAddr, "Java777", 777)
	defer c777.close()

	seenJoined := map[string]bool{"Bedrock4Way": true}
	for len(seenJoined) < 4 {
		seenJoined[<-joinedNames] = true
	}
	for _, want := range []string{"Java775", "Java776", "Java777"} {
		if !seenJoined[want] {
			t.Fatalf("missing joined player %q", want)
		}
	}

	// Verify mutual Roster on server contains all 4 players.
	if online := srv.Online(); len(online) != 4 {
		t.Fatalf("Online() count = %d, want 4 (%+v)", len(online), online)
	}

	// Verify ColumnCache isolation on chunk (0,0) and mutual Roster/AddEntity across 775, 776, and 777.
	allNames := []string{"Bedrock4Way", "Java775", "Java776", "Java777"}
	readStates := func(c *crossMVJavaClient) (poplarLog, bedFoot, bedHead, sulfur int32, peerEntIDs map[string]int32) {
		c.waitUntil("chunk (0,0), all 4 peers, and 3 peer spawns", func() bool {
			if c.chunk00 == nil || len(c.peers) < 4 {
				return false
			}
			for _, name := range allNames {
				uid, ok := c.peers[name]
				if !ok {
					return false
				}
				if name != c.name {
					if _, spawned := c.spawned[uid]; !spawned {
						return false
					}
				}
			}
			return true
		})
		c.mu.Lock()
		defer c.mu.Unlock()
		poplarLog = crossSectionStateAt(t, c.chunk00, 2, -60, 2)
		bedFoot = crossSectionStateAt(t, c.chunk00, 3, -60, 2)
		bedHead = crossSectionStateAt(t, c.chunk00, 4, -60, 2)
		sulfur = crossSectionStateAt(t, c.chunk00, 5, -60, 2)
		peerEntIDs = make(map[string]int32, 3)
		for _, name := range allNames {
			if name != c.name {
				peerEntIDs[name] = c.spawned[c.peers[name]]
			}
		}
		return poplarLog, bedFoot, bedHead, sulfur, peerEntIDs
	}

	log775, foot775, head775, sulf775, peers775 := readStates(c775)
	log776, foot776, head776, sulf776, peers776 := readStates(c776)
	log777, foot777, head777, sulf777, peers777 := readStates(c777)

	for _, id := range []int32{log775, foot775, head775, sulf775, log776, foot776, head776, sulf776, log777, foot777, head777, sulf777} {
		if id <= 0 {
			t.Fatalf("expected non-air block state ID, got %d", id)
		}
	}
	if log777 == log775 || log777 == log776 {
		t.Fatalf("expected 777 native poplar_log state (%d) to differ from 775 (%d) / 776 (%d)", log777, log775, log776)
	}
	if foot777 == foot775 || head777 == head775 || foot775 == head775 || foot777 == head777 {
		t.Fatalf("expected straw_bed (777 %d/%d) to differ from fallback (775 %d/%d)", foot777, head777, foot775, head775)
	}
	if sulf775 == sulf776 || sulf775 == sulf777 {
		t.Fatalf("expected 775 fallback sulfur/end_stone (%d) to differ from native 776 (%d) / 777 (%d)", sulf775, sulf776, sulf777)
	}

	// Bedrock sees all 3 Java players in PlayerList + AddPlayer.
	bList := make(map[string]bool)
	bSpawns := make(map[string]uint64)
	bDeadline := time.After(8 * time.Second)
	for len(bList) < 3 || len(bSpawns) < 3 {
		select {
		case pk := <-bConn.out:
			switch p := pk.(type) {
			case *mc.PlayerListPacket:
				for _, e := range p.Entries {
					if e.ActionType == mc.PlayerListActionAdd {
						bList[e.Username] = true
					}
				}
			case *mc.AddPlayerPacket:
				bSpawns[p.Username] = p.EntityRuntimeID
			}
		case <-bDeadline:
			t.Fatalf("Bedrock timed out waiting for 3 Java peers (list=%v spawns=%v)", bList, bSpawns)
		}
	}
	for _, want := range []string{"Java775", "Java776", "Java777"} {
		if !bList[want] || bSpawns[want] == 0 {
			t.Fatalf("Bedrock missing Java peer %q (list=%v spawns=%v)", want, bList, bSpawns)
		}
	}

	// Movement across Bedrock and all 3 Java versions + 4-way chat.
	bConn.in <- &mc.PlayerAuthInputPacket{
		Position: mgl32.Vec3{0.5, float32(-60 + 1.62), 0.5},
		Tick:     1,
	}
	bConn.in <- &mc.PlayerAuthInputPacket{
		Position: mgl32.Vec3{0.5, float32(-60 + 1.62), 0.75},
		Tick:     2,
	}
	c775.mu.Lock()
	pos775 := c775.spawnPos
	c775.mu.Unlock()
	_ = c775.writePacket(&v777.PlayC2SMovePlayerPosPacket{
		X: pos775.X + 0.4, Y: pos775.Y, Z: pos775.Z, Flags: v777.MoveFlagOnGround,
	})
	_ = c775.writePacket(&v777.PlayC2SChatPacket{
		Message: "4way-java775-chat", Timestamp: time.Now().UnixMilli(), LastSeen: v777.LastSeenUpdate{Acknowledged: make([]byte, 3)},
	})
	bConn.in <- &mc.TextPacket{
		TextType: mc.TextTypeChat, SourceName: "Bedrock4Way", XUID: "2535400000004444", Message: "4way-bedrock-chat",
	}

	var bSawMove, bSawChat bool
	bDeadline = time.After(8 * time.Second)
	for !bSawMove || !bSawChat {
		select {
		case pk := <-bConn.out:
			switch p := pk.(type) {
			case *mc.MoveActorDeltaPacket:
				if p.EntityRuntimeID == bSpawns["Java775"] {
					bSawMove = true
				}
			case *mc.MoveActorAbsolutePacket:
				if p.EntityRuntimeID == bSpawns["Java775"] {
					bSawMove = true
				}
			case *mc.MovePlayerPacket:
				if p.EntityRuntimeID == bSpawns["Java775"] {
					bSawMove = true
				}
			case *mc.TextPacket:
				if strings.Contains(p.Message, "4way-java775-chat") {
					bSawChat = true
				}
			}
		case <-bDeadline:
			t.Fatalf("Bedrock timed out waiting for move=%v chat=%v", bSawMove, bSawChat)
		}
	}

	checkPeerObs := func(jc *crossMVJavaClient, peerMap map[string]int32) {
		jc.waitUntil("Bedrock move and 4-way chat", func() bool {
			if !jc.moved[peerMap["Bedrock4Way"]] {
				return false
			}
			var sawBedrockChat, saw775Chat bool
			for _, msg := range jc.chats {
				if strings.Contains(msg, "4way-bedrock-chat") {
					sawBedrockChat = true
				}
				if strings.Contains(msg, "4way-java775-chat") {
					saw775Chat = true
				}
			}
			return sawBedrockChat && saw775Chat
		})
	}
	checkPeerObs(c775, peers775)
	checkPeerObs(c776, peers776)
	checkPeerObs(c777, peers777)
}

func dialJavaCrossOnlineTCP(t *testing.T, addr, name string, uid uuid.UUID, tokens map[string]string, mu *sync.Mutex) (*java.Conn, net.Conn, error) {
	t.Helper()
	nc, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return nil, nil, err
	}
	_ = nc.SetDeadline(time.Now().Add(10 * time.Second))
	c := java.NewConn(nc)
	if err := v777.WritePacket(c, &v777.HandshakeIntentionPacket{
		ProtocolVersion: v777.ProtocolVersion, HostName: "127.0.0.1", Port: 25565, Intention: v777.IntentionLogin,
	}); err != nil {
		_ = nc.Close()
		return nil, nil, err
	}
	if err := v777.WritePacket(c, &v777.LoginHelloC2SPacket{Name: name, ProfileID: uid}); err != nil {
		_ = nc.Close()
		return nil, nil, err
	}
	for {
		id, body, err := c.ReadPacket()
		if err != nil {
			_ = nc.Close()
			return nil, nil, err
		}
		switch id {
		case v777.LoginS2CHello:
			var hello v777.LoginHelloS2CPacket
			hello.Decode(java.NewReader(body))
			pubAny, err := x509.ParsePKIXPublicKey(hello.PublicKey)
			if err != nil {
				_ = nc.Close()
				return nil, nil, err
			}
			secret := make([]byte, 16)
			_, _ = rand.Read(secret)
			//nolint:staticcheck // Java Edition protocol mandates RSA PKCS#1 v1.5 for login encryption.
			encSecret, _ := rsa.EncryptPKCS1v15(rand.Reader, pubAny.(*rsa.PublicKey), secret)
			//nolint:staticcheck // Java Edition protocol mandates RSA PKCS#1 v1.5 for login encryption.
			encChal, _ := rsa.EncryptPKCS1v15(rand.Reader, pubAny.(*rsa.PublicKey), hello.Challenge)
			srvHash := java.ServerHash(hello.ServerID, secret, hello.PublicKey)
			mu.Lock()
			tokens[name+":"+srvHash] = hex.EncodeToString(uid[:])
			mu.Unlock()
			if err := v777.WritePacket(c, &v777.LoginKeyPacket{KeyBytes: encSecret, EncryptedChallenge: encChal}); err != nil {
				_ = nc.Close()
				return nil, nil, err
			}
			if err := c.EnableEncryption(secret); err != nil {
				_ = nc.Close()
				return nil, nil, err
			}
		case v777.LoginS2CCompression:
			var comp v777.LoginCompressionPacket
			comp.Decode(java.NewReader(body))
			c.SetCompression(int(comp.Threshold))
		case v777.LoginS2CFinished:
			if err := v777.WritePacket(c, &v777.LoginAcknowledgedPacket{}); err != nil {
				_ = nc.Close()
				return nil, nil, err
			}
			if err := v777.WritePacket(c, &v777.ConfigClientInformationPacket{
				Language: "en_us", ViewDistance: 3, MainHand: v777.ArmRight,
			}); err != nil {
				_ = nc.Close()
				return nil, nil, err
			}
			for {
				pid, pbody, err := c.ReadPacket()
				if err != nil {
					_ = nc.Close()
					return nil, nil, err
				}
				switch pid {
				case v777.ConfigS2CSelectKnownPacks:
					var pk v777.ConfigSelectKnownPacksS2CPacket
					pk.Decode(java.NewReader(pbody))
					_ = v777.WritePacket(c, &v777.ConfigSelectKnownPacksC2SPacket{Packs: pk.Packs})
				case v777.ConfigS2CDisconnect:
					var dp v777.ConfigDisconnectPacket
					dp.Decode(java.NewReader(pbody))
					_ = nc.Close()
					return nil, nil, fmt.Errorf("config disconnect: %s", crossStringifyNBT(dp.Reason))
				case v777.ConfigS2CFinishConfiguration:
					if err := v777.WritePacket(c, &v777.ConfigFinishAckPacket{}); err != nil {
						_ = nc.Close()
						return nil, nil, err
					}
					return c, nc, nil
				}
			}
		}
	}
}

func TestCrossPlayNameCollisionAndClearViewLayer(t *testing.T) {
	var authMu sync.Mutex
	tokens := make(map[string]string)
	mockSession := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/session/minecraft/hasJoined" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		user, sid := q.Get("username"), q.Get("serverId")
		authMu.Lock()
		uidHex, ok := tokens[user+":"+sid]
		authMu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": uidHex, "name": user, "properties": []any{}})
	}))
	defer mockSession.Close()

	uc := server.DefaultConfig()
	uc.World.SaveData, uc.Players.SaveData = false, false
	uc.Server.IdentityKey = "xuid"
	uc.Whitelist.File = filepath.Join(t.TempDir(), "white-list.toml")
	conf, err := uc.Config(slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("server config: %v", err)
	}
	conf.Generator = func(world.Dimension, int64) world.Generator {
		return generator.NewFlat(biome.Plains{}, []world.Block{block.Grass{}, block.Dirt{}, block.Dirt{}, block.Bedrock{}})
	}

	bLn := &memBedrockConnListener{ch: make(chan bedrocksession.Conn, 4), closed: make(chan struct{})}
	var jLn *javasession.Listener
	conf.Listeners = []func(server.Config, server.Host) (server.Listener, error){
		func(c server.Config, _ server.Host) (server.Listener, error) {
			return bedrocksession.Listen(bLn, bedrocksession.ListenConfig{Log: c.Log, Blocks: c.Blocks}), nil
		},
		func(c server.Config, _ server.Host) (server.Listener, error) {
			l, err := javasession.Listen("127.0.0.1:0", javasession.ListenConfig{
				Log: c.Log, AuthEnabled: true, SessionServerURL: mockSession.URL, CompressionThreshold: -1,
				MaxPlayers: c.MaxPlayers, MaxChunkRadius: c.MaxChunkRadius,
				Allower: c.Allower, Blocks: c.Blocks,
			})
			if err != nil {
				return nil, err
			}
			jLn = l
			return l, nil
		},
	}

	srv := conf.New()
	srv.Listen()
	defer func() { _ = srv.Close() }()

	joinedNames := make(chan string, 8)
	go func() {
		for p := range srv.Accept() {
			p.Teleport(mgl64.Vec3{0.5, -60, 0.5})
			joinedNames <- p.Name()
		}
	}()

	javaAddr := jLn.Addr().String()
	bedrockUID := uuid.MustParse("00000000-0000-4000-8000-00000000c011")
	bConn := newMemBedrockConn("CollisionName", "2535400000009001", bedrockUID)
	bConn.auth = true
	bLn.ch <- bConn
	if got := <-joinedNames; got != "CollisionName" {
		t.Fatalf("first join = %q, want CollisionName", got)
	}
	bConn.in <- &mc.RequestChunkRadiusPacket{ChunkRadius: 2}

	// Authenticated Java client with same username ("CollisionName") but different UUID
	// must be rejected on XUID identity mode.
	_, _, colErr := dialJavaCrossOnlineTCP(t, javaAddr, "CollisionName", uuid.New(), tokens, &authMu)
	if colErr == nil || !strings.Contains(strings.ToLower(colErr.Error()), "already online") {
		t.Fatalf("colliding Java join err = %v, want already online disconnect", colErr)
	}
	if _, ok := srv.PlayerByName("CollisionName"); !ok {
		t.Fatal("existing Bedrock player CollisionName should remain online after collision reject")
	}

	// Distinct Java player connects and sees Bedrock CollisionName; when Bedrock disconnects,
	// ClearViewLayer removes CollisionName from Java view layer (RemoveEntities + PlayerInfoRemove).
	jcPeer, ncPeer, err := dialJavaCrossOnlineTCP(t, javaAddr, "JavaPeerVis", uuid.New(), tokens, &authMu)
	if err != nil {
		t.Fatalf("dial JavaPeerVis: %v", err)
	}
	defer func() { _ = ncPeer.Close() }()
	if got := <-joinedNames; got != "JavaPeerVis" {
		t.Fatalf("second join = %q, want JavaPeerVis", got)
	}

	var bedrockEID int32 = -1
	var jSawAdd, jSawInfo bool
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) && (!jSawAdd || !jSawInfo) {
		id, body, err := jcPeer.ReadPacket()
		if err != nil {
			t.Fatalf("JavaPeerVis initial read err: %v", err)
		}
		r := java.NewReader(body)
		switch id {
		case v777.PlayS2CPlayerInfoUpdate:
			var pi v777.PlayS2CPlayerInfoUpdatePacket
			pi.Decode(r)
			for _, e := range pi.Entries {
				if e.ProfileID == [16]byte(bedrockUID) {
					jSawInfo = true
				}
			}
		case v777.PlayS2CAddEntity:
			var ae v777.PlayS2CAddEntityPacket
			ae.Decode(r)
			if ae.UUID == [16]byte(bedrockUID) {
				bedrockEID = ae.EntityID
				jSawAdd = true
			}
		case v777.PlayS2CPlayerPosition:
			var pp v777.PlayS2CPlayerPositionPacket
			pp.Decode(r)
			_ = v777.WritePacket(jcPeer, &v777.PlayC2SAcceptTeleportationPacket{
				IDField: pp.TeleportID,
				PosRot:  v777.PositionAndRotation{Pos: pp.Change.Pos, Yaw: pp.Change.Yaw, Pitch: pp.Change.Pitch},
			})
		case v777.PlayS2CChunkBatchFinished:
			_ = v777.WritePacket(jcPeer, &v777.PlayC2SChunkBatchReceivedPacket{DesiredChunksPerTick: 16})
		case v777.PlayS2CKeepAlive:
			var ka v777.PlayS2CKeepAlivePacket
			ka.Decode(r)
			_ = v777.WritePacket(jcPeer, &v777.PlayC2SKeepAlivePacket{KeepAliveID: ka.KeepAliveID})
		}
	}
	if !jSawAdd || !jSawInfo || bedrockEID == -1 {
		t.Fatalf("JavaPeerVis missing Bedrock visibility: add=%v info=%v eid=%d", jSawAdd, jSawInfo, bedrockEID)
	}

	_ = bConn.Close()
	var jSawRemoveEntity, jSawRemoveInfo bool
	deadline = time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) && (!jSawRemoveEntity || !jSawRemoveInfo) {
		id, body, err := jcPeer.ReadPacket()
		if err != nil {
			t.Fatalf("JavaPeerVis disconnect read err: %v", err)
		}
		r := java.NewReader(body)
		switch id {
		case v777.PlayS2CRemoveEntities:
			var re v777.PlayS2CRemoveEntitiesPacket
			re.Decode(r)
			for _, eid := range re.EntityIDs {
				if eid == bedrockEID {
					jSawRemoveEntity = true
				}
			}
		case v777.PlayS2CPlayerInfoRemove:
			var pr v777.PlayS2CPlayerInfoRemovePacket
			pr.Decode(r)
			for _, uid := range pr.ProfileIDs {
				if uid == [16]byte(bedrockUID) {
					jSawRemoveInfo = true
				}
			}
		case v777.PlayS2CKeepAlive:
			var ka v777.PlayS2CKeepAlivePacket
			ka.Decode(r)
			_ = v777.WritePacket(jcPeer, &v777.PlayC2SKeepAlivePacket{KeepAliveID: ka.KeepAliveID})
		}
	}
	if !jSawRemoveEntity || !jSawRemoveInfo {
		t.Fatalf("JavaPeerVis missed Bedrock disconnect cleanup: removeEnt=%v removeInfo=%v", jSawRemoveEntity, jSawRemoveInfo)
	}
}
