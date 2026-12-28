package session

import (
	"net"
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func newRawCapturingSession(t *testing.T, decode func(id int32, body []byte) v777.Packet) (*Session, *packetCapture) {
	t.Helper()
	srvConn, cliConn := net.Pipe()
	sConn := java.NewConn(srvConn)
	cConn := java.NewConn(cliConn)
	cap := &packetCapture{}

	s := New(sConn, Config{MaxChunkRadius: 8}, Options{
		Identity: client.Identity{Name: "Tester", UUID: uuid.New()},
		Protocol: versions.Model(),
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			id, body, err := cConn.ReadPacket()
			if err != nil {
				return
			}
			var pk v777.Packet
			if decode != nil {
				pk = decode(id, body)
			}
			if pk == nil {
				pk = decodeCapturedS2C(id, body)
			}
			if pk != nil {
				cap.mu.Lock()
				cap.packets = append(cap.packets, pk)
				cap.mu.Unlock()
			}
		}
	}()

	t.Cleanup(func() {
		s.CloseConnection()
		_ = cConn.Close()
		<-done
		s.clearTrackedPositions()
	})
	return s, cap
}

func decodeRespawnOrBlockEvent(id int32, body []byte) v777.Packet {
	var pk v777.Packet
	switch id {
	case v777.PlayS2CRespawn:
		pk = new(v777.PlayS2CRespawnPacket)
	case v777.PlayS2CBlockEvent:
		pk = new(v777.PlayS2CBlockEventPacket)
	default:
		return nil
	}
	r := java.NewReader(body)
	pk.Decode(r)
	if r.Err() != nil {
		return nil
	}
	return pk
}

type testPosControllable struct {
	stubControllable
	pos mgl64.Vec3
}

func (c *testPosControllable) Position() mgl64.Vec3 { return c.pos }

func TestBugs28121SwitchWorldDimensionPortalSound(t *testing.T) {
	w := world.Config{Dim: world.End}.New()
	defer w.Close()

	s, cap := newRawCapturingSession(t, decodeRespawnOrBlockEvent)
	pos := mgl64.Vec3{10.5, 50, -3.25}

	<-w.Exec(func(tx *world.Tx) {
		s.initChunkLoader(tx, pos)
		c := &testPosControllable{stubControllable: stubControllable{s: s}, pos: pos}
		s.switchWorldDimension(tx, w, c)
		s.closeChunkLoader(tx)
	})

	pkts := cap.drain()
	portalHolder := soundHolderByName(s.table(), "minecraft:block.portal.travel")
	respawnIdx, soundIdx := -1, -1
	var soundPk *v777.PlayS2CSoundPacket
	for i, pk := range pkts {
		switch p := pk.(type) {
		case *v777.PlayS2CRespawnPacket:
			if respawnIdx < 0 {
				respawnIdx = i
			}
		case *v777.PlayS2CSoundPacket:
			if p.Sound.ID == portalHolder.ID && p.Sound.Location == portalHolder.Location {
				soundIdx = i
				soundPk = p
			}
		}
	}
	if respawnIdx < 0 {
		t.Fatalf("missing PlayS2CRespawnPacket in %d packets", len(pkts))
	}
	if soundIdx < 0 || soundPk == nil {
		t.Fatalf("missing minecraft:block.portal.travel sound packet in %d packets", len(pkts))
	}
	if soundIdx <= respawnIdx {
		t.Fatalf("portal travel sound index %d must be after respawn packet index %d", soundIdx, respawnIdx)
	}
	if soundPk.Source != v777.SoundSourceBlocks {
		t.Fatalf("portal sound source = %d, want %d", soundPk.Source, v777.SoundSourceBlocks)
	}
	if soundPk.Volume != 0.25 {
		t.Fatalf("portal sound volume = %v, want 0.25", soundPk.Volume)
	}
	wantX, wantY, wantZ := int32(pos[0]*8), int32(pos[1]*8), int32(pos[2]*8)
	if soundPk.X != wantX || soundPk.Y != wantY || soundPk.Z != wantZ {
		t.Fatalf("portal sound pos = (%d, %d, %d), want (%d, %d, %d)", soundPk.X, soundPk.Y, soundPk.Z, wantX, wantY, wantZ)
	}
}

func TestBugs28121EndDimensionSkyLight(t *testing.T) {
	endSrc, endTarget, _, _, endSky := dimensionChunkLayout(world.End)
	if !endSky {
		t.Fatalf("dimensionChunkLayout(world.End) skyLight = false, want true")
	}
	endChunk := chunk.New(world.DefaultBlockRegistry, world.End.Range())
	endLight := encodeChunkLight(endChunk, endSrc, endTarget, endSky)
	if len(endLight.SkyYMask) == 0 || len(endLight.EmptySkyMask) == 0 || len(endLight.SkyUpdates) == 0 {
		t.Fatalf("world.End light data missing sky arrays: mask=%d empty=%d updates=%d",
			len(endLight.SkyYMask), len(endLight.EmptySkyMask), len(endLight.SkyUpdates))
	}

	netherSrc, netherTarget, _, _, netherSky := dimensionChunkLayout(world.Nether)
	if netherSky {
		t.Fatalf("dimensionChunkLayout(world.Nether) skyLight = true, want false")
	}
	netherChunk := chunk.New(world.DefaultBlockRegistry, world.Nether.Range())
	netherLight := encodeChunkLight(netherChunk, netherSrc, netherTarget, netherSky)
	if len(netherLight.SkyYMask) != 0 || len(netherLight.EmptySkyMask) != 0 || len(netherLight.SkyUpdates) != 0 {
		t.Fatalf("world.Nether light data should omit sky arrays: mask=%d empty=%d updates=%d",
			len(netherLight.SkyYMask), len(netherLight.EmptySkyMask), len(netherLight.SkyUpdates))
	}
}

func TestBugs28121DragonSubPartEntityIDs(t *testing.T) {
	w := world.Config{Dim: world.End}.New()
	defer w.Close()

	s, _ := newCapturingSession(t)
	<-w.Exec(func(tx *world.Tx) {
		dragon := tx.AddEntity(entity.NewEnderDragon(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 80, 0}}))
		dragonID := s.allocateEntityID(dragon.H())
		if dragonID <= selfEntityID {
			t.Errorf("dragonID = %d, want > %d", dragonID, selfEntityID)
		}

		pig := tx.AddEntity(entity.NewPig(world.EntitySpawnOpts{Position: mgl64.Vec3{10, 80, 0}}))
		pigID := s.allocateEntityID(pig.H())
		if pigID < dragonID+9 {
			t.Errorf("next entity ID = %d, want >= %d", pigID, dragonID+9)
		}

		for offset := int32(0); offset <= enderDragonSubParts; offset++ {
			resolved, ok := s.resolveEntity(dragonID+offset, tx)
			if !ok || resolved == nil || resolved.H() != dragon.H() {
				t.Errorf("resolveEntity(%d) = (%v, %v), want dragon handle", dragonID+offset, resolved, ok)
			}
		}

		ex := s.extras()
		ex.mu.Lock()
		frameID := s.allocateVirtualItemFrameID(ex)
		ex.mu.Unlock()
		if frameID >= dragonID && frameID <= dragonID+enderDragonSubParts {
			t.Errorf("allocateVirtualItemFrameID returned %d inside dragon span [%d..%d]",
				frameID, dragonID, dragonID+enderDragonSubParts)
		}

		// Verify HideEntity removes all 9 IDs.
		s.HideEntity(dragon)
		s.entityMu.RLock()
		for offset := int32(0); offset <= enderDragonSubParts; offset++ {
			if _, still := s.entities[dragonID+offset]; still {
				t.Errorf("HideEntity left dragon ID %d in s.entities", dragonID+offset)
			}
		}
		s.entityMu.RUnlock()

		// Verify contiguous allocation skips an overlapping virtual item frame ID.
		ex.mu.Lock()
		blockedID := s.nextEntityID.Load() + 4
		ex.itemFrameByID[blockedID] = cube.Pos{1, 2, 3}
		ex.mu.Unlock()
		dragon2 := tx.AddEntity(entity.NewEnderDragon(world.EntitySpawnOpts{Position: mgl64.Vec3{5, 80, 5}}))
		dragon2ID := s.allocateEntityID(dragon2.H())
		if blockedID >= dragon2ID && blockedID <= dragon2ID+enderDragonSubParts {
			t.Errorf("dragon2 span [%d..%d] overlapped virtual item frame ID %d",
				dragon2ID, dragon2ID+enderDragonSubParts, blockedID)
		}
	})
}

func TestBugs28121DragonHurtSoundVolume(t *testing.T) {
	w := world.Config{Dim: world.End}.New()
	defer w.Close()

	s, cap := newCapturingSession(t)
	<-w.Exec(func(tx *world.Tx) {
		dragon := tx.AddEntity(entity.NewEnderDragon(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 80, 0}}))
		s.allocateEntityID(dragon.H())
		s.ViewEntityAction(dragon, entity.HurtAction{})

		pig := tx.AddEntity(entity.NewPig(world.EntitySpawnOpts{Position: mgl64.Vec3{4, 80, 0}}))
		s.allocateEntityID(pig.H())
		s.ViewEntityAction(pig, entity.HurtAction{})
	})

	pkts := cap.drain()
	dragonHurtID, _, _, _ := s.table().ResolveSoundEvent("minecraft:entity.ender_dragon.hurt")
	pigHurtID, _, _, _ := s.table().ResolveSoundEvent("minecraft:entity.pig.hurt")
	var gotDragon, gotPig bool
	for _, pk := range pkts {
		sp, ok := pk.(*v777.PlayS2CSoundPacket)
		if !ok {
			continue
		}
		if sp.Sound.ID == dragonHurtID {
			gotDragon = true
			if sp.Volume != 5.0 {
				t.Fatalf("dragon hurt sound volume = %v, want 5.0", sp.Volume)
			}
		} else if sp.Sound.ID == pigHurtID {
			gotPig = true
			if sp.Volume != 1.0 {
				t.Fatalf("pig hurt sound volume = %v, want 1.0", sp.Volume)
			}
		}
	}
	if !gotDragon {
		t.Fatalf("missing minecraft:entity.ender_dragon.hurt sound packet")
	}
	if !gotPig {
		t.Fatalf("missing minecraft:entity.pig.hurt sound packet")
	}
}

type fakeDragonWithPhase struct {
	entity.Living
	phase int32
}

func (d *fakeDragonWithPhase) DragonPhaseID() int32 { return d.phase }

func TestBugs28121DragonDeathActionAndPhaseMetadata(t *testing.T) {
	w := world.Config{Dim: world.End}.New()
	defer w.Close()

	s, cap := newCapturingSession(t)
	var dragonID int32
	<-w.Exec(func(tx *world.Tx) {
		dragon := tx.AddEntity(entity.NewEnderDragon(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 80, 0}}))
		dragonID = s.allocateEntityID(dragon.H())
		s.ViewEntityAction(dragon, entity.DragonDeathAction{})

		living, ok := dragon.(entity.Living)
		if !ok {
			t.Errorf("ender dragon does not implement entity.Living: %T", dragon)
			return
		}
		fake := &fakeDragonWithPhase{Living: living, phase: 9}
		entries := s.buildEntityMetadata(fake)
		foundPhase := false
		for _, e := range entries {
			if e.Index == 16 && e.Serializer == v777.SerInt && e.Value == int32(9) {
				foundPhase = true
				break
			}
		}
		if !foundPhase {
			t.Errorf("buildEntityMetadata missing Index 16 (SerInt) == 9 for ender_dragon: %+v", entries)
		}
	})

	if got := s.extras().dyingCount.Load(); got != 0 {
		t.Fatalf("dyingCount = %d after DragonDeathAction, want 0", got)
	}

	pkts := cap.drain()
	var gotPose, gotHealth, gotPhase, gotEvent bool
	for _, pk := range pkts {
		switch p := pk.(type) {
		case *v777.PlayS2CSetEntityDataPacket:
			if p.EntityID != dragonID {
				continue
			}
			for _, it := range p.Items {
				if it.Index == 6 && it.Serializer == v777.SerPose && it.Value == v777.PoseDying {
					gotPose = true
				}
				if it.Index == 9 && it.Serializer == v777.SerFloat && it.Value == float32(0) {
					gotHealth = true
				}
				if it.Index == 16 && it.Serializer == v777.SerInt && it.Value == int32(9) {
					gotPhase = true
				}
			}
		case *v777.PlayS2CEntityEventPacket:
			if p.EntityID == dragonID && p.EventID == 3 {
				gotEvent = true
			}
		}
	}
	if !gotPose || !gotHealth || !gotPhase {
		t.Fatalf("DragonDeathAction metadata missing PoseDying=%v Health=0=%v Phase9=%v", gotPose, gotHealth, gotPhase)
	}
	if gotEvent {
		t.Fatalf("DragonDeathAction unexpectedly sent PlayS2CEntityEventPacket{EventID: 3}")
	}
}

func TestBugs28121EndGatewayNBTAndCooldownEvent(t *testing.T) {
	largeAge := int64(1)<<40 + 123
	raw := map[string]any{
		"id":            "EndGateway",
		"Age":           largeAge,
		"ExactTeleport": uint8(1),
		"ExitPortal": map[string]any{
			"X": int32(960),
			"Y": int32(75),
			"Z": int32(-128),
		},
	}
	out := translateBlockEntityNBT("minecraft:end_gateway", raw)
	if got, ok := out["Age"].(int64); !ok || got != largeAge {
		t.Fatalf("Age = %#v (%T), want int64(%d)", out["Age"], out["Age"], largeAge)
	}
	if got, ok := out["ExactTeleport"].(byte); !ok || got != 1 {
		t.Fatalf("ExactTeleport = %#v (%T), want byte(1)", out["ExactTeleport"], out["ExactTeleport"])
	}
	wantExit := []int32{960, 75, -128}
	if got, ok := out["exit_portal"].([]int32); !ok || !reflect.DeepEqual(got, wantExit) {
		t.Fatalf("exit_portal = %#v (%T), want %v", out["exit_portal"], out["exit_portal"], wantExit)
	}

	// Missing Age still emits int64(0).
	defaultOut := translateBlockEntityNBT("minecraft:end_gateway", map[string]any{"id": "EndGateway"})
	if got, ok := defaultOut["Age"].(int64); !ok || got != 0 {
		t.Fatalf("default Age = %#v (%T), want int64(0)", defaultOut["Age"], defaultOut["Age"])
	}

	// Wire round-trip via PlayS2CBlockEntityDataPacket.
	s, cap := newRawCapturingSession(t, decodeRespawnOrBlockEvent)
	typeID, _, _, ok := s.table().ResolveBlockEntityType("minecraft:end_gateway")
	if !ok {
		t.Fatalf("ResolveBlockEntityType(minecraft:end_gateway) failed")
	}
	pk := &v777.PlayS2CBlockEntityDataPacket{
		Pos:    java.Position{X: 12, Y: 75, Z: -4},
		TypeID: typeID,
		Tag:    out,
	}
	var w java.Writer
	pk.Encode(&w)
	if w.Err() != nil {
		t.Fatalf("encode PlayS2CBlockEntityDataPacket: %v", w.Err())
	}
	var decoded v777.PlayS2CBlockEntityDataPacket
	r := java.NewReader(w.B)
	decoded.Decode(r)
	if r.Err() != nil {
		t.Fatalf("decode PlayS2CBlockEntityDataPacket: %v", r.Err())
	}
	tag, ok := decoded.Tag.(map[string]any)
	if !ok {
		t.Fatalf("decoded Tag = %T, want map[string]any", decoded.Tag)
	}
	if got, ok := tag["Age"].(int64); !ok || got != largeAge {
		t.Fatalf("round-tripped Age = %#v (%T), want %d", tag["Age"], tag["Age"], largeAge)
	}
	if got, ok := tag["ExactTeleport"].(byte); !ok || got != 1 {
		t.Fatalf("round-tripped ExactTeleport = %#v (%T), want 1", tag["ExactTeleport"], tag["ExactTeleport"])
	}
	if got, ok := tag["exit_portal"].([]int32); !ok || !reflect.DeepEqual(got, wantExit) {
		t.Fatalf("round-tripped exit_portal = %#v (%T), want %v", tag["exit_portal"], tag["exit_portal"], wantExit)
	}

	// ViewBlockAction(pos, block.EndGatewayCooldownAction{})
	pos := cube.Pos{96, 75, 0}
	s.ViewBlockAction(pos, block.EndGatewayCooldownAction{})
	wantBlockID, _, _, _ := s.table().ResolveBlock("minecraft:end_gateway")
	pkts := cap.drain()
	var gotEv *v777.PlayS2CBlockEventPacket
	for _, p := range pkts {
		if ev, ok := p.(*v777.PlayS2CBlockEventPacket); ok {
			gotEv = ev
		}
	}
	if gotEv == nil {
		t.Fatalf("missing PlayS2CBlockEventPacket for EndGatewayCooldownAction")
	}
	if gotEv.Pos != (java.Position{X: 96, Y: 75, Z: 0}) || gotEv.B0 != 1 || gotEv.B1 != 0 || gotEv.BlockID != wantBlockID {
		t.Fatalf("got BlockEvent %+v, want Pos={96 75 0} B0=1 B1=0 BlockID=%d", gotEv, wantBlockID)
	}
}
