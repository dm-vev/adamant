package block

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/dm-vev/adamant/internal/testfixture"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestHoneyContactMatchesExecutedClient(t *testing.T) {
	t.Parallel()
	data, err := testfixture.Read("testdata/bedrock_1_26_51_honey_contact.json")
	if err != nil {
		t.Fatal(err)
	}
	var native struct {
		Complete  bool
		Scenarios []struct {
			Origin, Velocity, Motion [3]float32
			Width                    float32
			Contacts                 []cube.Pos
			FallDistance             float32 `json:"fall_distance"`
			FallAfter                float32 `json:"fall_after"`
		}
	}
	if err := json.Unmarshal(data, &native); err != nil {
		t.Fatal(err)
	}
	if !native.Complete || len(native.Scenarios) != 10752 {
		t.Fatal("incomplete original-client honey contact fixture")
	}
	vec := func(p [3]float32) mgl64.Vec3 { return mgl64.Vec3{float64(p[0]), float64(p[1]), float64(p[2])} }
	for n, c := range native.Scenarios {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			velocity, fall := vec(c.Velocity), c.FallDistance
			for _, pos := range c.Contacts {
				var reset bool
				velocity, reset = honeyContactVelocity(pos, vec(c.Origin), velocity, float64(c.Width))
				if reset {
					fall = 0
				}
			}
			if velocity != vec(c.Motion) || fall != c.FallAfter {
				t.Errorf("velocity=%v fall=%g, original=%v %g", velocity, fall, vec(c.Motion), c.FallAfter)
			}
		})
	}
}

func TestHoneyBlockInterfacesAndFriction(t *testing.T) {
	t.Parallel()
	var honey any = HoneyBlock{}
	if _, ok := honey.(EntityInsider); !ok {
		t.Fatal("HoneyBlock does not implement EntityInsider")
	}
	frictional, ok := honey.(Frictional)
	if !ok {
		t.Fatal("HoneyBlock does not implement Frictional")
	}
	if got := frictional.Friction(); got != 0.8 {
		t.Fatalf("Friction() = %v, want 0.8", got)
	}
}

func TestHoneyStandingMatchesExecutedClient(t *testing.T) {
	t.Parallel()
	data, err := testfixture.Read("testdata/bedrock_1_26_51_honey_contact.json")
	if err != nil {
		t.Fatal(err)
	}
	var native struct {
		Complete bool
		Standing []struct {
			Velocity, Motion [3]float32
			Sneaking         bool
		}
	}
	if err := json.Unmarshal(data, &native); err != nil {
		t.Fatal(err)
	}
	if !native.Complete || len(native.Standing) != 144 {
		t.Fatal("incomplete original-client honey standing fixture")
	}
	for n, c := range native.Standing {
		v := mgl64.Vec3{float64(c.Velocity[0]), float64(c.Velocity[1]), float64(c.Velocity[2])}
		want := mgl64.Vec3{float64(c.Motion[0]), float64(c.Motion[1]), float64(c.Motion[2])}
		if got := honeyStandVelocity(v, c.Sneaking); got != want {
			t.Errorf("case %d: velocity=%v, original=%v", n, got, want)
		}
	}
}

type honeyTestEntityConfig struct{}

func (honeyTestEntityConfig) Apply(*world.EntityData) {}

type honeyTestEntityType struct{}

func (honeyTestEntityType) Open(_ *world.Tx, h *world.EntityHandle, _ *world.EntityData) world.Entity {
	return &honeyTestEntity{handle: h}
}
func (honeyTestEntityType) EncodeEntity() string                   { return "test:honey_entity" }
func (honeyTestEntityType) BBox(world.Entity) cube.BBox            { return cube.Box(-0.3, 0, -0.3, 0.3, 1.8, 0.3) }
func (honeyTestEntityType) DecodeNBT(map[string]any, *world.EntityData) {}
func (honeyTestEntityType) EncodeNBT(*world.EntityData) map[string]any  { return nil }
func (honeyTestEntityType) NetworkOffset() float64                 { return 0 }
func (honeyTestEntityType) CollisionWidth() float64                { return 0.6 }

type honeyTestEntity struct {
	handle        *world.EntityHandle
	pos           mgl64.Vec3
	vel           mgl64.Vec3
	setVelCalls   int
	resetFallCall int
}

func (e *honeyTestEntity) Close() error            { return nil }
func (e *honeyTestEntity) H() *world.EntityHandle  { return e.handle }
func (e *honeyTestEntity) Position() mgl64.Vec3    { return e.pos }
func (e *honeyTestEntity) Rotation() cube.Rotation { return cube.Rotation{} }
func (e *honeyTestEntity) Velocity() mgl64.Vec3    { return e.vel }
func (e *honeyTestEntity) SetVelocity(v mgl64.Vec3) {
	e.vel = v
	e.setVelCalls++
}
func (e *honeyTestEntity) ResetFallDistance() { e.resetFallCall++ }

type honeyTestPlayer struct {
	*honeyTestEntity
}

func (honeyTestPlayer) GameMode() world.GameMode { return world.GameModeSurvival }

func TestHoneyBlockSkipsPlayerVelocity(t *testing.T) {
	t.Parallel()
	honey := HoneyBlock{}
	blockPos := cube.Pos{0, 64, 0}
	// Sliding down the side face of the honey block: |dx| = 0.74 > 0.73125, y <= 64.9375, vel.Y < 0.
	slidePos := mgl64.Vec3{1.24, 64.5, 0.5}
	// Standing centered on top of a Java honey block: feet at Y + 0.9375, |dx| = 0.
	standPos := mgl64.Vec3{0.5, 64.9375, 0.5}
	initVel := mgl64.Vec3{0.2, -0.5, 0.0}

	h := world.EntitySpawnOpts{}.New(honeyTestEntityType{}, honeyTestEntityConfig{})

	// Player sliding on honey wall: no SetVelocity, DOES reset fall distance.
	playerBase := &honeyTestEntity{handle: h, pos: slidePos, vel: initVel}
	pl := honeyTestPlayer{honeyTestEntity: playerBase}
	honey.EntityStepOn(blockPos, nil, pl)
	if playerBase.setVelCalls != 0 || playerBase.vel != initVel {
		t.Fatalf("EntityStepOn mutated player velocity: calls=%d vel=%v", playerBase.setVelCalls, playerBase.vel)
	}
	honey.EntityInside(blockPos, nil, pl)
	if playerBase.setVelCalls != 0 || playerBase.vel != initVel {
		t.Fatalf("EntityInside mutated player velocity: calls=%d vel=%v", playerBase.setVelCalls, playerBase.vel)
	}
	if playerBase.resetFallCall != 1 {
		t.Fatalf("EntityInside sliding player resetFallCall=%d, want 1", playerBase.resetFallCall)
	}

	// Player standing on top of honey block: no SetVelocity, NO fall reset.
	playerStandBase := &honeyTestEntity{handle: h, pos: standPos, vel: mgl64.Vec3{0.2, 0, 0}}
	plStand := honeyTestPlayer{honeyTestEntity: playerStandBase}
	honey.EntityInside(blockPos, nil, plStand)
	if playerStandBase.setVelCalls != 0 {
		t.Fatalf("EntityInside mutated standing player velocity: calls=%d", playerStandBase.setVelCalls)
	}
	if playerStandBase.resetFallCall != 0 {
		t.Fatalf("EntityInside falsely reset fall distance while standing on top: calls=%d", playerStandBase.resetFallCall)
	}

	// Non-player entity: BOTH EntityStepOn and EntityInside damp velocity, and sliding resets fall distance.
	mob := &honeyTestEntity{handle: h, pos: slidePos, vel: initVel}
	honey.EntityStepOn(blockPos, nil, mob)
	if mob.setVelCalls != 1 {
		t.Fatalf("EntityStepOn non-player setVelCalls=%d, want 1", mob.setVelCalls)
	}
	afterStep := mob.vel
	if afterStep[0] >= initVel[0] {
		t.Fatalf("EntityStepOn did not damp non-player X velocity: before=%v after=%v", initVel, afterStep)
	}
	mob.vel = initVel
	honey.EntityInside(blockPos, nil, mob)
	if mob.setVelCalls != 2 {
		t.Fatalf("EntityInside non-player setVelCalls=%d, want 2", mob.setVelCalls)
	}
	if mob.vel == initVel {
		t.Fatalf("EntityInside did not damp non-player velocity: %v", mob.vel)
	}
	if mob.resetFallCall != 1 {
		t.Fatalf("EntityInside non-player resetFallCall=%d, want 1", mob.resetFallCall)
	}
}
