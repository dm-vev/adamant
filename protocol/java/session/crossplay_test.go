package session_test

import (
	"context"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	javaadapter "github.com/dm-vev/adamant/protocol/java"
	"github.com/dm-vev/adamant/server"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/player/skin"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/biome"
	"github.com/dm-vev/adamant/server/world/generator"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
	"golang.org/x/text/language"
)

// simulatedBedrockClient models a non-Java (Bedrock XUID) peer sharing the
// server's World and client.Roster without creating a protocol/bedrock import.
type simulatedBedrockClient struct {
	client.Nop

	id        client.Identity
	profile   client.Profile
	roster    *client.Roster
	handle    *world.EntityHandle
	ctrl      client.Controllable
	loader    *world.Loader
	viewLayer *world.ViewLayer

	mu          sync.Mutex
	listed      map[uuid.UUID]string
	unlisted    []uuid.UUID
	seenEnts    map[uuid.UUID]struct{}
	movedEnts   map[uuid.UUID]mgl64.Vec3
	hiddenEnts  []uuid.UUID
	messages    []string
	blockStates map[cube.Pos]world.Block
	closed      bool
}

func newSimulatedBedrockClient(name, xuid string, id uuid.UUID) *simulatedBedrockClient {
	c := &simulatedBedrockClient{
		id:          client.Identity{Name: name, XUID: xuid, UUID: id, Authenticated: true},
		profile:     client.Profile{SelfSignedID: id.String()},
		listed:      make(map[uuid.UUID]string),
		seenEnts:    make(map[uuid.UUID]struct{}),
		movedEnts:   make(map[uuid.UUID]mgl64.Vec3),
		blockStates: make(map[cube.Pos]world.Block),
	}
	c.viewLayer = world.NewViewLayer(c)
	return c
}

func (c *simulatedBedrockClient) ViewLayer() *world.ViewLayer         { return c.viewLayer }
func (c *simulatedBedrockClient) ViewLayerEntityChanged(world.Entity) {}

func (c *simulatedBedrockClient) Bind(h *world.EntityHandle, _ skin.Skin) {
	c.handle = h
	c.roster.List(client.Listed{Identity: c.id, Handle: h, Client: c})
}

func (c *simulatedBedrockClient) Spawn(ctrl client.Controllable, tx *world.Tx) {
	c.ctrl = ctrl
	c.loader = world.NewLoader(4, tx.World(), c)
	c.loader.Move(tx, ctrl.Position())
	c.loader.Load(tx, 64)
	c.handle.SetController(c)
}

func (c *simulatedBedrockClient) Control(tx *world.Tx, e world.Entity) {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		_ = e.Close()
		return
	}
	if c.loader != nil {
		c.loader.Move(tx, e.Position())
		c.loader.Load(tx, 16)
	}
}

func (c *simulatedBedrockClient) ListPlayer(p client.Listed) {
	c.mu.Lock()
	c.listed[p.Identity.UUID] = p.Identity.Name
	c.mu.Unlock()
}

func (c *simulatedBedrockClient) UnlistPlayer(p client.Listed) {
	c.mu.Lock()
	delete(c.listed, p.Identity.UUID)
	c.unlisted = append(c.unlisted, p.Identity.UUID)
	c.mu.Unlock()
}

func (c *simulatedBedrockClient) ViewEntity(e world.Entity) {
	if e == nil || e.H() == c.handle {
		return
	}
	c.mu.Lock()
	c.seenEnts[e.H().UUID()] = struct{}{}
	c.mu.Unlock()
}

func (c *simulatedBedrockClient) HideEntity(e world.Entity) {
	if e == nil {
		return
	}
	c.mu.Lock()
	c.hiddenEnts = append(c.hiddenEnts, e.H().UUID())
	c.mu.Unlock()
}

func (c *simulatedBedrockClient) ViewEntityMove(e world.Entity, m *world.EntityMove) {
	if e == nil || m == nil || e.H() == c.handle {
		return
	}
	if m.Absolute || m.Changed&world.MovePosition != 0 {
		c.mu.Lock()
		c.movedEnts[e.H().UUID()] = m.Pos
		c.mu.Unlock()
	}
}

func (c *simulatedBedrockClient) ViewEntityMovement(e world.Entity, pos mgl64.Vec3, _ cube.Rotation, _ bool) {
	if e == nil || e.H() == c.handle {
		return
	}
	c.mu.Lock()
	c.movedEnts[e.H().UUID()] = pos
	c.mu.Unlock()
}

func (c *simulatedBedrockClient) ViewEntityTeleport(e world.Entity, pos mgl64.Vec3) {
	if e == nil || e.H() == c.handle {
		return
	}
	c.mu.Lock()
	c.movedEnts[e.H().UUID()] = pos
	c.mu.Unlock()
}

func (c *simulatedBedrockClient) ViewBlockUpdate(pos cube.Pos, b world.Block, layer int) {
	if layer != 0 {
		return
	}
	c.mu.Lock()
	c.blockStates[pos] = b
	c.mu.Unlock()
}

func (c *simulatedBedrockClient) ViewBlockUpdates(u *world.BlockUpdates) {
	if u == nil {
		return
	}
	c.mu.Lock()
	for _, bu := range u.Updates {
		if bu.Layer == 0 {
			c.blockStates[bu.Pos] = bu.Block
		}
	}
	c.mu.Unlock()
}

func (c *simulatedBedrockClient) SendMessage(t text.Text) {
	c.mu.Lock()
	c.messages = append(c.messages, t.Plain())
	c.mu.Unlock()
}

func (c *simulatedBedrockClient) Close(tx *world.Tx) {
	if c.loader != nil && tx != nil {
		c.loader.Close(tx)
	}
	if c.roster != nil {
		c.roster.Unlist(c)
	}
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
}

func (c *simulatedBedrockClient) CloseConnection() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
}

type crossJoin struct {
	c *simulatedBedrockClient
}

func (j *crossJoin) Login() client.Login {
	return client.Login{
		Identity: j.c.id,
		Profile:  j.c.profile,
		Locale:   language.English,
		Addr:     &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 19132},
	}
}

func (j *crossJoin) Start(_ context.Context, g client.Game) (client.Joining, error) {
	j.c.roster = g.Roster
	return j.c, nil
}

func (j *crossJoin) Reject(text.Text) { j.c.CloseConnection() }

type simBedrockListener struct {
	ch     chan client.Join
	closed chan struct{}
	once   sync.Once
}

func newSimBedrockListener() *simBedrockListener {
	return &simBedrockListener{ch: make(chan client.Join, 4), closed: make(chan struct{})}
}

func (l *simBedrockListener) Accept() (client.Join, error) {
	select {
	case j := <-l.ch:
		return j, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *simBedrockListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func TestJavaWithBedrockIdentityCrossPlay(t *testing.T) {
	conf, _, _, _ := newE2EFlatConfig(t, t.TempDir(), false)
	conf.Generator = func(dim world.Dimension, _ int64) world.Generator {
		return generator.NewFlat(biome.Plains{}, []world.Block{block.Grass{}, block.Dirt{}, block.Dirt{}, block.Bedrock{}})
	}

	var javaAddr string
	bedrockLn := newSimBedrockListener()
	conf.Listeners = []func(server.Config, server.Host) (server.Listener, error){
		func(c server.Config, host server.Host) (server.Listener, error) {
			l, err := javaadapter.Config{
				Address:              "127.0.0.1:0",
				AuthEnabled:          false,
				CompressionThreshold: -1,
			}.Listener(c, host)
			if err != nil {
				return nil, err
			}
			javaAddr = l.(interface{ Addr() net.Addr }).Addr().String()
			return l, nil
		},
		func(server.Config, server.Host) (server.Listener, error) {
			return bedrockLn, nil
		},
	}

	srv := conf.New()
	srv.Listen()
	t.Cleanup(func() { _ = srv.Close() })

	handles := make(chan *player.Player, 2)
	joinedHandles := make(chan *world.EntityHandle, 2)
	go func() {
		for p := range srv.Accept() {
			p.Teleport(mgl64.Vec3{0.5, -60, 0.5})
			_ = p.Inventory().SetItem(0, item.NewStack(block.Stone{}, 16))
			p.SetGameMode(world.GameModeCreative)
			joinedHandles <- p.H()
			_ = handles
		}
	}()

	// 1. Join Bedrock-identity peer first.
	bedrockUID := uuid.MustParse("00000000-0000-4000-8000-000000007777")
	bedrockCli := newSimulatedBedrockClient("BedrockMate", "2535400000000777", bedrockUID)
	bedrockLn.ch <- &crossJoin{c: bedrockCli}
	bedrockHandle := <-joinedHandles

	// 2. Join Java 26.3 client over TCP.
	javaCli := dialJavaTCP(t, javaAddr)
	javaCli.write(&v777.HandshakeIntentionPacket{
		ProtocolVersion: v777.ProtocolVersion, HostName: "127.0.0.1", Port: 25565, Intention: v777.IntentionLogin,
	})
	javaCli.write(&v777.LoginHelloC2SPacket{Name: "JavaCross", ProfileID: uuid.New()})
	if id, body := javaCli.read(); id != v777.LoginS2CFinished {
		t.Fatalf("expected LoginFinished, got %#x", id)
	} else {
		var fin v777.LoginFinishedPacket
		decodeStrictE2E(t, &fin, body)
	}
	javaCli.write(&v777.LoginAcknowledgedPacket{})
	javaCli.completeConfiguration()

	// Drain Java Play until it sees BedrockMate in PlayerInfoUpdate, AddEntity, SetEntityData, and own PlayerPosition.
	var sawBedrockList, sawBedrockSpawn, sawBedrockMeta, sawSelfPos bool
	var bedrockEID int32 = -1
	var javaPos v777.PositionAndRotation
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) && (!sawBedrockList || !sawBedrockSpawn || !sawBedrockMeta || !sawSelfPos) {
		pid, pbody := javaCli.read()
		switch pid {
		case v777.PlayS2CPlayerInfoUpdate:
			var pk v777.PlayS2CPlayerInfoUpdatePacket
			decodeStrictE2E(t, &pk, pbody)
			for _, e := range pk.Entries {
				if e.ProfileID == bedrockUID && e.Name == "BedrockMate" {
					sawBedrockList = true
				}
			}
		case v777.PlayS2CAddEntity:
			var pk v777.PlayS2CAddEntityPacket
			decodeStrictE2E(t, &pk, pbody)
			if pk.UUID == bedrockUID {
				bedrockEID = pk.EntityID
				sawBedrockSpawn = true
			}
		case v777.PlayS2CSetEntityData:
			var pk v777.PlayS2CSetEntityDataPacket
			decodeStrictE2E(t, &pk, pbody)
			if bedrockEID != -1 && pk.EntityID == bedrockEID && len(pk.Items) > 0 {
				sawBedrockMeta = true
			}
		case v777.PlayS2CPlayerPosition:
			var pk v777.PlayS2CPlayerPositionPacket
			decodeStrictE2E(t, &pk, pbody)
			javaPos = v777.PositionAndRotation{Pos: pk.Change.Pos, Yaw: pk.Change.Yaw, Pitch: pk.Change.Pitch}
			javaCli.write(&v777.PlayC2SAcceptTeleportationPacket{IDField: pk.TeleportID, PosRot: javaPos})
			if pk.Change.Pos.X == 0.5 && pk.Change.Pos.Y == -60 && pk.Change.Pos.Z == 0.5 {
				sawSelfPos = true
			}
		case v777.PlayS2CChunkBatchFinished:
			javaCli.write(&v777.PlayC2SChunkBatchReceivedPacket{DesiredChunksPerTick: 16})
		case v777.PlayS2CKeepAlive:
			var pk v777.PlayS2CKeepAlivePacket
			decodeStrictE2E(t, &pk, pbody)
			javaCli.write(&v777.PlayC2SKeepAlivePacket{KeepAliveID: pk.KeepAliveID})
		}
	}
	if !sawBedrockList || !sawBedrockSpawn || !sawBedrockMeta || !sawSelfPos {
		t.Fatalf("Java missed Bedrock peer: list=%t spawn=%t meta=%t selfPos=%t", sawBedrockList, sawBedrockSpawn, sawBedrockMeta, sawSelfPos)
	}

	javaHandle := <-joinedHandles
	javaUID := javaHandle.UUID()

	// Verify Bedrock client observed Java player in Roster + ViewEntity on shared world.
	waitCond := func(msg string, fn func() bool) {
		t.Helper()
		dl := time.Now().Add(5 * time.Second)
		for time.Now().Before(dl) {
			if fn() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatal(msg)
	}
	waitCond("Bedrock client did not see Java player in Roster or ViewEntity", func() bool {
		bedrockCli.mu.Lock()
		defer bedrockCli.mu.Unlock()
		_, listed := bedrockCli.listed[javaUID]
		_, spawned := bedrockCli.seenEnts[javaUID]
		return listed && spawned
	})

	// Test bidirectional movement, chat, and block updates.
	javaCli.write(&v777.PlayC2SMovePlayerPosPacket{X: javaPos.Pos.X + 0.25, Y: javaPos.Pos.Y, Z: javaPos.Pos.Z})
	javaCli.write(&v777.PlayC2SChatPacket{Message: "hello from java crossplay"})
	javaBlock := java.Position{X: 3, Y: -60, Z: 0}
	javaCli.write(&v777.PlayC2SUseItemOnPacket{
		Hand: v777.HandMain,
		Hit: v777.BlockHitResult{
			Pos: java.Position{X: 3, Y: -61, Z: 0}, Direction: int32(cube.FaceUp), CursorX: 0.5, CursorY: 1, CursorZ: 0.5,
		},
		Sequence: 1,
	})

	waitCond("Bedrock client did not receive Java move, chat, and block update", func() bool {
		bedrockCli.mu.Lock()
		defer bedrockCli.mu.Unlock()
		_, moved := bedrockCli.movedEnts[javaUID]
		chatted := slices.ContainsFunc(bedrockCli.messages, func(s string) bool {
			return strings.Contains(s, "hello from java crossplay")
		})
		blk, ok := bedrockCli.blockStates[cube.Pos{3, -60, 0}]
		_, isStone := blk.(block.Stone)
		return moved && chatted && ok && isStone
	})

	// Bedrock side triggers move, chat, and block place -> verify Java client receives all three.
	if err := player.Do(bedrockHandle, func(tx *world.Tx, p *player.Player) {
		p.Move(mgl64.Vec3{0.25, 0, 0.25}, 0, 0)
		p.Chat("hello from bedrock crossplay")
		tx.SetBlock(cube.Pos{4, -60, 0}, block.Stone{}, nil)
	}).Wait(context.Background()); err != nil {
		t.Fatal(err)
	}

	var sawBedrockMove, sawBedrockChat, sawBedrockBlock bool
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && (!sawBedrockMove || !sawBedrockChat || !sawBedrockBlock) {
		pid, pbody := javaCli.read()
		switch pid {
		case v777.PlayS2CMoveEntityPos, v777.PlayS2CMoveEntityPosRot, v777.PlayS2CEntityPositionSync:
			sawBedrockMove = true
		case v777.PlayS2CSystemChat:
			var pk v777.PlayS2CSystemChatPacket
			decodeStrictE2E(t, &pk, pbody)
			if strings.Contains(fmt.Sprint(pk.Content), "hello from bedrock crossplay") {
				sawBedrockChat = true
			}
		case v777.PlayS2CBlockUpdate:
			var pk v777.PlayS2CBlockUpdatePacket
			decodeStrictE2E(t, &pk, pbody)
			if pk.Pos == (java.Position{X: 4, Y: -60, Z: 0}) && pk.BlockState != 0 {
				sawBedrockBlock = true
			}
		case v777.PlayS2CKeepAlive:
			var pk v777.PlayS2CKeepAlivePacket
			decodeStrictE2E(t, &pk, pbody)
			javaCli.write(&v777.PlayC2SKeepAlivePacket{KeepAliveID: pk.KeepAliveID})
		}
	}
	if !sawBedrockMove || !sawBedrockChat || !sawBedrockBlock {
		t.Fatalf("Java missed Bedrock actions: move=%t chat=%t block=%t", sawBedrockMove, sawBedrockChat, sawBedrockBlock)
	}

	// Disconnect Bedrock player -> verify Java observes PlayerInfoRemove + RemoveEntities.
	if err := player.Do(bedrockHandle, func(_ *world.Tx, p *player.Player) {
		_ = p.Close()
	}).Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	var sawRemoveInfo, sawRemoveEnt bool
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && (!sawRemoveInfo || !sawRemoveEnt) {
		pid, pbody := javaCli.read()
		switch pid {
		case v777.PlayS2CPlayerInfoRemove:
			var pk v777.PlayS2CPlayerInfoRemovePacket
			decodeStrictE2E(t, &pk, pbody)
			if slices.Contains(pk.ProfileIDs, [16]byte(bedrockUID)) {
				sawRemoveInfo = true
			}
		case v777.PlayS2CRemoveEntities:
			var pk v777.PlayS2CRemoveEntitiesPacket
			decodeStrictE2E(t, &pk, pbody)
			if slices.Contains(pk.EntityIDs, bedrockEID) {
				sawRemoveEnt = true
			}
		}
	}
	if !sawRemoveInfo || !sawRemoveEnt {
		t.Fatalf("Java did not observe Bedrock disconnect removal: info=%t entity=%t", sawRemoveInfo, sawRemoveEnt)
	}
	_ = javaBlock
}
