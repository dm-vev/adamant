package session

import (
	"net"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

type fakeLivingEntity struct {
	handle *world.EntityHandle
}

func (f *fakeLivingEntity) Close() error                                     { return nil }
func (f *fakeLivingEntity) H() *world.EntityHandle                           { return f.handle }
func (f *fakeLivingEntity) Position() mgl64.Vec3                             { return mgl64.Vec3{1, 64, 2} }
func (f *fakeLivingEntity) Rotation() cube.Rotation                          { return cube.Rotation{90, 15} }
func (f *fakeLivingEntity) Health() float64                                  { return 14.5 }
func (f *fakeLivingEntity) MaxHealth() float64                               { return 20 }
func (f *fakeLivingEntity) SetMaxHealth(float64)                             {}
func (f *fakeLivingEntity) Dead() bool                                       { return false }
func (f *fakeLivingEntity) Hurt(float64, world.DamageSource) (float64, bool) { return 0, false }
func (f *fakeLivingEntity) Heal(float64, world.HealingSource) float64        { return 0 }
func (f *fakeLivingEntity) KnockBack(mgl64.Vec3, float64, float64)           {}
func (f *fakeLivingEntity) Velocity() mgl64.Vec3                             { return mgl64.Vec3{} }
func (f *fakeLivingEntity) SetVelocity(mgl64.Vec3)                           {}
func (f *fakeLivingEntity) AddEffect(effect.Effect)                          {}
func (f *fakeLivingEntity) RemoveEffect(effect.Type)                         {}
func (f *fakeLivingEntity) Effects() []effect.Effect {
	return []effect.Effect{effect.New(effect.Speed, 1, 10*time.Second)}
}
func (f *fakeLivingEntity) Speed() float64                { return 0.1 }
func (f *fakeLivingEntity) SetSpeed(float64)              {}
func (f *fakeLivingEntity) Sneaking() bool                { return true }
func (f *fakeLivingEntity) Sprinting() bool               { return false }
func (f *fakeLivingEntity) NameTag() string               { return "Guardian" }
func (f *fakeLivingEntity) AlwaysShowNameTag() bool       { return true }
func (f *fakeLivingEntity) OnFireDuration() time.Duration { return time.Second }

func TestEntityMetaRoundTripAndSerializerIDs(t *testing.T) {
	s := newTestSession(t)
	h := newFakeHandle("minecraft:player", mgl64.Vec3{})
	e := &fakeLivingEntity{handle: h}
	entries := s.buildEntityMetadata(e)

	find := func(idx uint8) v777.EntityDataEntry {
		for _, entry := range entries {
			if entry.Index == idx {
				return entry
			}
		}
		t.Fatalf("missing metadata index %d", idx)
		return v777.EntityDataEntry{}
	}

	if e0 := find(0); e0.Serializer != v777.SerByte || e0.Value.(byte)&(0x01|0x02) != (0x01|0x02) {
		t.Fatalf("index 0 = %+v", e0)
	}
	if e6 := find(6); e6.Serializer != v777.SerPose || e6.Value.(int32) != v777.PoseCrouching {
		t.Fatalf("index 6 pose = %+v", e6)
	}
	if e9 := find(9); e9.Serializer != v777.SerFloat || e9.Value.(float32) != 14.5 {
		t.Fatalf("index 9 health = %+v", e9)
	}
	if e10 := find(10); e10.Serializer != v777.SerParticles || len(e10.Value.([]v777.ParticleOptions)) != 1 {
		t.Fatalf("index 10 particles = %+v", e10)
	}
	if e15 := find(15); e15.Serializer != v777.SerHumanoidArm || e15.Value.(int32) != v777.ArmRight {
		t.Fatalf("index 15 main hand = %+v", e15)
	}
	if e16 := find(16); e16.Serializer != v777.SerByte || e16.Value.(byte) != 0x7F {
		t.Fatalf("index 16 skin parts = %+v", e16)
	}

	pk := &v777.PlayS2CSetEntityDataPacket{EntityID: 42, Items: entries}
	var w java.Writer
	pk.Encode(&w)
	if w.Err() != nil {
		t.Fatalf("encode entity data: %v", w.Err())
	}
	r := java.NewReader(w.B)
	var dec v777.PlayS2CSetEntityDataPacket
	dec.Decode(r)
	if r.Err() != nil {
		t.Fatalf("decode entity data: %v", r.Err())
	}
	if len(dec.Items) != len(entries) {
		t.Fatalf("decoded items = %d, want %d", len(dec.Items), len(entries))
	}
}

func TestEntityMetaItemAndMovementPackets(t *testing.T) {
	s, pkts := newCapturingSession(t)
	itemHandle := entity.NewItem(world.EntitySpawnOpts{Position: mgl64.Vec3{10, 65, 10}}, item.NewStack(item.Diamond{}, 3))
	// Verify CanonicalEntityTypeID resolves xp_orb -> experience_orb.
	if got := world.CanonicalEntityTypeID("minecraft:xp_orb"); got != "minecraft:experience_orb" {
		t.Fatalf("CanonicalEntityTypeID(xp_orb) = %q", got)
	}
	if itemHandle == nil {
		t.Fatalf("nil item handle")
	}

	// Test ViewEntityMovement: delta <= 8 blocks -> MoveEntityPos / MoveEntityPosRot, > 8 -> EntityPositionSync.
	otherHandle := newFakeHandle("minecraft:zombie", mgl64.Vec3{0, 64, 0})
	other := &fakeLivingEntity{handle: otherHandle}
	s.ViewEntity(other)
	pkts.drain()

	s.ViewEntityMovement(other, mgl64.Vec3{2, 64, 2}, other.Rotation(), true)
	got := pkts.drain()
	if len(got) == 0 || got[0].ID() != v777.PlayS2CMoveEntityPos {
		t.Fatalf("expected PlayS2CMoveEntityPos for pos-only small delta, got %#v", got)
	}

	s.ViewEntityMovement(other, mgl64.Vec3{3, 64, 3}, cube.Rotation{95, 10}, true)
	got = pkts.drain()
	if len(got) == 0 || got[0].ID() != v777.PlayS2CMoveEntityPosRot {
		t.Fatalf("expected PlayS2CMoveEntityPosRot for pos+rot small delta, got %#v", got)
	}

	s.ViewEntityMovement(other, mgl64.Vec3{20, 64, 20}, other.Rotation(), false)
	got = pkts.drain()
	if len(got) == 0 || got[0].ID() != v777.PlayS2CEntityPositionSync {
		t.Fatalf("expected PlayS2CEntityPositionSync for >8 block delta, got %#v", got)
	}
}

func TestPlayerListJavaAndCrossPlayRoster(t *testing.T) {
	viewer, pkts := newCapturingSession(t)

	// Java *Session entry with signed skin properties and entity handle UUID.
	javaUUID := uuid.New()
	javaPeer := newTestSession(t)
	javaPeer.identity = client.Identity{Name: "JavaAlice", UUID: javaUUID}
	javaPeer.properties = []v777.ProfileProperty{{
		Name:      "textures",
		Value:     "base64tex",
		Signature: java.Some("sig123"),
	}}
	javaListed := client.Listed{
		Identity: javaPeer.identity,
		Handle:   newFakeHandle("minecraft:player", mgl64.Vec3{}),
		Client:   javaPeer,
	}
	viewer.ListPlayer(javaListed)

	// Non-Java (Bedrock) entry with no UUID -> synthesizes deterministic offline UUID.
	bedrockListed := client.Listed{
		Identity: client.Identity{Name: "BedrockBob"},
	}
	viewer.ListPlayer(bedrockListed)

	got := pkts.drain()
	if len(got) != 2 {
		t.Fatalf("expected 2 PlayerInfoUpdate packets, got %d", len(got))
	}
	upJava := got[0].(*v777.PlayS2CPlayerInfoUpdatePacket)
	if len(upJava.Entries) != 1 || upJava.Entries[0].Name != "JavaAlice" || !upJava.Entries[0].Listed {
		t.Fatalf("unexpected Java entry: %+v", upJava.Entries)
	}
	if len(upJava.Entries[0].Properties) != 1 || upJava.Entries[0].Properties[0].Name != "textures" {
		t.Fatalf("expected Java skin property preserved, got %+v", upJava.Entries[0].Properties)
	}

	upBedrock := got[1].(*v777.PlayS2CPlayerInfoUpdatePacket)
	wantOffline := offlinePlayerUUID("BedrockBob")
	if len(upBedrock.Entries) != 1 || upBedrock.Entries[0].ProfileID != wantOffline || !upBedrock.Entries[0].Listed {
		t.Fatalf("unexpected Bedrock cross-play entry: %+v, want uuid=%s", upBedrock.Entries, wantOffline)
	}

	viewer.UnlistPlayer(bedrockListed)
	rem := pkts.drain()
	if len(rem) != 1 {
		t.Fatalf("expected PlayerInfoRemove, got %#v", rem)
	}
	remPk := rem[0].(*v777.PlayS2CPlayerInfoRemovePacket)
	if len(remPk.ProfileIDs) != 1 || remPk.ProfileIDs[0] != [16]byte(wantOffline) {
		t.Fatalf("unlist ProfileIDs = %v, want %v", remPk.ProfileIDs, wantOffline)
	}
}

func TestEntityMetadata775SerializerClampAndEntityFallbacks(t *testing.T) {
	p775, _ := versions.ByNumber(775)
	s, _ := newCapturingSession(t)
	s.proto = p775
	s.data = p775.Table()
	s.wireCodec = p775.Wire

	h := newFakeHandle("minecraft:player", mgl64.Vec3{})
	e := &fakeLivingEntity{handle: h}
	entries := s.buildEntityMetadata(e)
	for _, entry := range entries {
		if entry.Serializer >= v777.SerDyeColor {
			t.Fatalf("emitted unsupported 775 serializer %d in %+v", entry.Serializer, entry)
		}
	}
	filtered := filterEntitySerializers(p775.Table(), []v777.EntityDataEntry{
		{Index: 0, Serializer: v777.SerByte, Value: byte(1)},
		{Index: 21, Serializer: v777.SerDyeColor, Value: int32(0)},
	})
	if len(filtered) != 1 || filtered[0].Serializer != v777.SerByte {
		t.Fatalf("filterEntitySerializers = %+v", filtered)
	}

	t775, _ := javadata.ForProtocol(775)
	if id, fallback, used, ok := t775.ResolveEntityType("minecraft:sulfur_cube"); !ok || !used || fallback != "minecraft:slime" || id < 0 {
		t.Fatalf("ResolveEntityType(sulfur_cube) = (%d, %q, %v, %v)", id, fallback, used, ok)
	}
}

func TestViewEntityActionAndWake(t *testing.T) {
	for _, protoNum := range []int32{775, 777} {
		srvConn, cliConn := net.Pipe()
		sConn := java.NewConn(srvConn)
		cConn := java.NewConn(cliConn)
		p, ok := versions.ByNumber(protoNum)
		if !ok {
			t.Fatalf("missing proto %d", protoNum)
		}
		s := New(sConn, Config{MaxChunkRadius: 8}, Options{
			Protocol: versions.Model(),
			Identity: client.Identity{Name: "Viewer", UUID: uuid.New()},
		})
		s.proto = p
		s.data = p.Table()
		s.wireCodec = p.Wire

		type rawPkt struct {
			id   int32
			body []byte
		}
		gotCh := make(chan rawPkt, 16)
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				id, body, err := cConn.ReadPacket()
				if err != nil {
					return
				}
				if id == v777.PlayS2CAnimate || id == v777.PlayS2CSwingAnimation {
					gotCh <- rawPkt{id: id, body: body}
				}
			}
		}()

		h := newFakeHandle("minecraft:player", mgl64.Vec3{1, 64, 1})
		e := &fakeLivingEntity{handle: h}
		s.ViewEntity(e)
		s.ViewEntityAction(e, entity.SwingArmAction{})
		s.ViewEntityAction(e, entity.CriticalHitAction{})
		s.ViewEntityAction(e, entity.EnchantedHitAction{})
		s.ViewEntityWake(e)

		var got []rawPkt
		for len(got) < 4 {
			select {
			case rp := <-gotCh:
				got = append(got, rp)
			case <-time.After(2 * time.Second):
				t.Fatalf("proto %d timed out waiting for animation packets (got %d)", protoNum, len(got))
			}
		}

		s.CloseConnection()
		_ = cConn.Close()
		<-done
		s.clearTrackedPositions()

		if protoNum == 777 {
			if got[0].id != v777.PlayS2CSwingAnimation {
				t.Fatalf("777 swing wire id = 0x%02X, want 0x%02X", got[0].id, v777.PlayS2CSwingAnimation)
			}
			var sw v777.PlayS2CSwingAnimationPacket
			r := java.NewReader(got[0].body)
			sw.Decode(r)
			if r.Err() != nil || r.Len() != 0 || sw.Hand != v777.HandMain || sw.SwingTypeID != 1 || sw.Duration != 6 {
				t.Fatalf("777 swing decoded = %+v err=%v rem=%d", sw, r.Err(), r.Len())
			}
			wantActions := []uint8{1, 2, 0}
			for i, wantAct := range wantActions {
				if got[i+1].id != v777.PlayS2CAnimate {
					t.Fatalf("777 animate[%d] wire id = 0x%02X", i+1, got[i+1].id)
				}
				var an v777.PlayS2CAnimatePacket
				r := java.NewReader(got[i+1].body)
				an.Decode(r)
				if r.Err() != nil || r.Len() != 0 || an.Action != wantAct {
					t.Fatalf("777 animate[%d] action = %d (want %d) err=%v rem=%d", i+1, an.Action, wantAct, r.Err(), r.Len())
				}
			}
		} else {
			wantActions := []uint8{0, 4, 5, 2}
			for i, wantAct := range wantActions {
				if got[i].id != v777.PlayS2CAnimate {
					t.Fatalf("775 animate[%d] wire id = 0x%02X, want 0x%02X", i, got[i].id, v777.PlayS2CAnimate)
				}
				var an v777.PlayS2CAnimatePacket
				r := java.NewReader(got[i].body)
				an.Decode(r)
				if r.Err() != nil || r.Len() != 0 || an.Action != wantAct {
					t.Fatalf("775 animate[%d] action = %d (want %d) err=%v rem=%d", i, an.Action, wantAct, r.Err(), r.Len())
				}
			}
		}
	}
}
