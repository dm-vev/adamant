package session

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func decodeRespawnOrGameEvent(id int32, body []byte) v777.Packet {
	var pk v777.Packet
	switch id {
	case v777.PlayS2CRespawn:
		pk = new(v777.PlayS2CRespawnPacket)
	case v777.PlayS2CGameEvent:
		pk = new(v777.PlayS2CGameEventPacket)
	case v777.PlayS2CUpdateAttributes:
		pk = new(v777.PlayS2CUpdateAttributesPacket)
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

type testAliveControllable struct {
	testPosControllable
	dead bool
}

func (c *testAliveControllable) Dead() bool                           { return c.dead }
func (c *testAliveControllable) Flying() bool                         { return false }
func (c *testAliveControllable) FlightSpeed() float64                 { return 0.05 }
func (c *testAliveControllable) Speed() float64                       { return 0.1 }
func (c *testAliveControllable) Health() float64                      { return 20 }
func (c *testAliveControllable) MaxHealth() float64                   { return 20 }
func (c *testAliveControllable) Absorption() float64                  { return 0 }
func (c *testAliveControllable) ExperienceProgress() float64          { return 0 }
func (c *testAliveControllable) Effects() []effect.Effect             { return nil }
func (c *testAliveControllable) Invisible() bool                      { return false }
func (c *testAliveControllable) OnFireDuration() time.Duration        { return 0 }
func (c *testAliveControllable) Scale() float64                       { return 1 }
func (c *testAliveControllable) Breathing() bool                      { return true }
func (c *testAliveControllable) HeldItems() (item.Stack, item.Stack)  { return item.Stack{}, item.Stack{} }
func (c *testAliveControllable) AirSupply() time.Duration             { return 15 * time.Second }
func (c *testAliveControllable) MaxAirSupply() time.Duration          { return 15 * time.Second }
func (c *testAliveControllable) UsingItem() bool                      { return false }
func (c *testAliveControllable) OnGround() bool                       { return true }
func (c *testAliveControllable) FallDistance() float64                { return 0 }
func (c *testAliveControllable) Velocity() mgl64.Vec3                 { return mgl64.Vec3{} }
func (c *testAliveControllable) FireProof() bool                      { return false }

func TestBugs28122DragonDeathNoEvent(t *testing.T) {
	w := world.Config{Dim: world.End}.New()
	defer w.Close()

	s, cap := newCapturingSession(t)
	var dragonID, pigID int32
	<-w.Exec(func(tx *world.Tx) {
		dragon := tx.AddEntity(entity.NewEnderDragon(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 80, 0}}))
		dragonID = s.allocateEntityID(dragon.H())
		s.ViewEntityAction(dragon, entity.DragonDeathAction{})

		pig := tx.AddEntity(entity.NewPig(world.EntitySpawnOpts{Position: mgl64.Vec3{8, 80, 0}}))
		pigID = s.allocateEntityID(pig.H())
		s.ViewEntityAction(pig, entity.DeathAction{})
	})

	pkts := cap.drain()
	var gotPose, gotHealth, gotPhase, gotDragonEvent, gotPigEvent bool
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
				gotDragonEvent = true
			}
			if p.EntityID == pigID && p.EventID == 3 {
				gotPigEvent = true
			}
		}
	}
	if !gotPose || !gotHealth || !gotPhase {
		t.Fatalf("DragonDeathAction metadata missing PoseDying=%v Health=0=%v Phase9=%v", gotPose, gotHealth, gotPhase)
	}
	if gotDragonEvent {
		t.Fatalf("DragonDeathAction must not emit PlayS2CEntityEventPacket{EventID: 3}")
	}
	if !gotPigEvent {
		t.Fatalf("DeathAction for pig must still emit PlayS2CEntityEventPacket{EventID: 3}")
	}
}

func TestBugs28122EndCreditsOnExitAndRespawnResync(t *testing.T) {
	endW := world.Config{Dim: world.End}.New()
	defer endW.Close()
	overW := world.Config{Dim: world.Overworld}.New()
	defer overW.Close()

	s, cap := newRawCapturingSession(t, decodeRespawnOrGameEvent)
	pos := mgl64.Vec3{10.5, 64, -3.25}
	var c *testAliveControllable

	<-endW.Exec(func(tx *world.Tx) {
		e := tx.AddEntity(entity.NewPig(world.EntitySpawnOpts{Position: pos}))
		c = &testAliveControllable{
			testPosControllable: testPosControllable{
				stubControllable: stubControllable{s: s, handle: e.H()},
				pos:              pos,
			},
		}
		s.ent = e.H()
		s.entityMu.Lock()
		s.entities[selfEntityID] = e.H()
		s.entityRuntimeIDs[e.H()] = selfEntityID
		s.entityMu.Unlock()
		s.initChunkLoader(tx, pos)
		s.dimMu.Lock()
		s.dim = world.End
		s.dimMu.Unlock()
	})

	// First exit from End -> Overworld: credits must trigger AFTER respawn.
	<-overW.Exec(func(tx *world.Tx) {
		s.switchWorldDimension(tx, overW, c)
	})
	pkts := cap.drain()
	respawnIdx, creditsIdx := -1, -1
	for i, pk := range pkts {
		switch p := pk.(type) {
		case *v777.PlayS2CRespawnPacket:
			if respawnIdx < 0 {
				respawnIdx = i
			}
		case *v777.PlayS2CGameEventPacket:
			if p.Event == v777.GameEventWinGame && p.Param == 1 {
				creditsIdx = i
			}
		}
	}
	if respawnIdx < 0 {
		t.Fatalf("missing PlayS2CRespawnPacket on first End exit")
	}
	if creditsIdx < 0 {
		t.Fatalf("missing PlayS2CGameEventPacket{GameEventWinGame, 1} on first End exit")
	}
	if creditsIdx <= respawnIdx {
		t.Fatalf("credits packet index %d must be after respawn packet index %d", creditsIdx, respawnIdx)
	}
	if !s.extras().showingCredits.Load() || !s.extras().seenCredits.Load() {
		t.Fatalf("expected showingCredits=true and seenCredits=true after first End exit")
	}

	// Client sends PerformRespawn while alive: clears showingCredits and resyncs player.
	<-overW.Exec(func(tx *world.Tx) {
		if err := s.handleClientCommand(&v777.PlayC2SClientCommandPacket{Action: v777.ClientCmdPerformRespawn}, tx, c); err != nil {
			t.Fatalf("handleClientCommand: %v", err)
		}
	})
	if s.extras().showingCredits.Load() {
		t.Fatalf("showingCredits should be cleared after ClientCmdPerformRespawn")
	}
	resyncPkts := cap.drain()
	var gotTeleport, gotPermEvent, gotAttrs, gotInv bool
	for _, pk := range resyncPkts {
		switch p := pk.(type) {
		case *v777.PlayS2CPlayerPositionPacket:
			gotTeleport = true
		case *v777.PlayS2CEntityEventPacket:
			if p.EntityID == selfEntityID && p.EventID >= 24 && p.EventID <= 28 {
				gotPermEvent = true
			}
		case *v777.PlayS2CUpdateAttributesPacket:
			gotAttrs = true
		case *v777.PlayS2CContainerSetContentPacket:
			gotInv = true
		}
	}
	if !gotTeleport || !gotPermEvent || !gotAttrs || !gotInv {
		t.Fatalf("resync packets missing teleport=%v perms=%v attrs=%v inv=%v",
			gotTeleport, gotPermEvent, gotAttrs, gotInv)
	}

	// Return to End and exit again: credits must NOT re-show.
	<-endW.Exec(func(tx *world.Tx) {
		s.switchWorldDimension(tx, endW, c)
	})
	cap.drain()
	<-overW.Exec(func(tx *world.Tx) {
		s.switchWorldDimension(tx, overW, c)
		s.closeChunkLoader(tx)
	})
	secondPkts := cap.drain()
	for _, pk := range secondPkts {
		if p, ok := pk.(*v777.PlayS2CGameEventPacket); ok && p.Event == v777.GameEventWinGame {
			t.Fatalf("credits packet must not be sent on second End exit: %+v", p)
		}
	}
	if s.extras().showingCredits.Load() {
		t.Fatalf("showingCredits must stay false on second End exit")
	}
}

func TestBugs28122MobSpawnerNBT(t *testing.T) {
	raw := map[string]any{
		"id":                  "MobSpawner",
		"EntityIdentifier":    "minecraft:silverfish",
		"Delay":               int32(20),
		"MinSpawnDelay":       int16(200),
		"MaxSpawnDelay":       int64(800),
		"SpawnCount":          int32(4),
		"MaxNearbyEntities":   int16(6),
		"RequiredPlayerRange": int32(16),
		"SpawnRange":          int64(4),
	}
	out := translateBlockEntityNBT("minecraft:mob_spawner", raw)
	spawnData, ok := out["SpawnData"].(map[string]any)
	if !ok {
		t.Fatalf("SpawnData = %#v (%T), want map[string]any", out["SpawnData"], out["SpawnData"])
	}
	entMap, ok := spawnData["entity"].(map[string]any)
	if !ok || entMap["id"] != "minecraft:silverfish" {
		t.Fatalf("SpawnData.entity = %#v, want id=minecraft:silverfish", spawnData["entity"])
	}
	wantShorts := map[string]int16{
		"Delay":               20,
		"MinSpawnDelay":       200,
		"MaxSpawnDelay":       800,
		"SpawnCount":          4,
		"MaxNearbyEntities":   6,
		"RequiredPlayerRange": 16,
		"SpawnRange":          4,
	}
	for key, want := range wantShorts {
		if got, ok := out[key].(int16); !ok || got != want {
			t.Fatalf("%s = %#v (%T), want int16(%d)", key, out[key], out[key], want)
		}
	}

	// Unprefixed EntityIdentifier should get minecraft: prefix.
	unprefixed := translateBlockEntityNBT("minecraft:mob_spawner", map[string]any{
		"EntityIdentifier": "zombie",
	})
	if sd, ok := unprefixed["SpawnData"].(map[string]any); !ok {
		t.Fatalf("unprefixed SpawnData = %#v", unprefixed["SpawnData"])
	} else if em, ok := sd["entity"].(map[string]any); !ok || em["id"] != "minecraft:zombie" {
		t.Fatalf("unprefixed SpawnData.entity = %#v, want id=minecraft:zombie", sd["entity"])
	}

	// Round-trip through PlayS2CBlockEntityDataPacket.
	s, _ := newRawCapturingSession(t, nil)
	typeID, _, _, ok := s.table().ResolveBlockEntityType("minecraft:mob_spawner")
	if !ok {
		t.Fatalf("ResolveBlockEntityType(minecraft:mob_spawner) failed")
	}
	pk := &v777.PlayS2CBlockEntityDataPacket{
		Pos:    java.Position{X: 3, Y: 40, Z: -7},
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
	sd, ok := tag["SpawnData"].(map[string]any)
	if !ok {
		t.Fatalf("round-tripped SpawnData = %#v (%T), want map[string]any", tag["SpawnData"], tag["SpawnData"])
	}
	em, ok := sd["entity"].(map[string]any)
	if !ok || em["id"] != "minecraft:silverfish" {
		t.Fatalf("round-tripped SpawnData.entity = %#v, want id=minecraft:silverfish", sd["entity"])
	}
	for key, want := range wantShorts {
		if got, ok := tag[key].(int16); !ok || got != want {
			t.Fatalf("round-tripped %s = %#v (%T), want int16(%d)", key, tag[key], tag[key], want)
		}
	}
}
