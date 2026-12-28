package session_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	javaadapter "github.com/dm-vev/adamant/protocol/java"
	"github.com/dm-vev/adamant/protocol/java/session"
	"github.com/dm-vev/adamant/server"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/cmd/builtin"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/biome"
	"github.com/dm-vev/adamant/server/world/generator"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

type e2eJavaClient struct {
	t    *testing.T
	nc   net.Conn
	conn *java.Conn
}

func dialJavaTCP(t *testing.T, addr string) *e2eJavaClient {
	t.Helper()
	nc, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	_ = nc.SetDeadline(time.Now().Add(15 * time.Second))
	c := &e2eJavaClient{t: t, nc: nc, conn: java.NewConn(nc)}
	t.Cleanup(func() { _ = nc.Close() })
	return c
}

func (c *e2eJavaClient) write(pk v777.Packet) {
	c.t.Helper()
	if err := v777.WritePacket(c.conn, pk); err != nil {
		c.t.Fatalf("write %T: %v", pk, err)
	}
}

func (c *e2eJavaClient) read() (int32, []byte) {
	c.t.Helper()
	id, body, err := c.conn.ReadPacket()
	if err != nil {
		c.t.Fatalf("read packet: %v", err)
	}
	return id, body
}

func decodeStrictE2E(t *testing.T, pk v777.Packet, body []byte) {
	t.Helper()
	r := java.NewReader(body)
	pk.Decode(r)
	if err := r.Err(); err != nil {
		t.Fatalf("decode %T (id=%#x): %v", pk, pk.ID(), err)
	}
	if rem := r.Len(); rem != 0 {
		t.Fatalf("decode %T (id=%#x): %d trailing bytes", pk, pk.ID(), rem)
	}
}

func (c *e2eJavaClient) completeConfiguration() (regNames []string) {
	c.t.Helper()
	c.write(&v777.ConfigClientInformationPacket{
		Language:     "en_us",
		ViewDistance: 4,
		MainHand:     v777.ArmRight,
	})
	var gotKnown, gotTags, gotFinish bool
	for !gotFinish {
		id, body := c.read()
		switch id {
		case v777.ConfigS2CCustomPayload:
			var pk v777.ConfigCustomPayloadS2CPacket
			decodeStrictE2E(c.t, &pk, body)
		case v777.ConfigS2CSelectKnownPacks:
			var pk v777.ConfigSelectKnownPacksS2CPacket
			decodeStrictE2E(c.t, &pk, body)
			gotKnown = true
			c.write(&v777.ConfigSelectKnownPacksC2SPacket{Packs: pk.Packs})
		case v777.ConfigS2CRegistryData:
			var pk v777.ConfigRegistryDataPacket
			decodeStrictE2E(c.t, &pk, body)
			regNames = append(regNames, pk.Registry)
		case v777.ConfigS2CUpdateTags:
			var pk v777.ConfigUpdateTagsPacket
			decodeStrictE2E(c.t, &pk, body)
			if len(pk.Registries) == 0 {
				c.t.Fatal("ConfigUpdateTagsPacket had no tag registries")
			}
			gotTags = true
		case v777.ConfigS2CFinishConfiguration:
			var pk v777.ConfigFinishPacket
			decodeStrictE2E(c.t, &pk, body)
			gotFinish = true
		default:
			c.t.Fatalf("unexpected config packet %#x", id)
		}
	}
	if !gotKnown || !gotTags {
		c.t.Fatalf("incomplete config: known=%t tags=%t", gotKnown, gotTags)
	}
	if len(regNames) != 32 {
		c.t.Fatalf("received %d synced registries, want 32 (%v)", len(regNames), regNames)
	}
	c.write(&v777.ConfigFinishAckPacket{})
	return regNames
}

func newE2EFlatConfig(t *testing.T, dir string, online bool) (server.Config, *httptest.Server, *[]struct{ User, ServerID string }, *sync.Mutex) {
	t.Helper()
	uc := server.DefaultConfig()
	uc.World.SaveData, uc.Players.SaveData = false, false
	uc.Server.Name = "E2E Java 26.3"
	uc.Whitelist.File = filepath.Join(dir, "white-list.toml")
	if online {
		uc.Server.IdentityKey = "xuid"
		uc.Whitelist.Enabled = true
		uc.Whitelist.Enforce = true
	} else {
		uc.Server.IdentityKey = "name"
		uc.Whitelist.Enabled = false
	}
	conf, err := uc.Config(slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	conf.Log = slog.New(slog.DiscardHandler)
	conf.SaveInterval = -1
	conf.ReadOnlyWorld = true
	conf.RandomTickSpeed = -1
	conf.MaxPlayers = 16
	conf.MaxChunkRadius = 4
	conf.DisableNether = false
	conf.DisableEnd = false
	conf.Generator = func(dim world.Dimension, _ int64) world.Generator {
		switch dim {
		case world.Nether:
			return generator.NewFlat(biome.NetherWastes{}, []world.Block{block.Netherrack{}, block.Netherrack{}, block.Netherrack{}, block.Bedrock{}})
		case world.End:
			return generator.NewFlat(biome.End{}, []world.Block{block.EndStone{}, block.EndStone{}, block.EndStone{}, block.Bedrock{}})
		default:
			return generator.NewFlat(biome.Plains{}, []world.Block{block.Grass{}, block.Dirt{}, block.Dirt{}, block.Bedrock{}})
		}
	}

	var mu sync.Mutex
	var calls []struct{ User, ServerID string }
	var ts *httptest.Server
	if online {
		ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/session/minecraft/hasJoined" {
				http.NotFound(w, r)
				return
			}
			user := r.URL.Query().Get("username")
			sid := r.URL.Query().Get("serverId")
			mu.Lock()
			calls = append(calls, struct{ User, ServerID string }{User: user, ServerID: sid})
			mu.Unlock()

			var rawUID string
			switch user {
			case "AuthedHero":
				rawUID = "069a79f444e94726a5befca90e38aaf5"
			case "NotListed":
				rawUID = "11111111222243338444555555555555"
			default:
				w.WriteHeader(http.StatusNoContent)
				return
			}
			texRaw := fmt.Sprintf(`{"timestamp":1700000000000,"profileId":%q,"profileName":%q,"textures":{"SKIN":{"url":"http://textures.minecraft.net/texture/test123"}}}`, rawUID, user)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":   rawUID,
				"name": user,
				"properties": []map[string]string{
					{
						"name":      "textures",
						"value":     base64.StdEncoding.EncodeToString([]byte(texRaw)),
						"signature": "e2eSig_" + user,
					},
				},
			})
		}))
		t.Cleanup(ts.Close)
	}
	return conf, ts, &calls, &mu
}

type e2ePlayerEvents struct {
	mu      sync.Mutex
	moved   bool
	placed  []cube.Pos
	broken  []cube.Pos
	changed chan int
	quit    chan struct{}
}

type e2eTestHandler struct {
	player.NopHandler
	ev *e2ePlayerEvents
}

func (h *e2eTestHandler) HandleMove(_ *player.Context, _ mgl64.Vec3, _ cube.Rotation) {
	h.ev.mu.Lock()
	h.ev.moved = true
	h.ev.mu.Unlock()
}

func (h *e2eTestHandler) HandleBlockPlace(_ *player.Context, pos cube.Pos, _ world.Block) {
	h.ev.mu.Lock()
	h.ev.placed = append(h.ev.placed, pos)
	h.ev.mu.Unlock()
}

func (h *e2eTestHandler) HandleBlockBreak(_ *player.Context, pos cube.Pos, _ *[]item.Stack, _ *int) {
	h.ev.mu.Lock()
	h.ev.broken = append(h.ev.broken, pos)
	h.ev.mu.Unlock()
}

func (h *e2eTestHandler) HandleChangeWorld(_ *player.Player, _, after *world.World) {
	if after != nil {
		if id, ok := world.DimensionID(after.Dimension()); ok {
			select {
			case h.ev.changed <- id:
			default:
			}
		}
	}
}

func (h *e2eTestHandler) HandleQuit(*player.Player) {
	close(h.ev.quit)
}

func waitForE2EChunks(t *testing.T, cli *e2eJavaClient, loaded map[world.ChunkPos]struct{}, want ...world.ChunkPos) {
	t.Helper()
	allLoaded := func() bool {
		for _, cp := range want {
			if _, ok := loaded[cp]; !ok {
				return false
			}
		}
		return true
	}
	deadline := time.Now().Add(6 * time.Second)
	for !allLoaded() && time.Now().Before(deadline) {
		pid, pbody := cli.read()
		switch pid {
		case v777.PlayS2CLevelChunkWithLight:
			var pk v777.PlayS2CLevelChunkWithLightPacket
			decodeStrictE2E(t, &pk, pbody)
			loaded[world.ChunkPos{pk.X, pk.Z}] = struct{}{}
		case v777.PlayS2CChunkBatchFinished:
			cli.write(&v777.PlayC2SChunkBatchReceivedPacket{DesiredChunksPerTick: 16})
		case v777.PlayS2CKeepAlive:
			var pk v777.PlayS2CKeepAlivePacket
			decodeStrictE2E(t, &pk, pbody)
			cli.write(&v777.PlayC2SKeepAlivePacket{KeepAliveID: pk.KeepAliveID})
		}
	}
	if !allLoaded() {
		t.Fatalf("timed out waiting for chunks %v (loaded %d chunks)", want, len(loaded))
	}
}

func TestE2EOfflineFullFlow(t *testing.T) {
	conf, _, _, _ := newE2EFlatConfig(t, t.TempDir(), false)
	var addr string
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
			addr = l.(interface{ Addr() net.Addr }).Addr().String()
			return l, nil
		},
	}

	srv := conf.New()
	if _, err := srv.Op("E2EOffline"); err != nil {
		t.Fatal(err)
	}
	builtin.Register(srv)
	t.Cleanup(func() {
		cmd.SetPermissions(nil)
		cmd.SetOperatorChecker(nil)
	})
	srv.Listen()
	t.Cleanup(func() { _ = srv.Close() })

	ev := &e2ePlayerEvents{changed: make(chan int, 4), quit: make(chan struct{})}
	joinedHandle := make(chan *world.EntityHandle, 1)
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		for p := range srv.Accept() {
			_ = p.Inventory().SetItem(0, item.NewStack(block.Stone{}, 16))
			p.SetGameMode(world.GameModeCreative)
			p.Handle(&e2eTestHandler{ev: ev})
			joinedHandle <- p.H()
		}
	}()

	cli := dialJavaTCP(t, addr)
	cli.write(&v777.HandshakeIntentionPacket{
		ProtocolVersion: v777.ProtocolVersion,
		HostName:        "127.0.0.1",
		Port:            25565,
		Intention:       v777.IntentionLogin,
	})
	cli.write(&v777.LoginHelloC2SPacket{
		Name:      "E2EOffline",
		ProfileID: uuid.MustParse("00000000-0000-3000-8000-000000000099"),
	})

	id, body := cli.read()
	if id != v777.LoginS2CFinished {
		t.Fatalf("expected LoginFinished (%#x), got %#x", v777.LoginS2CFinished, id)
	}
	var fin v777.LoginFinishedPacket
	decodeStrictE2E(t, &fin, body)
	if fin.Profile.Name != "E2EOffline" || fin.Profile.ID != java.OfflineUUID("E2EOffline") {
		t.Fatalf("unexpected LoginFinished profile: %+v", fin.Profile)
	}
	if fin.SessionID == [16]byte{} {
		t.Fatal("LoginFinished missing non-zero 26.3 trailing SessionID")
	}

	cli.write(&v777.LoginAcknowledgedPacket{})
	regs := cli.completeConfiguration()
	if !slices.Contains(regs, "minecraft:dimension_type") {
		t.Fatalf("missing minecraft:dimension_type in synced registries: %v", regs)
	}

	// Drain initial Play bootstrap packets.
	seen := map[int32]int{}
	loadedChunks := map[world.ChunkPos]struct{}{}
	var spawnPos v777.PositionAndRotation
	var gotChunkStart, gotChunk, gotChunkEnd, gotCommands, gotSelfInfo, gotSpawnPos bool
	var overworldChunkCount int
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) && (seen[v777.PlayS2CLogin] <= 0 ||
		seen[v777.PlayS2CSetDefaultSpawnPosition] <= 0 ||
		seen[v777.PlayS2CChangeDifficulty] <= 0 ||
		seen[v777.PlayS2CPlayerAbilities] <= 0 ||
		seen[v777.PlayS2CSetHeldSlot] <= 0 ||
		!gotSelfInfo || !gotSpawnPos || !gotChunkStart || !gotChunk || !gotChunkEnd || !gotCommands) {
		pid, pbody := cli.read()
		seen[pid]++
		switch pid {
		case v777.PlayS2CLogin:
			var pk v777.PlayS2CLoginPacket
			decodeStrictE2E(t, &pk, pbody)
			if !slices.Contains(pk.Levels, "minecraft:overworld") || !slices.Contains(pk.Levels, "minecraft:the_nether") {
				t.Fatalf("Login Levels missing overworld/nether: %v", pk.Levels)
			}
		case v777.PlayS2CSetDefaultSpawnPosition:
			var pk v777.PlayS2CSetDefaultSpawnPositionPacket
			decodeStrictE2E(t, &pk, pbody)
		case v777.PlayS2CChangeDifficulty:
			var pk v777.PlayS2CChangeDifficultyPacket
			decodeStrictE2E(t, &pk, pbody)
		case v777.PlayS2CPlayerAbilities:
			var pk v777.PlayS2CPlayerAbilitiesPacket
			decodeStrictE2E(t, &pk, pbody)
		case v777.PlayS2CSetHeldSlot:
			var pk v777.PlayS2CSetHeldSlotPacket
			decodeStrictE2E(t, &pk, pbody)
		case v777.PlayS2CPlayerInfoUpdate:
			var pk v777.PlayS2CPlayerInfoUpdatePacket
			decodeStrictE2E(t, &pk, pbody)
			for _, e := range pk.Entries {
				if e.Name == "E2EOffline" {
					gotSelfInfo = true
				}
			}
		case v777.PlayS2CPlayerPosition:
			var pk v777.PlayS2CPlayerPositionPacket
			decodeStrictE2E(t, &pk, pbody)
			spawnPos = v777.PositionAndRotation{Pos: pk.Change.Pos, Yaw: pk.Change.Yaw, Pitch: pk.Change.Pitch}
			gotSpawnPos = true
			cli.write(&v777.PlayC2SAcceptTeleportationPacket{IDField: pk.TeleportID, PosRot: spawnPos})
		case v777.PlayS2CChunkBatchStart:
			gotChunkStart = true
		case v777.PlayS2CLevelChunkWithLight:
			var pk v777.PlayS2CLevelChunkWithLightPacket
			decodeStrictE2E(t, &pk, pbody)
			if _, err := v777.DecodeChunkSections(pk.ChunkData.Data, 24); err != nil {
				t.Fatalf("DecodeChunkSections(overworld): %v", err)
			}
			loadedChunks[world.ChunkPos{pk.X, pk.Z}] = struct{}{}
			gotChunk = true
			overworldChunkCount++
		case v777.PlayS2CChunkBatchFinished:
			var pk v777.PlayS2CChunkBatchFinishedPacket
			decodeStrictE2E(t, &pk, pbody)
			gotChunkEnd = true
			cli.write(&v777.PlayC2SChunkBatchReceivedPacket{DesiredChunksPerTick: 16})
		case v777.PlayS2CCommands:
			var pk v777.PlayS2CCommandsPacket
			decodeStrictE2E(t, &pk, pbody)
			if len(pk.Entries) > 0 {
				gotCommands = true
			}
		case v777.PlayS2CKeepAlive:
			var pk v777.PlayS2CKeepAlivePacket
			decodeStrictE2E(t, &pk, pbody)
			cli.write(&v777.PlayC2SKeepAlivePacket{KeepAliveID: pk.KeepAliveID})
		}
	}
	if !gotSpawnPos || !gotChunkEnd || !gotCommands || overworldChunkCount == 0 {
		t.Fatalf("missing initial Play packets: spawn=%t chunkStart=%t chunk=%d chunkEnd=%t cmds=%t seen=%v",
			gotSpawnPos, gotChunkStart, overworldChunkCount, gotChunkEnd, gotCommands, seen)
	}

	h := <-joinedHandle

	bx := int32(spawnPos.Pos.X)
	if spawnPos.Pos.X < 0 {
		bx--
	}
	bz := int32(spawnPos.Pos.Z)
	if spawnPos.Pos.Z < 0 {
		bz--
	}
	spawnChunk := world.ChunkPos{bx >> 4, bz >> 4}
	bx += 2
	targetPlace := java.Position{X: bx, Y: -60, Z: bz}
	waitForE2EChunks(t, cli, loadedChunks, spawnChunk, world.ChunkPos{bx >> 4, bz >> 4})

	// Move, chat, command, place block, dig block, switch slot & container click.
	cli.write(&v777.PlayC2SMovePlayerPosPacket{
		X: spawnPos.Pos.X + 0.25, Y: spawnPos.Pos.Y, Z: spawnPos.Pos.Z, Flags: 0,
	})
	cli.write(&v777.PlayC2SChatPacket{Message: "e2e chat hello"})
	cli.write(&v777.PlayC2SChatCommandPacket{Command: "list"})
	cli.write(&v777.PlayC2SUseItemOnPacket{
		Hand: v777.HandMain,
		Hit: v777.BlockHitResult{
			Pos:       java.Position{X: bx, Y: -61, Z: bz},
			Direction: int32(cube.FaceUp),
			CursorX:   0.5, CursorY: 1.0, CursorZ: 0.5,
		},
		Sequence: 1,
	})

	var sawChat, sawCmdReply, sawPlacedUpdate bool
	deadline = time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) && (!sawChat || !sawCmdReply || !sawPlacedUpdate) {
		pid, pbody := cli.read()
		switch pid {
		case v777.PlayS2CSystemChat:
			var pk v777.PlayS2CSystemChatPacket
			decodeStrictE2E(t, &pk, pbody)
			raw := fmt.Sprint(pk.Content)
			if strings.Contains(raw, "e2e chat hello") {
				sawChat = true
			}
			if strings.Contains(raw, "E2EOffline") || strings.Contains(raw, "players online") {
				sawCmdReply = true
			}
		case v777.PlayS2CBlockUpdate:
			var pk v777.PlayS2CBlockUpdatePacket
			decodeStrictE2E(t, &pk, pbody)
			if pk.Pos == targetPlace && pk.BlockState != 0 {
				sawPlacedUpdate = true
			}
		case v777.PlayS2CChunkBatchFinished:
			cli.write(&v777.PlayC2SChunkBatchReceivedPacket{DesiredChunksPerTick: 16})
		case v777.PlayS2CKeepAlive:
			var pk v777.PlayS2CKeepAlivePacket
			decodeStrictE2E(t, &pk, pbody)
			cli.write(&v777.PlayC2SKeepAlivePacket{KeepAliveID: pk.KeepAliveID})
		}
	}
	if !sawChat || !sawCmdReply || !sawPlacedUpdate {
		t.Fatalf("missing gameplay results: chat=%t cmd=%t blockUpdate=%t", sawChat, sawCmdReply, sawPlacedUpdate)
	}

	// Break placed Stone block in Creative mode.
	cli.write(&v777.PlayC2SPlayerActionPacket{
		Action:    v777.ActionStartDestroyBlock,
		Pos:       targetPlace,
		Direction: uint8(cube.FaceUp),
		Sequence:  2,
	})
	cli.write(&v777.PlayC2SPlayerActionPacket{
		Action:    v777.ActionStopDestroyBlock,
		Pos:       targetPlace,
		Direction: uint8(cube.FaceUp),
		Sequence:  3,
	})
	var sawAirUpdate bool
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !sawAirUpdate {
		pid, pbody := cli.read()
		switch pid {
		case v777.PlayS2CBlockUpdate:
			var pk v777.PlayS2CBlockUpdatePacket
			decodeStrictE2E(t, &pk, pbody)
			if pk.Pos == targetPlace && pk.BlockState == 0 {
				sawAirUpdate = true
			}
		case v777.PlayS2CChunkBatchFinished:
			cli.write(&v777.PlayC2SChunkBatchReceivedPacket{DesiredChunksPerTick: 16})
		case v777.PlayS2CKeepAlive:
			var pk v777.PlayS2CKeepAlivePacket
			decodeStrictE2E(t, &pk, pbody)
			cli.write(&v777.PlayC2SKeepAlivePacket{KeepAliveID: pk.KeepAliveID})
		}
	}
	if !sawAirUpdate {
		t.Fatal("expected BlockUpdate to air after breaking block")
	}

	// Switch carried slot and move Stone from hotbar slot 0 (container 36) to hotbar slot 1 (container 37).
	cli.write(&v777.PlayC2SSetCarriedItemPacket{Slot: 1})
	cli.write(&v777.PlayC2SContainerClickPacket{
		ContainerID: 0, SlotNum: 36, ButtonNum: 0, ContainerIn: v777.ContainerInputPickup,
	})
	cli.write(&v777.PlayC2SContainerClickPacket{
		ContainerID: 0, SlotNum: 37, ButtonNum: 0, ContainerIn: v777.ContainerInputPickup,
	})

	// Poll server-side inventory state via player.Do until SetCarriedItem + ContainerClick complete.
	var heldOK bool
	for range 40 {
		if err := player.Do(h, func(_ *world.Tx, pl *player.Player) {
			main, _ := pl.HeldItems()
			if !main.Empty() {
				heldOK = true
			}
		}).Wait(context.Background()); err != nil {
			t.Fatal(err)
		}
		if heldOK {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !heldOK {
		t.Fatal("expected hotbar slot 1 to hold Stone after SetCarriedItem + ContainerClick")
	}

	// Transfer player to Nether and verify PlayS2CRespawnPacket + padded 16-section Nether chunk!
	if err := player.Do(h, func(tx *world.Tx, pl *player.Player) {
		pl.TeleportToWorld(tx, srv.Nether(), mgl64.Vec3{0.5, 4, 0.5})
	}).Wait(context.Background()); err != nil {
		t.Fatal(err)
	}

	var sawNetherRespawn, sawNetherChunk, sawNetherInv, sawNetherHeld bool
	inNether := false
	deadline = time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) && (!sawNetherRespawn || !sawNetherChunk || !sawNetherInv || !sawNetherHeld) {
		pid, pbody := cli.read()
		switch pid {
		case v777.PlayS2CRespawn:
			var pk v777.PlayS2CRespawnPacket
			decodeStrictE2E(t, &pk, pbody)
			if pk.CommonPlayerSpawnInfo.Dimension == "minecraft:the_nether" {
				if pk.CommonPlayerSpawnInfo.SeaLevel != 32 {
					t.Fatalf("Nether Respawn SeaLevel = %d, want 32", pk.CommonPlayerSpawnInfo.SeaLevel)
				}
				sawNetherRespawn = true
				inNether = true
			}
		case v777.PlayS2CContainerSetContent:
			if !inNether {
				continue
			}
			var pk v777.PlayS2CContainerSetContentPacket
			decodeStrictE2E(t, &pk, pbody)
			// Hotbar slot 1 maps to player container slot 37 (36 + 1) and must still hold Stone.
			if pk.ContainerID == 0 && len(pk.Items) == 46 && pk.Items[37].Count > 0 {
				sawNetherInv = true
			}
		case v777.PlayS2CSetHeldSlot:
			if !inNether {
				continue
			}
			var pk v777.PlayS2CSetHeldSlotPacket
			decodeStrictE2E(t, &pk, pbody)
			if pk.Slot == 1 {
				sawNetherHeld = true
			}
		case v777.PlayS2CPlayerPosition:
			var pk v777.PlayS2CPlayerPositionPacket
			decodeStrictE2E(t, &pk, pbody)
			posRot := v777.PositionAndRotation{Pos: pk.Change.Pos, Yaw: pk.Change.Yaw, Pitch: pk.Change.Pitch}
			cli.write(&v777.PlayC2SAcceptTeleportationPacket{IDField: pk.TeleportID, PosRot: posRot})
		case v777.PlayS2CLevelChunkWithLight:
			if !inNether {
				continue
			}
			var pk v777.PlayS2CLevelChunkWithLightPacket
			decodeStrictE2E(t, &pk, pbody)
			secs, err := v777.DecodeChunkSections(pk.ChunkData.Data, 16)
			if err != nil {
				t.Fatalf("DecodeChunkSections(nether 16-section padded): %v", err)
			}
			if len(secs) != 16 {
				t.Fatalf("Nether chunk sections = %d, want 16", len(secs))
			}
			sawNetherChunk = true
		case v777.PlayS2CChunkBatchFinished:
			cli.write(&v777.PlayC2SChunkBatchReceivedPacket{DesiredChunksPerTick: 16})
		case v777.PlayS2CKeepAlive:
			var pk v777.PlayS2CKeepAlivePacket
			decodeStrictE2E(t, &pk, pbody)
			cli.write(&v777.PlayC2SKeepAlivePacket{KeepAliveID: pk.KeepAliveID})
		}
	}
	if !sawNetherRespawn || !sawNetherChunk || !sawNetherInv || !sawNetherHeld {
		t.Fatalf("missing Nether transfer verification: respawn=%t chunk=%t inv=%t held=%t", sawNetherRespawn, sawNetherChunk, sawNetherInv, sawNetherHeld)
	}

	ev.mu.Lock()
	moved := ev.moved
	placedLen := len(ev.placed)
	brokenLen := len(ev.broken)
	ev.mu.Unlock()
	if !moved || placedLen == 0 || brokenLen == 0 {
		t.Fatalf("handler missed actions: moved=%t placed=%d broken=%d", moved, placedLen, brokenLen)
	}

	// Clean disconnect and verify player teardown.
	_ = cli.nc.Close()
	select {
	case <-ev.quit:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for player quit teardown")
	}
	teardownDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(teardownDeadline) {
		if _, online := srv.PlayerByName("E2EOffline"); !online {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, online := srv.PlayerByName("E2EOffline"); online {
		t.Fatal("expected E2EOffline to be absent after disconnect")
	}
	if err := srv.Close(); err != nil {
		t.Fatalf("srv.Close: %v", err)
	}
	<-acceptDone
}

func performClientEncryption(t *testing.T, cli *e2eJavaClient, hello *v777.LoginHelloS2CPacket) string {
	t.Helper()
	pubAny, err := x509.ParsePKIXPublicKey(hello.PublicKey)
	if err != nil {
		t.Fatalf("ParsePKIXPublicKey: %v", err)
	}
	pub, ok := pubAny.(*rsa.PublicKey)
	if !ok || pub.N.BitLen() != 1024 {
		t.Fatalf("unexpected server RSA key: ok=%t bits=%d", ok, pub.N.BitLen())
	}

	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	//nolint:staticcheck // Java Edition protocol mandates RSA PKCS#1 v1.5 for login encryption.
	encSecret, err := rsa.EncryptPKCS1v15(rand.Reader, pub, secret)
	if err != nil {
		t.Fatal(err)
	}
	//nolint:staticcheck // Java Edition protocol mandates RSA PKCS#1 v1.5 for login encryption.
	encChallenge, err := rsa.EncryptPKCS1v15(rand.Reader, pub, hello.Challenge)
	if err != nil {
		t.Fatal(err)
	}
	serverHash := java.ServerHash(hello.ServerID, secret, hello.PublicKey)

	cli.write(&v777.LoginKeyPacket{KeyBytes: encSecret, EncryptedChallenge: encChallenge})
	if err := cli.conn.EnableEncryption(secret); err != nil {
		t.Fatalf("EnableEncryption: %v", err)
	}
	return serverHash
}

func TestE2EOnlineAuthEncryptionAndWhitelist(t *testing.T) {
	conf, ts, calls, callsMu := newE2EFlatConfig(t, t.TempDir(), true)
	var addr string
	conf.Listeners = []func(server.Config, server.Host) (server.Listener, error){
		func(c server.Config, host server.Host) (server.Listener, error) {
			l, err := session.Listen("127.0.0.1:0", session.ListenConfig{
				Log:                  c.Log,
				AuthEnabled:          true,
				CompressionThreshold: 256,
				MaxPlayers:           c.MaxPlayers,
				MaxChunkRadius:       c.MaxChunkRadius,
				Allower:              c.Allower,
				Blocks:               c.Blocks,
				SessionServerURL:     ts.URL,
			})
			if err != nil {
				return nil, err
			}
			addr = l.Addr().String()
			return l, nil
		},
	}

	srv := conf.New()
	heroUUID := uuid.MustParse("069a79f4-44e9-4726-a5be-fca90e38aaf5")
	if added, err := srv.WhitelistAdd("java:" + heroUUID.String()); !added || err != nil {
		t.Fatalf("WhitelistAdd: %t, %v", added, err)
	}
	if added, err := srv.Op("java:" + heroUUID.String()); !added || err != nil {
		t.Fatalf("Op: %t, %v", added, err)
	}
	builtin.Register(srv)
	t.Cleanup(func() {
		cmd.SetPermissions(nil)
		cmd.SetOperatorChecker(nil)
	})
	srv.Listen()
	t.Cleanup(func() { _ = srv.Close() })

	joined := make(chan string, 1)
	go func() {
		for p := range srv.Accept() {
			joined <- p.Name()
		}
	}()

	// 1. Authenticated user NOT on whitelist is rejected cleanly after hasJoined.
	unlisted := dialJavaTCP(t, addr)
	unlisted.write(&v777.HandshakeIntentionPacket{
		ProtocolVersion: v777.ProtocolVersion, HostName: "127.0.0.1", Port: 25565, Intention: v777.IntentionLogin,
	})
	unlisted.write(&v777.LoginHelloC2SPacket{Name: "NotListed", ProfileID: uuid.New()})
	id, body := unlisted.read()
	if id != v777.LoginS2CHello {
		t.Fatalf("expected LoginHello for NotListed, got %#x", id)
	}
	var helloUnlisted v777.LoginHelloS2CPacket
	decodeStrictE2E(t, &helloUnlisted, body)
	wantHash1 := performClientEncryption(t, unlisted, &helloUnlisted)

	id, body = unlisted.read()
	if id != v777.LoginS2CDisconnect {
		t.Fatalf("expected LoginDisconnect for unwhitelisted user, got %#x", id)
	}
	var disc v777.LoginDisconnectPacket
	decodeStrictE2E(t, &disc, body)
	lower := strings.ToLower(disc.ReasonJSON)
	if !strings.Contains(lower, "white-list") && !strings.Contains(lower, "whitelist") {
		t.Fatalf("unexpected unwhitelisted reason JSON: %q", disc.ReasonJSON)
	}
	_ = unlisted.nc.Close()

	// 2. Whitelisted & opped user completes RSA-1024, CFB8, compression=256, and signed skin textures.
	hero := dialJavaTCP(t, addr)
	hero.write(&v777.HandshakeIntentionPacket{
		ProtocolVersion: v777.ProtocolVersion, HostName: "127.0.0.1", Port: 25565, Intention: v777.IntentionLogin,
	})
	hero.write(&v777.LoginHelloC2SPacket{Name: "AuthedHero", ProfileID: uuid.New()})

	id, body = hero.read()
	if id != v777.LoginS2CHello {
		t.Fatalf("expected LoginHello, got %#x", id)
	}
	var hello v777.LoginHelloS2CPacket
	decodeStrictE2E(t, &hello, body)
	wantHash2 := performClientEncryption(t, hero, &hello)

	id, body = hero.read()
	if id != v777.LoginS2CCompression {
		t.Fatalf("expected LoginCompression, got %#x", id)
	}
	var comp v777.LoginCompressionPacket
	decodeStrictE2E(t, &comp, body)
	if comp.Threshold != 256 {
		t.Fatalf("compression threshold = %d, want 256", comp.Threshold)
	}
	hero.conn.SetCompression(int(comp.Threshold))

	id, body = hero.read()
	if id != v777.LoginS2CFinished {
		t.Fatalf("expected LoginFinished, got %#x", id)
	}
	var fin v777.LoginFinishedPacket
	decodeStrictE2E(t, &fin, body)
	if fin.Profile.ID != heroUUID || fin.Profile.Name != "AuthedHero" {
		t.Fatalf("LoginFinished profile = %+v, want %s", fin.Profile, heroUUID)
	}
	if len(fin.Profile.Properties) == 0 || fin.Profile.Properties[0].Name != "textures" || !fin.Profile.Properties[0].Signature.Set {
		t.Fatalf("LoginFinished missing signed textures property: %+v", fin.Profile.Properties)
	}

	hero.write(&v777.LoginAcknowledgedPacket{})
	hero.completeConfiguration()

	callsMu.Lock()
	recorded := slices.Clone(*calls)
	callsMu.Unlock()
	if len(recorded) != 2 || recorded[0].User != "NotListed" || recorded[0].ServerID != wantHash1 ||
		recorded[1].User != "AuthedHero" || recorded[1].ServerID != wantHash2 {
		t.Fatalf("hasJoined calls mismatch: got=%+v want=(NotListed:%s, AuthedHero:%s)", recorded, wantHash1, wantHash2)
	}

	var gotSignedSkin, gotOpPerm bool
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) && (!gotSignedSkin || !gotOpPerm) {
		pid, pbody := hero.read()
		switch pid {
		case v777.PlayS2CPlayerInfoUpdate:
			var pk v777.PlayS2CPlayerInfoUpdatePacket
			decodeStrictE2E(t, &pk, pbody)
			for _, e := range pk.Entries {
				if e.ProfileID == heroUUID {
					for _, prop := range e.Properties {
						if prop.Name == "textures" && prop.Signature.Set && prop.Signature.Val == "e2eSig_AuthedHero" {
							gotSignedSkin = true
						}
					}
				}
			}
		case v777.PlayS2CEntityEvent:
			var pk v777.PlayS2CEntityEventPacket
			decodeStrictE2E(t, &pk, pbody)
			if pk.EventID == 28 {
				gotOpPerm = true
			}
		case v777.PlayS2CPlayerPosition:
			var pk v777.PlayS2CPlayerPositionPacket
			decodeStrictE2E(t, &pk, pbody)
			hero.write(&v777.PlayC2SAcceptTeleportationPacket{
				IDField: pk.TeleportID,
				PosRot:  v777.PositionAndRotation{Pos: pk.Change.Pos, Yaw: pk.Change.Yaw, Pitch: pk.Change.Pitch},
			})
		case v777.PlayS2CKeepAlive:
			var pk v777.PlayS2CKeepAlivePacket
			decodeStrictE2E(t, &pk, pbody)
			hero.write(&v777.PlayC2SKeepAlivePacket{KeepAliveID: pk.KeepAliveID})
		case v777.PlayS2CChunkBatchFinished:
			hero.write(&v777.PlayC2SChunkBatchReceivedPacket{DesiredChunksPerTick: 16})
		}
	}
	if !gotSignedSkin || !gotOpPerm {
		t.Fatalf("missing online-mode play assertions: signedSkin=%t opEvent28=%t", gotSignedSkin, gotOpPerm)
	}

	if gotName := <-joined; gotName != "AuthedHero" {
		t.Fatalf("Accept yielded %q, want AuthedHero", gotName)
	}

	// Verify >256-byte zlib compressed chat echo works cleanly over encrypted stream.
	longMsg := strings.Repeat("Z", 220)
	hero.write(&v777.PlayC2SChatPacket{Message: longMsg})
	var sawLongEcho bool
	deadline = time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) && !sawLongEcho {
		pid, pbody := hero.read()
		if pid == v777.PlayS2CSystemChat {
			var pk v777.PlayS2CSystemChatPacket
			decodeStrictE2E(t, &pk, pbody)
			if strings.Contains(fmt.Sprint(pk.Content), longMsg) {
				sawLongEcho = true
			}
		}
	}
	if !sawLongEcho {
		t.Fatal("did not receive compressed+encrypted long chat echo")
	}
}

func TestE2EProtocolMismatchRejection(t *testing.T) {
	conf, _, _, _ := newE2EFlatConfig(t, t.TempDir(), false)
	var addr string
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
			addr = l.(interface{ Addr() net.Addr }).Addr().String()
			return l, nil
		},
	}

	srv := conf.New()
	srv.Listen()
	t.Cleanup(func() { _ = srv.Close() })

	cli := dialJavaTCP(t, addr)
	cli.write(&v777.HandshakeIntentionPacket{
		ProtocolVersion: 774,
		HostName:        "127.0.0.1",
		Port:            25565,
		Intention:       v777.IntentionLogin,
	})
	cli.write(&v777.LoginHelloC2SPacket{Name: "OldClient", ProfileID: uuid.New()})

	id, body := cli.read()
	if id != v777.LoginS2CDisconnect {
		t.Fatalf("expected LoginDisconnect (%#x), got %#x", v777.LoginS2CDisconnect, id)
	}
	var disc v777.LoginDisconnectPacket
	decodeStrictE2E(t, &disc, body)
	if !strings.Contains(disc.ReasonJSON, "26.4.1") {
		t.Fatalf("LoginDisconnect ReasonJSON = %q, want mention of 26.4.1", disc.ReasonJSON)
	}
	if _, _, err := cli.conn.ReadPacket(); err == nil {
		t.Fatal("expected closed connection after LoginDisconnect")
	}
}
