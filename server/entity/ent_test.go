package entity

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestCoreEntTick(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer func() { _ = w.Close() }()
	mustDo(t, w, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}}
		h := opts.New(testMovingEntType{}, testMoveConfig{})
		e := tx.AddEntity(h).(*Ent)
		tc := e.portalTravelComputer()
		e.data.FireDuration = time.Second / 10
		e.data.Vel = mgl64.Vec3{1, 2, 3}
		e.data.Riding = opts.New(testMovingEntType{}, testMoveConfig{})
		e.Tick(tx, 1)
		if e.Age() != time.Second/20 || e.OnFireDuration() != time.Second/20 || e.Velocity() != (mgl64.Vec3{}) || tc.deferred {
			t.Errorf("age=%v fire=%v velocity=%v deferred=%t", e.Age(), e.OnFireDuration(), e.Velocity(), tc.deferred)
		}
		e.data.Riding = nil
		tc.inside, tc.awaitingTravel = true, true
		e.Tick(tx, 2)
		if e.OnFireDuration() != 0 || tc.inside || !tc.awaitingTravel || tc.deferred {
			t.Error("contact must clear inside but keep the portal timer")
		}
		tc.deniedActive, tc.timedOut = true, true
		e.Tick(tx, 3)
		if tc.awaitingTravel || tc.timedOut || tc.deniedActive || tc.deferred {
			t.Error("missing portal contact did not reset the timers")
		}
		tc.pending = w
		e.Tick(tx, 4)
		if tc.pending != nil || tc.deferred || e.Age() != 3*time.Second/20 {
			t.Error("pending travel was skipped or advanced age")
		}
		e.data.Pos[1] = float64(tx.Range().Min() - 1)
		e.Tick(tx, 10)
		if !h.Closed() || tc.deferred || e.Age() != 3*time.Second/20 {
			t.Error("void removal left a live entity, deferred portal or extra tick")
		}
	})
}

func TestCoreEntNativeBinaryNBT(t *testing.T) {
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	defer func() { _ = w.Close() }()
	patch := binaryNBT(t, map[string]any{
		"NameTag": "", "CustomName": "old", "CustomNameVisible": byte(0), "Fire": int16(20),
		"Tags": []string{"from-root"}, "adamant:state": map[string]any{"Future": int32(7)},
	})
	var saved map[string]any
	mustDo(t, w, func(tx *world.Tx) {
		h := NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}})
		tx.AddEntity(h)
		if err := h.MergeNBT(tx, patch); err != nil {
			t.Error(err)
			return
		}
		entity, _ := h.Entity(tx)
		e := entity.(*Cow)
		if e.NameTag() != "old" || e.AlwaysShowNameTag() || e.OnFireDuration() != time.Second {
			t.Errorf("handle load gave name=%q visible=%t fire=%s", e.NameTag(), e.AlwaysShowNameTag(), e.OnFireDuration())
		}
		if tags := e.CommandTags(); len(tags) != 1 || tags[0] != "from-root" {
			t.Errorf("partial state hid root tags: %v", tags)
		}
		e.SetNameTag("")
		e.SetOnFire(2 * time.Second)
		saved = w.EntityNBT(h)
	})
	wire := binaryNBT(t, saved)
	if wire["NameTag"] != "" || wire["CustomName"] != nil || wire["CustomNameVisible"] != byte(0) || wire["Fire"] != int16(40) {
		t.Errorf("stale actor fields after save: name=%v custom=%v visible=%v fire=%v", wire["NameTag"], wire["CustomName"], wire["CustomNameVisible"], wire["Fire"])
	}
	if readNativeMobExtraState(wire)["Future"] != int32(7) || patch["CustomName"] != "old" || patch["Fire"] != int16(20) {
		t.Error("editing shared fields damaged the patch or its unknown extension")
	}
}

type emptyEntityConfig struct{}

func (emptyEntityConfig) Apply(*world.EntityData) {}

type testPlayerType struct{}

func (testPlayerType) EncodeEntity() string                        { return "minecraft:player" }
func (testPlayerType) BBox(world.Entity) cube.BBox                 { return cube.Box(-0.3, 0, -0.3, 0.3, 1.8, 0.3) }
func (testPlayerType) DecodeNBT(map[string]any, *world.EntityData) {}
func (testPlayerType) EncodeNBT(*world.EntityData) map[string]any  { return nil }
func (testPlayerType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return &Ent{tx: tx, handle: h, data: d}
}

type entityLinkEvent struct {
	vehicle  *world.EntityHandle
	rider    *world.EntityHandle
	linkType LinkType
	on       bool
}

type entityEventViewer struct {
	world.NopViewer
	links   []entityLinkEvent
	actions []world.EntityAction
}

func (v *entityEventViewer) ViewEntityLinkType(vehicle, rider *world.EntityHandle, linkType LinkType, on bool) {
	v.links = append(v.links, entityLinkEvent{vehicle: vehicle, rider: rider, linkType: linkType, on: on})
}

func (v *entityEventViewer) ViewEntityAction(_ world.Entity, a world.EntityAction) {
	v.actions = append(v.actions, a)
}

func (v *entityEventViewer) ViewEntityActionShared(_ world.Entity, a world.EntityAction, _ *world.Broadcast) {
	v.actions = append(v.actions, a)
}
