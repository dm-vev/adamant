package session_test

import (
	"encoding/json"
	"image/color"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/codec"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	javaadapter "github.com/dm-vev/adamant/protocol/java"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/go-gl/mathgl/mgl64"
)

type flatMVGenerator struct{}

func (flatMVGenerator) GenerateChunk(_ world.ChunkPos, c *chunk.Chunk, _ world.GenerationContext) world.GenerationResult {
	dirt := world.BlockRuntimeID(block.Dirt{})
	grass := world.BlockRuntimeID(block.Grass{})
	for x := uint8(0); x < 16; x++ {
		for z := uint8(0); z < 16; z++ {
			for y := int16(60); y <= 63; y++ {
				c.SetBlock(x, y, z, 0, dirt)
			}
			c.SetBlock(x, 64, z, 0, grass)
		}
	}
	return world.GenerationResult{}
}

func (flatMVGenerator) DefaultSpawn(world.Dimension) cube.Pos {
	return cube.Pos{8, 65, 8}
}

func startMVTestServer(t *testing.T, customize func(*javaadapter.UserConfig)) (*server.Server, string) {
	t.Helper()
	uc := server.DefaultConfig()
	uc.World.SaveData = false
	uc.Players.SaveData = false
	conf, err := uc.Config(slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("server.UserConfig.Config: %v", err)
	}
	conf.Generator = func(world.Dimension, int64) world.Generator { return flatMVGenerator{} }

	juc := javaadapter.DefaultConfig()
	juc.Java.Address = "127.0.0.1:0"
	juc.Java.AuthEnabled = false
	if customize != nil {
		customize(&juc)
	}
	jCfg, err := juc.Config()
	if err != nil {
		t.Fatalf("javaadapter.UserConfig.Config: %v", err)
	}

	var addrMu sync.Mutex
	var listenAddr string
	conf.Listeners = []func(server.Config, server.Host) (server.Listener, error){
		func(sc server.Config, h server.Host) (server.Listener, error) {
			l, err := jCfg.Listener(sc, h)
			if err != nil {
				return nil, err
			}
			if addrProvider, ok := l.(interface{ Addr() net.Addr }); ok {
				addrMu.Lock()
				listenAddr = addrProvider.Addr().String()
				addrMu.Unlock()
			}
			return l, nil
		},
	}

	srv := conf.New()
	srv.Listen()
	t.Cleanup(func() { _ = srv.Close() })
	go func() {
		for range srv.Accept() {
		}
	}()

	addrMu.Lock()
	addr := listenAddr
	addrMu.Unlock()
	if addr == "" {
		t.Fatal("java listener did not record bound address")
	}
	return srv, addr
}

type statusJSON struct {
	Version struct {
		Name     string `json:"name"`
		Protocol int32  `json:"protocol"`
	} `json:"version"`
}

func queryStatus(t *testing.T, addr string, proto int32) statusJSON {
	t.Helper()
	raw, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
	jc := java.NewConn(raw)

	if err := v777.WritePacket(jc, &v777.HandshakeIntentionPacket{
		ProtocolVersion: proto,
		HostName:        "127.0.0.1",
		Port:            25565,
		Intention:       v777.IntentionStatus,
	}); err != nil {
		t.Fatalf("write handshake(%d): %v", proto, err)
	}
	if err := v777.WritePacket(jc, &v777.StatusRequestPacket{}); err != nil {
		t.Fatalf("write status request(%d): %v", proto, err)
	}

	id, body, err := jc.ReadPacket()
	if err != nil {
		t.Fatalf("read status response(%d): %v", proto, err)
	}
	if id != v777.StatusS2CResponse {
		t.Fatalf("status packet id=%#x, want %#x", id, v777.StatusS2CResponse)
	}
	var resp v777.StatusResponsePacket
	r := java.NewReader(body)
	resp.Decode(r)
	if r.Err() != nil {
		t.Fatalf("decode status response(%d): %v", proto, r.Err())
	}

	var parsed statusJSON
	if err := json.Unmarshal([]byte(resp.JSON), &parsed); err != nil {
		t.Fatalf("unmarshal status JSON %q: %v", resp.JSON, err)
	}
	return parsed
}

func TestMultiVersionStatusPing(t *testing.T) {
	_, addr := startMVTestServer(t, nil)

	for _, proto := range []int32{775, 776, 777, 778, 779} {
		st := queryStatus(t, addr, proto)
		if st.Version.Protocol != proto {
			t.Fatalf("status(%d) protocol = %d, want echoed %d (name=%q)", proto, st.Version.Protocol, proto, st.Version.Name)
		}
		if st.Version.Name != "26.1–26.4.1" {
			t.Fatalf("status(%d) name = %q, want %q", proto, st.Version.Name, "26.1–26.4.1")
		}
	}

	st774 := queryStatus(t, addr, 774)
	if st774.Version.Protocol != 779 {
		t.Fatalf("status(774) protocol = %d, want 779", st774.Version.Protocol)
	}
	if st774.Version.Name != "26.1–26.4.1" {
		t.Fatalf("status(774) name = %q, want %q", st774.Version.Name, "26.1–26.4.1")
	}
}

func TestJavaProtocolsAndPrimaryRestriction(t *testing.T) {
	bad := javaadapter.DefaultConfig()
	bad.Java.Protocols = []string{"26.2", "26.3"}
	bad.Java.PrimaryProtocol = "26.1"
	if _, err := bad.Config(); err == nil || !strings.Contains(err.Error(), "PrimaryProtocol") {
		t.Fatalf("expected PrimaryProtocol error when setting 26.1 with [26.2, 26.3], got %v", err)
	}

	// PrimaryProtocol = "26.2" is permitted when 26.2 is in Protocols and advertises 776 on unknown ping.
	_, addr262 := startMVTestServer(t, func(juc *javaadapter.UserConfig) {
		juc.Java.Protocols = []string{"26.2", "26.3"}
		juc.Java.PrimaryProtocol = "26.2"
	})
	stPrimary262 := queryStatus(t, addr262, 774)
	if stPrimary262.Version.Protocol != 776 || stPrimary262.Version.Name != "26.2–26.3" {
		t.Fatalf("primary 26.2 status(774) = (%d, %q), want (776, %q)", stPrimary262.Version.Protocol, stPrimary262.Version.Name, "26.2–26.3")
	}

	_, addr := startMVTestServer(t, func(juc *javaadapter.UserConfig) {
		juc.Java.Protocols = []string{"26.2", "26.3"}
		juc.Java.PrimaryProtocol = "latest"
	})

	st775 := queryStatus(t, addr, 775)
	if st775.Version.Protocol != 777 || st775.Version.Name != "26.2–26.3" {
		t.Fatalf("restricted status(775) = (%d, %q), want (777, %q)", st775.Version.Protocol, st775.Version.Name, "26.2–26.3")
	}

	// Attempt Login with 775: must receive clean LoginS2CDisconnect.
	raw, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial 775 login: %v", err)
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
	jc := java.NewConn(raw)
	if err := v777.WritePacket(jc, &v777.HandshakeIntentionPacket{
		ProtocolVersion: 775,
		HostName:        "127.0.0.1",
		Port:            25565,
		Intention:       v777.IntentionLogin,
	}); err != nil {
		t.Fatalf("write handshake: %v", err)
	}
	if err := v777.WritePacket(jc, &v777.LoginHelloC2SPacket{
		Name:      "Blocked775",
		ProfileID: [16]byte{1, 2, 3},
	}); err != nil {
		t.Fatalf("write login hello: %v", err)
	}
	id, body, err := jc.ReadPacket()
	if err != nil {
		t.Fatalf("expected LoginS2CDisconnect for 775, got err=%v", err)
	}
	if id != v777.LoginS2CDisconnect {
		t.Fatalf("775 login response id=%#x, want LoginS2CDisconnect (%#x)", id, v777.LoginS2CDisconnect)
	}
	var disc v777.LoginDisconnectPacket
	r := java.NewReader(body)
	disc.Decode(r)
	if r.Err() != nil || !strings.Contains(disc.ReasonJSON, "26.2") {
		t.Fatalf("unexpected disconnect reason (%v): %s", r.Err(), disc.ReasonJSON)
	}

	// Verify 776 and 777 succeed when [26.2, 26.3] is enabled.
	for _, tc := range []struct {
		proto int32
		name  string
	}{{776, "Allow776"}, {777, "Allow777"}} {
		cl := dialMVClient(t, addr, tc.name, tc.proto)
		cl.close()
	}
}

type rawMVWirePkt struct {
	v777ID int32
	wireID int32
	body   []byte
}

type mvJavaClient struct {
	t      *testing.T
	proto  int32
	codec  *codec.Codec
	table  *javadata.Table
	conn   *java.Conn
	raw    net.Conn
	name   string
	selfID int32

	writeMu sync.Mutex
	s2cRev  map[int32]int32
	inbox   chan rawMVWirePkt
	stop    chan struct{}
	done    chan struct{}
	readErr atomic.Pointer[error]
}

func reverseS2CMap(c *codec.Codec) map[int32]int32 {
	m := make(map[int32]int32)
	for v777ID := int32(0); v777ID <= 0x8F; v777ID++ {
		if wireID, ok := c.WireID(codec.StatePlay, v777ID); ok {
			m[wireID] = v777ID
		}
	}
	return m
}

func writeC2SPacket(conn *java.Conn, proto int32, v777ID int32, pk v777.Packet) error {
	wireID := v777ID
	if proto < 777 && v777ID >= v777.PlayC2SPunch && v777ID <= 0x3E {
		wireID = v777ID - 1
	}
	w := java.NewWriter()
	pk.Encode(w)
	if w.Err() != nil {
		return w.Err()
	}
	return conn.WritePacket(wireID, w.B)
}

func dialMVClient(t *testing.T, addr, name string, proto int32) *mvJavaClient {
	t.Helper()
	p, ok := versions.ByNumber(proto)
	if !ok {
		t.Fatalf("unknown protocol %d", proto)
	}
	raw, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial %s for %s: %v", addr, name, err)
	}
	_ = raw.SetDeadline(time.Now().Add(30 * time.Second))
	jc := java.NewConn(raw)

	var uuid [16]byte
	copy(uuid[:], []byte(name))
	if err := v777.WritePacket(jc, &v777.HandshakeIntentionPacket{
		ProtocolVersion: proto,
		HostName:        "127.0.0.1",
		Port:            25565,
		Intention:       v777.IntentionLogin,
	}); err != nil {
		t.Fatalf("handshake(%s): %v", name, err)
	}
	if err := v777.WritePacket(jc, &v777.LoginHelloC2SPacket{Name: name, ProfileID: uuid}); err != nil {
		t.Fatalf("login hello(%s): %v", name, err)
	}

	// Drive Login -> Config.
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
			if r.Err() != nil {
				t.Fatalf("decode compression: %v", r.Err())
			}
			jc.SetCompression(int(comp.Threshold))
		case v777.LoginS2CFinished:
			if err := v777.WritePacket(jc, &v777.LoginAcknowledgedPacket{}); err != nil {
				t.Fatalf("login ack(%s): %v", name, err)
			}
			goto configLoop
		case v777.LoginS2CDisconnect:
			t.Fatalf("unexpected login disconnect(%s): %s", name, string(body))
		}
	}

configLoop:
	idKnownPacks, _ := p.Wire.WireID(codec.StateConfig, v777.ConfigS2CSelectKnownPacks)
	idFinishCfg, _ := p.Wire.WireID(codec.StateConfig, v777.ConfigS2CFinishConfiguration)
	for {
		id, body, err := jc.ReadPacket()
		if err != nil {
			t.Fatalf("config read(%s): %v", name, err)
		}
		switch id {
		case idKnownPacks:
			var pk v777.ConfigSelectKnownPacksS2CPacket
			r := java.NewReader(body)
			pk.Decode(r)
			resp := &v777.ConfigSelectKnownPacksC2SPacket{
				Packs: []v777.KnownPack{{Namespace: "minecraft", ID: "core", Version: p.Version}},
			}
			if err := v777.WritePacket(jc, resp); err != nil {
				t.Fatalf("write known packs(%s): %v", name, err)
			}
		case idFinishCfg:
			if err := v777.WritePacket(jc, &v777.ConfigFinishAckPacket{}); err != nil {
				t.Fatalf("write finish cfg(%s): %v", name, err)
			}
			goto playStart
		}
	}

playStart:
	_ = raw.SetDeadline(time.Time{})
	cl := &mvJavaClient{
		t:      t,
		proto:  proto,
		codec:  p.Wire,
		table:  p.Table(),
		conn:   jc,
		raw:    raw,
		name:   name,
		s2cRev: reverseS2CMap(p.Wire),
		inbox:  make(chan rawMVWirePkt, 4096),
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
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

func (c *mvJavaClient) writePacket(v777ID int32, pk v777.Packet) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return writeC2SPacket(c.conn, c.proto, v777ID, pk)
}

func (c *mvJavaClient) writeRaw(id int32, b []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.conn.WritePacket(id, b)
}

func (c *mvJavaClient) close() {
	close(c.stop)
	_ = c.raw.Close()
	<-c.done
}

func (c *mvJavaClient) err() error {
	if p := c.readErr.Load(); p != nil {
		return *p
	}
	return nil
}

func (c *mvJavaClient) readLoop() {
	defer close(c.done)
	for {
		_ = c.raw.SetReadDeadline(time.Now().Add(15 * time.Second))
		wireID, body, err := c.conn.ReadPacket()
		if err != nil {
			c.readErr.CompareAndSwap(nil, &err)
			if err != io.EOF {
				return
			}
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
			_ = c.writePacket(v777.PlayC2SKeepAlive, &v777.PlayC2SKeepAlivePacket{KeepAliveID: pk.KeepAliveID})
			continue
		case v777.PlayS2CChunkBatchFinished:
			_ = c.writePacket(v777.PlayC2SChunkBatchReceived, &v777.PlayC2SChunkBatchReceivedPacket{DesiredChunksPerTick: 20})
		}
		select {
		case c.inbox <- rawMVWirePkt{v777ID: v777ID, wireID: wireID, body: body}:
		case <-c.stop:
			return
		}
	}
}

func (c *mvJavaClient) waitSpawn() {
	c.t.Helper()
	gotLogin := false
	gotPos := false
	deadline := time.After(8 * time.Second)
	for !gotLogin || !gotPos {
		select {
		case pkt := <-c.inbox:
			switch pkt.v777ID {
			case v777.PlayS2CLogin:
				pk := decodePlayLogin(c.t, c.proto, pkt.body)
				c.selfID = pk.PlayerID
				gotLogin = true
			case v777.PlayS2CPlayerPosition:
				var pk v777.PlayS2CPlayerPositionPacket
				r := java.NewReader(pkt.body)
				pk.Decode(r)
				if r.Err() != nil {
					c.t.Fatalf("decode PlayS2CPlayerPosition(%s): %v", c.name, r.Err())
				}
				c.sendAcceptTeleport(pk.TeleportID, pk.Change.Pos, pk.Change.Yaw, pk.Change.Pitch)
				_ = c.writePacket(v777.PlayC2SPlayerLoaded, &v777.PlayC2SPlayerLoadedPacket{})
				gotPos = true
			}
		case <-deadline:
			c.t.Fatalf("%s timed out waiting for PlayLogin=%v PlayerPos=%v", c.name, gotLogin, gotPos)
		}
	}
}

func decodePlayLogin(t *testing.T, proto int32, body []byte) v777.PlayS2CLoginPacket {
	t.Helper()
	r := java.NewReader(body)
	var pk v777.PlayS2CLoginPacket
	if proto >= 777 {
		pk.Decode(r)
		if r.Err() != nil || r.Len() != 0 {
			t.Fatalf("decode v%d PlayS2CLogin err=%v rem=%d", proto, r.Err(), r.Len())
		}
		return pk
	}
	pk.PlayerID = r.Int32()
	pk.Hardcore = r.Bool()
	pk.Levels = java.ReadSlice(r, 256, (*java.Reader).String)
	pk.MaxPlayers = r.VarInt()
	pk.ChunkRadius = r.VarInt()
	pk.SimulationDistance = r.VarInt()
	pk.ReducedDebugInfo = r.Bool()
	pk.ShowDeathScreen = r.Bool()
	pk.DoLimitedCrafting = r.Bool()

	pk.CommonPlayerSpawnInfo.DimensionTypeID = r.VarInt()
	pk.CommonPlayerSpawnInfo.Dimension = r.String()
	pk.CommonPlayerSpawnInfo.HashedSeed = r.Int64()
	pk.CommonPlayerSpawnInfo.GameType = int32(r.Int8())
	if prev := r.Int8(); prev >= 0 {
		pk.CommonPlayerSpawnInfo.PreviousGameType = java.Some(int32(prev))
	}
	pk.CommonPlayerSpawnInfo.IsDebug = r.Bool()
	pk.CommonPlayerSpawnInfo.IsFlat = r.Bool()
	pk.CommonPlayerSpawnInfo.LastDeathLocation = java.ReadOptional(r, func(r *java.Reader) v777.GlobalPos {
		return v777.GlobalPos{Dimension: r.String(), Pos: r.Position()}
	})
	pk.CommonPlayerSpawnInfo.PortalCooldown = r.VarInt()
	pk.CommonPlayerSpawnInfo.SeaLevel = r.VarInt()
	if proto >= 776 {
		pk.OnlineMode = r.Bool()
	}
	pk.EnforcesSecureChat = r.Bool()
	if r.Err() != nil || r.Len() != 0 {
		t.Fatalf("decode v%d PlayS2CLogin err=%v rem=%d", proto, r.Err(), r.Len())
	}
	return pk
}

func (c *mvJavaClient) sendAcceptTeleport(tpID int32, pos v777.Vec3, yaw, pitch float32) {
	w := java.NewWriter()
	if c.proto >= 777 {
		(&v777.PlayC2SAcceptTeleportationPacket{
			IDField: tpID,
			PosRot:  v777.PositionAndRotation{Pos: pos, Yaw: yaw, Pitch: pitch},
		}).Encode(w)
	} else {
		w.VarInt(tpID)
	}
	_ = c.writeRaw(v777.PlayC2SAcceptTeleportation, w.B)
}

func (c *mvJavaClient) waitChunkBlockStates(chunkX, chunkZ int32) []v777.LevelChunkSection {
	c.t.Helper()
	deadline := time.After(8 * time.Second)
	for {
		select {
		case pkt := <-c.inbox:
			if pkt.v777ID != v777.PlayS2CLevelChunkWithLight {
				continue
			}
			var ck v777.PlayS2CLevelChunkWithLightPacket
			r := java.NewReader(pkt.body)
			ck.DecodeWith(r, c.proto >= 777)
			if r.Err() != nil || r.Len() != 0 {
				c.t.Fatalf("decode PlayS2CLevelChunkWithLight(%s): err=%v rem=%d", c.name, r.Err(), r.Len())
			}
			if ck.X == chunkX && ck.Z == chunkZ {
				secs, err := v777.DecodeChunkSectionsWith(ck.ChunkData.Data, 24, c.proto >= 778)
				if err != nil {
					c.t.Fatalf("DecodeChunkSections(%s): %v", c.name, err)
				}
				return secs
			}
		case <-deadline:
			c.t.Fatalf("%s timed out waiting for chunk (%d,%d)", c.name, chunkX, chunkZ)
		}
	}
}

func sectionBlockStateAt(t *testing.T, secs []v777.LevelChunkSection, worldX, worldY, worldZ int) int32 {
	t.Helper()
	secIdx := (worldY - (-64)) >> 4
	if secIdx < 0 || secIdx >= len(secs) {
		t.Fatalf("worldY=%d out of chunk section range (sec=%d len=%d)", worldY, secIdx, len(secs))
	}
	bs := secs[secIdx].States
	if bs.BitsPerEntry == 0 {
		return bs.Value
	}
	lx := worldX & 15
	ly := worldY & 15
	lz := worldZ & 15
	idx := (ly << 8) | (lz << 4) | lx
	vals := v777.UnpackPalettedIndices(bs.Data, int(bs.BitsPerEntry), 4096)
	palIdx := vals[idx]
	if len(bs.Palette) > 0 {
		return bs.Palette[palIdx]
	}
	return palIdx
}

func assertWireBlockState(t *testing.T, tbl *javadata.Table, stateID int32, wantName string, wantProps map[string]string) {
	t.Helper()
	gotName, gotProps, ok := tbl.BlockStateByID(stateID)
	if !ok {
		t.Fatalf("v%d BlockStateByID(%d) not found", tbl.Protocol(), stateID)
	}
	if gotName != wantName {
		t.Fatalf("v%d state %d = %q (%v), want %q", tbl.Protocol(), stateID, gotName, gotProps, wantName)
	}
	for k, v := range wantProps {
		if gotProps[k] != v {
			t.Fatalf("v%d %s prop %s=%q, want %q (all=%v)", tbl.Protocol(), wantName, k, gotProps[k], v, gotProps)
		}
	}
}

func TestMultiVersionChunksAndColumnCache(t *testing.T) {
	srv, addr := startMVTestServer(t, func(juc *javaadapter.UserConfig) {
		juc.Java.CompressionThreshold = 256
	})

	<-srv.World().Exec(func(tx *world.Tx) {
		opts := &world.SetOpts{DisableBlockUpdates: true}
		tx.SetBlock(cube.Pos{2, 65, 2}, block.Log{Wood: block.PoplarWood(), Axis: cube.Y}, opts)
		tx.SetBlock(cube.Pos{3, 65, 2}, block.StrawBed{Facing: cube.East, Head: false}, opts)
		tx.SetBlock(cube.Pos{4, 65, 2}, block.StrawBed{Facing: cube.East, Head: true}, opts)
		tx.SetBlock(cube.Pos{5, 65, 2}, block.Sulfur{}, opts)
	})

	// Connect 775 first, then 776, then 777 simultaneously on the same Server.
	c775 := dialMVClient(t, addr, "MV_775", 775)
	defer c775.close()
	secs775 := c775.waitChunkBlockStates(0, 0)

	c776 := dialMVClient(t, addr, "MV_776", 776)
	defer c776.close()
	secs776 := c776.waitChunkBlockStates(0, 0)

	c777 := dialMVClient(t, addr, "MV_777", 777)
	defer c777.close()
	secs777 := c777.waitChunkBlockStates(0, 0)

	type checkCase struct {
		x     int
		name  string
		props map[string]string
	}
	want775 := []checkCase{
		{2, "minecraft:oak_log", map[string]string{"axis": "y"}},
		{3, "minecraft:yellow_bed", map[string]string{"facing": "east", "part": "foot"}},
		{4, "minecraft:yellow_bed", map[string]string{"facing": "east", "part": "head"}},
		{5, "minecraft:end_stone", nil},
	}
	want776 := []checkCase{
		{2, "minecraft:oak_log", map[string]string{"axis": "y"}},
		{3, "minecraft:yellow_bed", map[string]string{"facing": "east", "part": "foot"}},
		{4, "minecraft:yellow_bed", map[string]string{"facing": "east", "part": "head"}},
		{5, "minecraft:sulfur", nil},
	}
	want777 := []checkCase{
		{2, "minecraft:poplar_log", map[string]string{"axis": "y"}},
		{3, "minecraft:straw_bed", map[string]string{"facing": "east", "part": "foot"}},
		{4, "minecraft:straw_bed", map[string]string{"facing": "east", "part": "head"}},
		{5, "minecraft:sulfur", nil},
	}

	for i := range want775 {
		assertWireBlockState(t, c775.table, sectionBlockStateAt(t, secs775, want775[i].x, 65, 2), want775[i].name, want775[i].props)
		assertWireBlockState(t, c776.table, sectionBlockStateAt(t, secs776, want776[i].x, 65, 2), want776[i].name, want776[i].props)
		assertWireBlockState(t, c777.table, sectionBlockStateAt(t, secs777, want777[i].x, 65, 2), want777[i].name, want777[i].props)
	}

	// Verify live PlayS2CBlockUpdate while all three versions share the world.
	<-srv.World().Exec(func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{6, 65, 2}, block.Log{Wood: block.PoplarWood(), Axis: cube.X}, nil)
	})
	waitBlockUpdate := func(c *mvJavaClient, wantName string) {
		deadline := time.After(5 * time.Second)
		for {
			select {
			case pkt := <-c.inbox:
				if pkt.v777ID != v777.PlayS2CBlockUpdate {
					continue
				}
				var bu v777.PlayS2CBlockUpdatePacket
				r := java.NewReader(pkt.body)
				bu.Decode(r)
				if r.Err() == nil && bu.Pos == (java.Position{X: 6, Y: 65, Z: 2}) {
					assertWireBlockState(t, c.table, bu.BlockState, wantName, map[string]string{"axis": "x"})
					return
				}
			case <-deadline:
				t.Fatalf("%s timed out waiting for BlockUpdate", c.name)
			}
		}
	}
	waitBlockUpdate(c775, "minecraft:oak_log")
	waitBlockUpdate(c776, "minecraft:oak_log")
	waitBlockUpdate(c777, "minecraft:poplar_log")

	// Verify mutual spawn/entities + chat across 775/776/777.
	if err := c775.writePacket(v777.PlayC2SChat, &v777.PlayC2SChatPacket{
		Message:   "hello from 775",
		Timestamp: time.Now().UnixMilli(),
		LastSeen:  v777.LastSeenUpdate{Acknowledged: make([]byte, 3)},
	}); err != nil {
		t.Fatalf("send chat from 775: %v", err)
	}
	for _, peer := range []*mvJavaClient{c775, c776, c777} {
		waitChatContains(t, peer, "hello from 775")
	}
}

func waitChatContains(t *testing.T, c *mvJavaClient, substr string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case pkt := <-c.inbox:
			if pkt.v777ID != v777.PlayS2CSystemChat {
				continue
			}
			var sc v777.PlayS2CSystemChatPacket
			r := java.NewReader(pkt.body)
			sc.Decode(r)
			if r.Err() == nil && strings.Contains(stringifyNBTText(sc.Content), substr) {
				return
			}
		case <-deadline:
			t.Fatalf("%s timed out waiting for chat %q", c.name, substr)
		}
	}
}

func stringifyNBTText(v any) string {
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
				b.WriteString(stringifyNBTText(elem))
			}
		}
		return b.String()
	case []any:
		var b strings.Builder
		for _, elem := range x {
			b.WriteString(stringifyNBTText(elem))
		}
		return b.String()
	}
	return ""
}

func mapComp775(t775, t777 *javadata.Table) func(int32) int32 {
	return func(id775 int32) int32 {
		name, ok := t775.DataComponentTypeName(id775)
		if !ok {
			return -1
		}
		id777, ok := t777.DataComponentTypeID(name)
		if !ok {
			return -1
		}
		return id777
	}
}

func decodeContainerSetContent775(t *testing.T, body []byte, t775, t777 *javadata.Table) (containerID, stateID int32, items []v777.ItemStack, carried v777.ItemStack) {
	t.Helper()
	r := java.NewReader(body)
	containerID = r.VarInt()
	stateID = r.VarInt()
	n := int(r.VarInt())
	items = make([]v777.ItemStack, n)
	mc := mapComp775(t775, t777)
	for i := range n {
		items[i] = v777.DecodeItemStackWith(r, false, mc)
	}
	carried = v777.DecodeItemStackWith(r, false, mc)
	if r.Err() != nil || r.Len() != 0 {
		t.Fatalf("decode 775 ContainerSetContent err=%v rem=%d", r.Err(), r.Len())
	}
	return
}

func decodeContainerSetSlot775(t *testing.T, body []byte, t775, t777 *javadata.Table) (containerID, stateID int32, slot int16, st v777.ItemStack) {
	t.Helper()
	r := java.NewReader(body)
	containerID = r.VarInt()
	stateID = r.VarInt()
	slot = r.Int16()
	st = v777.DecodeItemStackWith(r, false, mapComp775(t775, t777))
	if r.Err() != nil || r.Len() != 0 {
		t.Fatalf("decode 775 ContainerSetSlot err=%v rem=%d", r.Err(), r.Len())
	}
	return
}

func findComponent(st v777.ItemStack, id int32) (v777.DataComponent, bool) {
	for _, c := range st.Patch.Added {
		if c.TypeID == id {
			return c, true
		}
	}
	return v777.DataComponent{}, false
}

func assertCustomNameNonItalic(t *testing.T, tbl *javadata.Table, st v777.ItemStack, want string) {
	t.Helper()
	compID, ok := tbl.DataComponentTypeID("minecraft:custom_name")
	if !ok {
		t.Fatal("missing minecraft:custom_name ID")
	}
	c, ok := findComponent(st, compID)
	if !ok {
		t.Fatalf("item ID=%d missing custom_name component %d (patch=%+v)", st.ItemID, compID, st.Patch.Added)
	}
	m, ok := c.Value.(map[string]any)
	if !ok {
		t.Fatalf("custom_name value = %T (%v), want map[string]any", c.Value, c.Value)
	}
	if got := stringifyNBTText(m); got != want {
		t.Fatalf("custom_name text = %q, want %q (nbt=%v)", got, want, m)
	}
	switch it := m["italic"].(type) {
	case uint8:
		if it != 0 {
			t.Fatalf("custom_name italic = %d, want 0 (non-italic)", it)
		}
	case int8:
		if it != 0 {
			t.Fatalf("custom_name italic = %d, want 0", it)
		}
	case bool:
		if it {
			t.Fatal("custom_name italic = true, want false")
		}
	default:
		t.Fatalf("custom_name italic field missing/unexpected %T (%v)", m["italic"], m)
	}
}

func TestZeroItemBreakage775(t *testing.T) {
	srv, addr := startMVTestServer(t, func(juc *javaadapter.UserConfig) {
		juc.Java.CompressionThreshold = 256
	})

	c775 := dialMVClient(t, addr, "Item775", 775)
	defer c775.close()
	_ = c775.waitChunkBlockStates(0, 0)

	p777, _ := versions.ByNumber(777)
	t775 := c775.table
	t777 := p777.Table()

	poplarPlanks := item.NewStack(block.Planks{Wood: block.PoplarWood()}, 16)
	whiteCushion := item.NewStack(item.Cushion{Colour: item.ColourWhite()}, 4)
	sulfurStack := item.NewStack(block.Sulfur{}, 8)
	spearStack := item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1).
		WithCustomName("Gungnir").
		WithLore("Sky Piercer", "Ancient").
		WithDurability(200).
		WithForcedEnchantments(item.NewEnchantment(enchantment.Sharpness, 3))
	dyedArmor := item.NewStack(item.Chestplate{Tier: item.ArmourTierLeather{
		Colour: color.RGBA{R: 0x33, G: 0x66, B: 0x99, A: 0xff},
	}}, 1)

	h, ok := srv.PlayerByName("Item775")
	if !ok {
		t.Fatal("server PlayerByName(Item775) not found")
	}
	player.Do(h, func(_ *world.Tx, p *player.Player) {
		_ = p.Inventory().SetItem(0, poplarPlanks)
		_ = p.Inventory().SetItem(1, whiteCushion)
		_ = p.Inventory().SetItem(2, sulfurStack)
		_ = p.Inventory().SetItem(3, spearStack)
		_ = p.Inventory().SetItem(4, dyedArmor)
	}).Wait(t.Context())

	// Wait for ContainerSetContent (or slot updates) showing all 5 items on 775 wire.
	idCustomName775, _ := t775.DataComponentTypeID("minecraft:custom_name")
	idLore775, _ := t775.DataComponentTypeID("minecraft:lore")
	idDamage775, _ := t775.DataComponentTypeID("minecraft:damage")
	idEnch775, _ := t775.DataComponentTypeID("minecraft:enchantments")
	idDyed775, _ := t775.DataComponentTypeID("minecraft:dyed_color")
	idDyed777, _ := t777.DataComponentTypeID("minecraft:dyed_color")
	if idDyed775 == idDyed777 {
		t.Fatalf("expected shifted dyed_color IDs: 775=%d 777=%d", idDyed775, idDyed777)
	}

	wireHotbar := make(map[int]v777.ItemStack)
	var latestStateID int32
	deadline := time.After(5 * time.Second)
	for len(wireHotbar) < 5 {
		select {
		case pkt := <-c775.inbox:
			switch pkt.v777ID {
			case v777.PlayS2CContainerSetContent:
				cid, sid, items, _ := decodeContainerSetContent775(t, pkt.body, t775, t777)
				if cid == 0 && len(items) >= 45 {
					latestStateID = sid
					for i := 0; i < 5; i++ {
						if items[36+i].Count > 0 {
							wireHotbar[i] = items[36+i]
						}
					}
				}
			case v777.PlayS2CContainerSetSlot:
				cid, sid, slot, st := decodeContainerSetSlot775(t, pkt.body, t775, t777)
				if cid == 0 && slot >= 36 && slot <= 40 && st.Count > 0 {
					latestStateID = sid
					wireHotbar[int(slot-36)] = st
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for 775 wire hotbar items (got %d/5)", len(wireHotbar))
		}
	}

	assertItemName := func(slotIdx int, wantIDName string, wantCount int32) v777.ItemStack {
		st := wireHotbar[slotIdx]
		if st.Count != wantCount {
			t.Fatalf("slot %d count = %d, want %d", slotIdx, st.Count, wantCount)
		}
		gotName, ok := t775.ItemName(st.ItemID)
		if !ok || gotName != wantIDName {
			t.Fatalf("slot %d 775 item = (%d %q, %v), want %q", slotIdx, st.ItemID, gotName, ok, wantIDName)
		}
		return st
	}

	stPlanks := assertItemName(0, "minecraft:oak_planks", 16)
	assertCustomNameNonItalic(t, t775, stPlanks, "Poplar Planks")

	stCushion := assertItemName(1, "minecraft:white_carpet", 4)
	assertCustomNameNonItalic(t, t775, stCushion, "White Cushion")

	stSulfur := assertItemName(2, "minecraft:end_stone", 8)
	assertCustomNameNonItalic(t, t775, stSulfur, "Sulfur")

	stSpear := assertItemName(3, "minecraft:iron_spear", 1)
	if _, ok := findComponent(stSpear, idCustomName775); !ok {
		t.Fatal("775 iron_spear missing custom_name")
	}
	if c, ok := findComponent(stSpear, idDamage775); !ok || c.Value != int32(50) {
		t.Fatalf("775 iron_spear damage = (%+v, %v), want 50", c, ok)
	}
	if _, ok := findComponent(stSpear, idLore775); !ok {
		t.Fatal("775 iron_spear missing lore")
	}
	if _, ok := findComponent(stSpear, idEnch775); !ok {
		t.Fatal("775 iron_spear missing enchantments")
	}

	stArmor := assertItemName(4, "minecraft:leather_chestplate", 1)
	if c, ok := findComponent(stArmor, idDyed775); !ok {
		t.Fatalf("775 leather_chestplate missing shifted dyed_color (%d): %+v", idDyed775, stArmor.Patch.Added)
	} else if rgb, ok := c.Value.(int32); !ok || rgb != 0x336699 {
		t.Fatalf("775 leather_chestplate dyed_color = %#v (%T), want 0x336699", c.Value, c.Value)
	}

	// Exercise ContainerClick on 775: pick up white_cushion (container slot 37) and place into slot 9.
	if err := c775.writePacket(v777.PlayC2SContainerClick, &v777.PlayC2SContainerClickPacket{
		ContainerID: 0,
		StateID:     latestStateID,
		SlotNum:     37,
		ButtonNum:   0,
		ContainerIn: 0,
	}); err != nil {
		t.Fatalf("send 775 ContainerClick pickup: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if err := c775.writePacket(v777.PlayC2SContainerClick, &v777.PlayC2SContainerClickPacket{
		ContainerID: 0,
		StateID:     latestStateID + 1,
		SlotNum:     9,
		ButtonNum:   0,
		ContainerIn: 0,
	}); err != nil {
		t.Fatalf("send 775 ContainerClick place: %v", err)
	}

	// Wait until wire confirms slot 9 holds white_carpet ("White Cushion"), then verify server inventory preserved Cushion!
	deadline = time.After(5 * time.Second)
	for {
		var slot9OK bool
		select {
		case pkt := <-c775.inbox:
			switch pkt.v777ID {
			case v777.PlayS2CContainerSetSlot:
				cid, _, slot, st := decodeContainerSetSlot775(t, pkt.body, t775, t777)
				if cid == 0 && slot == 9 && st.Count == 4 {
					name, _ := t775.ItemName(st.ItemID)
					if name == "minecraft:white_carpet" {
						assertCustomNameNonItalic(t, t775, st, "White Cushion")
						slot9OK = true
					}
				}
			case v777.PlayS2CContainerSetContent:
				cid, _, items, _ := decodeContainerSetContent775(t, pkt.body, t775, t777)
				if cid == 0 && len(items) > 9 {
					if items[9].Count == 4 {
						name, _ := t775.ItemName(items[9].ItemID)
						if name == "minecraft:white_carpet" {
							assertCustomNameNonItalic(t, t775, items[9], "White Cushion")
							slot9OK = true
						}
					}
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for slot 9 White Cushion wire sync")
		}
		if slot9OK {
			break
		}
	}

	// Exercise drop (hotbar 2 = sulfur) and pickup via 775 wire:
	if err := c775.writePacket(v777.PlayC2SSetCarriedItem, &v777.PlayC2SSetCarriedItemPacket{Slot: 2}); err != nil {
		t.Fatalf("send 775 SetCarriedItem: %v", err)
	}
	time.Sleep(30 * time.Millisecond)
	// On 775 wire, ActionDropItem = 4 (777 ActionDropItem is 5).
	if err := c775.writePacket(v777.PlayC2SPlayerAction, &v777.PlayC2SPlayerActionPacket{
		Action:    4,
		Direction: 0,
		Sequence:  1,
	}); err != nil {
		t.Fatalf("send 775 PlayerAction DropItem: %v", err)
	}

	// Verify 775 wire sends dropped item AddEntity + SetEntityData carrying 775 end_stone + "Sulfur".
	idItemEnt775, _, _, okItemEnt := t775.ResolveEntityType("minecraft:item")
	if !okItemEnt {
		t.Fatal("missing minecraft:item entity type")
	}
	var itemEntID int32 = -1
	var sawItemEntityMeta, sawSlotDrop bool
	deadline = time.After(5 * time.Second)
	for !sawItemEntityMeta || !sawSlotDrop {
		select {
		case pkt := <-c775.inbox:
			switch pkt.v777ID {
			case v777.PlayS2CAddEntity:
				var ae v777.PlayS2CAddEntityPacket
				r := java.NewReader(pkt.body)
				ae.Decode(r)
				if r.Err() == nil && ae.TypeID == idItemEnt775 {
					itemEntID = ae.EntityID
				}
			case v777.PlayS2CSetEntityData:
				var ed v777.PlayS2CSetEntityDataPacket
				r := java.NewReader(pkt.body)
				ed.Decode(r)
				if r.Err() == nil && ed.EntityID == itemEntID {
					for _, e := range ed.Items {
						if e.Serializer == v777.SerItemStack {
							st, _ := e.Value.(v777.ItemStack)
							name, _ := t775.ItemName(st.ItemID)
							if name != "minecraft:end_stone" {
								t.Fatalf("dropped entity item ID = %d (%q), want minecraft:end_stone", st.ItemID, name)
							}
							assertCustomNameNonItalic(t, t775, st, "Sulfur")
							sawItemEntityMeta = true
						}
					}
				}
			case v777.PlayS2CContainerSetSlot:
				cid, _, slot, st := decodeContainerSetSlot775(t, pkt.body, t775, t777)
				if cid == 0 && slot == 38 && st.Count == 7 {
					sawSlotDrop = true
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for dropped item meta=%v slotDrop=%v", sawItemEntityMeta, sawSlotDrop)
		}
	}

	// Player-dropped items use a 2s (40-tick) pickup delay and initial throw velocity.
	// Wait until the item settles and walk incrementally onto its live position until picked up.
	stepTicker := time.NewTicker(100 * time.Millisecond)
	defer stepTicker.Stop()

	var sawTakeItem, sawPickupSlot bool
	dropObservedAt := time.Now()
	deadline = time.After(8 * time.Second)
	for !sawTakeItem || !sawPickupSlot {
		select {
		case <-stepTicker.C:
			if sawTakeItem || time.Since(dropObservedAt) < 1500*time.Millisecond {
				continue
			}
			var playerPos, itemPos mgl64.Vec3
			var hasItem bool
			player.Do(h, func(tx *world.Tx, p *player.Player) {
				playerPos = p.Position()
				for e := range tx.Entities() {
					if e.H().Type().EncodeEntity() == "minecraft:item" {
						itemPos = e.Position()
						hasItem = true
						break
					}
				}
			}).Wait(t.Context())
			if !hasItem {
				continue
			}
			next := mgl64.Vec3{itemPos[0], playerPos[1], itemPos[2]}
			delta := next.Sub(playerPos)
			if dist := delta.Len(); dist > 0.4 {
				next = playerPos.Add(delta.Mul(0.4 / dist))
			}
			if err := c775.writePacket(v777.PlayC2SMovePlayerPos, &v777.PlayC2SMovePlayerPosPacket{
				X: next[0], Y: next[1], Z: next[2], Flags: v777.MoveFlagOnGround,
			}); err != nil {
				t.Fatalf("send 775 MovePlayerPos towards item: %v", err)
			}
		case pkt := <-c775.inbox:
			switch pkt.v777ID {
			case v777.PlayS2CPlayerPosition:
				var pk v777.PlayS2CPlayerPositionPacket
				r := java.NewReader(pkt.body)
				pk.Decode(r)
				if r.Err() == nil {
					c775.sendAcceptTeleport(pk.TeleportID, pk.Change.Pos, pk.Change.Yaw, pk.Change.Pitch)
				}
			case v777.PlayS2CTakeItemEntity:
				var ti v777.PlayS2CTakeItemEntityPacket
				r := java.NewReader(pkt.body)
				ti.Decode(r)
				if r.Err() == nil && ti.ItemID == itemEntID && ti.PlayerID == c775.selfID {
					sawTakeItem = true
				}
			case v777.PlayS2CContainerSetSlot:
				cid, _, slot, st := decodeContainerSetSlot775(t, pkt.body, t775, t777)
				if cid == 0 && slot == 38 && st.Count == 8 {
					name, _ := t775.ItemName(st.ItemID)
					if name != "minecraft:end_stone" {
						t.Fatalf("picked-up slot 38 item = %q, want minecraft:end_stone", name)
					}
					assertCustomNameNonItalic(t, t775, st, "Sulfur")
					sawPickupSlot = true
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for pickup takeItem=%v pickupSlot=%v", sawTakeItem, sawPickupSlot)
		}
	}

	// Assert server item.Stacks are completely unmodified 26.3 items!
	player.Do(h, func(_ *world.Tx, p *player.Player) {
		inv := p.Inventory()
		s0, _ := inv.Item(0)
		if pl, ok := s0.Item().(block.Planks); !ok || pl.Wood != block.PoplarWood() || s0.Count() != 16 {
			t.Fatalf("server slot 0 modified: %#v", s0)
		}
		s1, _ := inv.Item(1)
		if !s1.Empty() {
			t.Fatalf("server slot 1 should be empty after click-move, got %#v", s1)
		}
		s9, _ := inv.Item(9)
		if csh, ok := s9.Item().(item.Cushion); !ok || csh.Colour != item.ColourWhite() || s9.Count() != 4 {
			t.Fatalf("server slot 9 modified after 775 ContainerClick: %#v", s9)
		}
		s2, _ := inv.Item(2)
		if _, ok := s2.Item().(block.Sulfur); !ok || s2.Count() != 8 {
			t.Fatalf("server slot 2 modified after drop/pickup: %#v", s2)
		}
		s3, _ := inv.Item(3)
		if sp, ok := s3.Item().(item.Spear); !ok || sp.Tier != item.ToolTierIron ||
			s3.CustomName() != "Gungnir" || s3.Durability() != 200 ||
			len(s3.Lore()) != 2 || len(s3.Enchantments()) != 1 {
			t.Fatalf("server slot 3 spear modified: %#v (name=%q dur=%d lore=%v ench=%v)",
				s3, s3.CustomName(), s3.Durability(), s3.Lore(), s3.Enchantments())
		}
		s4, _ := inv.Item(4)
		if cp, ok := s4.Item().(item.Chestplate); !ok {
			t.Fatalf("server slot 4 chestplate modified: %#v", s4)
		} else if lt, ok := cp.Tier.(item.ArmourTierLeather); !ok || lt.Colour.R != 0x33 || lt.Colour.G != 0x66 || lt.Colour.B != 0x99 {
			t.Fatalf("server slot 4 dyed leather modified: %#v", cp.Tier)
		}
	}).Wait(t.Context())
}

func TestMultiVersionHeightmapsAndCreativeRoundTrip(t *testing.T) {
	srv, addr := startMVTestServer(t, func(juc *javaadapter.UserConfig) {
		juc.Java.CompressionThreshold = 256
	})

	t775, _ := versions.ByNumber(775)
	t777, _ := versions.ByNumber(777)
	tbl775, tbl777 := t775.Table(), t777.Table()

	for _, proto := range []int32{775, 776, 777} {
		cl := dialMVClient(t, addr, "HM_"+string(rune('0'+proto%10)), proto)
		deadline := time.After(8 * time.Second)
		var gotMB, gotMBNL bool
		for !gotMB || !gotMBNL {
			select {
			case pkt := <-cl.inbox:
				if pkt.v777ID != v777.PlayS2CLevelChunkWithLight {
					continue
				}
				var ck v777.PlayS2CLevelChunkWithLightPacket
				r := java.NewReader(pkt.body)
				ck.DecodeWith(r, proto >= 777)
				if r.Err() != nil || r.Len() != 0 {
					t.Fatalf("v%d chunk decode err=%v rem=%d", proto, r.Err(), r.Len())
				}
				if ck.X != 0 || ck.Z != 0 {
					continue
				}
				for _, hm := range ck.ChunkData.Heightmaps {
					var nonZero bool
					for _, word := range hm.Data {
						if word != 0 {
							nonZero = true
							break
						}
					}
					switch hm.TypeID {
					case v777.HeightmapMotionBlocking:
						if !nonZero {
							t.Fatalf("v%d MOTION_BLOCKING heightmap all zero", proto)
						}
						gotMB = true
					case v777.HeightmapMotionBlockingNoLeaves:
						if !nonZero {
							t.Fatalf("v%d MOTION_BLOCKING_NO_LEAVES heightmap all zero", proto)
						}
						gotMBNL = true
					}
				}
			case <-cl.done:
				t.Fatalf("v%d client disconnected early: %v (mb=%v mbnl=%v)", proto, cl.err(), gotMB, gotMBNL)
			case <-deadline:
				cl.close()
				t.Fatalf("v%d timed out waiting for non-zero heightmaps (mb=%v mbnl=%v)", proto, gotMB, gotMBNL)
			}
		}
		cl.close()
	}

	// Creative lossless round-trip on 775 + Creative item creation on 777.
	c775 := dialMVClient(t, addr, "Crea775", 775)
	defer c775.close()
	c777 := dialMVClient(t, addr, "Crea777", 777)
	defer c777.close()

	var h775, h777 *world.EntityHandle
	deadline := time.After(5 * time.Second)
	for h775 == nil || h777 == nil {
		if h, ok := srv.PlayerByName("Crea775"); ok {
			h775 = h
		}
		if h, ok := srv.PlayerByName("Crea777"); ok {
			h777 = h
		}
		if h775 != nil && h777 != nil {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("missing creative handles h775=%v h777=%v", h775 != nil, h777 != nil)
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}

	<-player.Do(h775, func(_ *world.Tx, p *player.Player) {
		p.SetGameMode(world.GameModeCreative)
	}).Done()
	<-player.Do(h777, func(_ *world.Tx, p *player.Player) {
		p.SetGameMode(world.GameModeCreative)
	}).Done()

	// Drain initial setup packets before sending Creative clicks.
	time.Sleep(50 * time.Millisecond)
	for len(c775.inbox) > 0 {
		<-c775.inbox
	}

	// Send diamond_sword on 775 with CustomName + Unbreakable (unmodeled on server; creativeMem must preserve it on wire echo).
	swordID775, _, _, okSword := tbl775.ResolveItem("minecraft:diamond_sword")
	unbreakID775, okUnbreak := tbl775.DataComponentTypeID("minecraft:unbreakable")
	customNameID775, okName := tbl775.DataComponentTypeID("minecraft:custom_name")
	if !okSword || !okUnbreak || !okName {
		t.Fatalf("missing 775 IDs sword=%v unbreak=%v name=%v", okSword, okUnbreak, okName)
	}
	sword775Wire := v777.ItemStack{
		ItemID: swordID775,
		Count:  1,
		Patch: v777.DataComponentPatch{
			Added: []v777.DataComponent{
				{TypeID: customNameID775, Value: "Creative775"},
				{TypeID: unbreakID775, Raw: []byte{}},
			},
		},
	}
	var cw java.Writer
	cw.Int16(37)
	v777.EncodeItemStackWith(&cw, sword775Wire, true, nil)
	if err := c775.writeRaw(v777.PlayC2SSetCreativeModeSlot-1, cw.B); err != nil {
		t.Fatalf("write 775 SetCreativeModeSlot: %v", err)
	}

	// Verify 775 server inventory received DiamondSword("Creative775") AND wire resync echoes Unbreakable intact!
	var echoedUnbreak bool
	deadline = time.After(5 * time.Second)
	for !echoedUnbreak {
		select {
		case pkt := <-c775.inbox:
			switch pkt.v777ID {
			case v777.PlayS2CContainerSetSlot:
				cid, _, slot, st := decodeContainerSetSlot775(t, pkt.body, tbl775, tbl777)
				if cid == 0 && slot == 37 && st.Count == 1 {
					if _, hasU := findComponent(st, v777.ComponentUnbreakable); hasU {
						echoedUnbreak = true
					}
				}
			case v777.PlayS2CContainerSetContent:
				cid, _, items, _ := decodeContainerSetContent775(t, pkt.body, tbl775, tbl777)
				if cid == 0 && len(items) > 37 && items[37].Count == 1 {
					if _, hasU := findComponent(items[37], v777.ComponentUnbreakable); hasU {
						echoedUnbreak = true
					}
				}
			}
		case <-deadline:
			t.Fatal("Crea775 timed out waiting for lossless Unbreakable creative echo on slot 37")
		}
	}

	// Send white_cushion creation to slot 37 (inv slot 1) on 777 -> server CreateCreativeStack creates genuine Cushion.
	cushionID777, _, _, _ := tbl777.ResolveItem("minecraft:white_cushion")
	if err := c777.writePacket(v777.PlayC2SSetCreativeModeSlot, &v777.PlayC2SSetCreativeModeSlotPacket{
		SlotNum: 37,
		Item:    v777.ItemStack{ItemID: cushionID777, Count: 2},
	}); err != nil {
		t.Fatalf("write 777 SetCreativeModeSlot: %v", err)
	}

	deadline = time.After(5 * time.Second)
	for {
		var ok775, ok777 bool
		<-player.Do(h775, func(_ *world.Tx, p *player.Player) {
			st, _ := p.Inventory().Item(1)
			if sw, ok := st.Item().(item.Sword); ok && sw.Tier == item.ToolTierDiamond && st.CustomName() == "Creative775" {
				ok775 = true
			}
		}).Done()
		<-player.Do(h777, func(_ *world.Tx, p *player.Player) {
			st, _ := p.Inventory().Item(1)
			if csh, ok := st.Item().(item.Cushion); ok && csh.Colour == item.ColourWhite() && st.Count() == 2 {
				ok777 = true
			}
		}).Done()
		if ok775 && ok777 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("creative round-trip timeout: ok775=%v ok777=%v", ok775, ok777)
		default:
			time.Sleep(15 * time.Millisecond)
		}
	}
}
