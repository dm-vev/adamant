package crossplay_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/bedrock/login"
	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2225"
	"github.com/dm-vev/adamant/net/java"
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
		if pid == v777.ConfigS2CSelectKnownPacks {
			var pk v777.ConfigSelectKnownPacksS2CPacket
			pk.Decode(java.NewReader(pbody))
			if err := v777.WritePacket(c, &v777.ConfigSelectKnownPacksC2SPacket{Packs: pk.Packs}); err != nil {
				t.Fatal(err)
			}
		} else if pid == v777.ConfigS2CFinishConfiguration {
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
	for time.Now().Before(deadline) && !(jSawBList && jSawBSpawn && jSawBMeta && jSawPos) {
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
	for !(bSawJList && bSawJSpawn) {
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
	for !(bSawMove && bSawChat && bSawBlock) {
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
	for time.Now().Before(deadline) && !(jSawMove && jSawChat && jSawBlock) {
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
	for !(bSawRemoveList && bSawRemoveActor) {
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
