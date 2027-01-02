package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// TestEnderPearlFallDamageSetting follows ThrownEnderpearl.onHit: a player
// owner is teleported to where the pearl was when its tick began and takes
// 5 fall damage unless fall damage is off; other owners take none.
func TestEnderPearlFallDamageSetting(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })

	mustDo(t, w, func(tx *world.Tx) {
		target := enderPearlResult{pos: mgl64.Vec3{9, 9, 9}}
		for _, enabled := range []bool{false, true} {
			w.SetFallDamage(enabled)
			owner := tx.AddEntity(world.EntitySpawnOpts{}.New(enderPearlOwnerType{player: true}, enderPearlOwnerConfig{})).(*enderPearlOwner)
			pearl := tx.AddEntity(NewEnderPearl(world.EntitySpawnOpts{}, owner)).(*Ent)
			pearl.Behaviour().(*ProjectileBehaviour).oldPos = mgl64.Vec3{1, 2, 3}
			teleport(pearl, tx, target)

			want := 0.0
			if enabled {
				want = 5
			}
			if owner.state.damage != want {
				t.Fatalf("FallDamage(%v) pearl damage = %v, want %v", enabled, owner.state.damage, want)
			}
			if owner.Position() != (mgl64.Vec3{1, 2, 3}) {
				t.Fatalf("FallDamage(%v) owner position = %v, want 1 2 3", enabled, owner.Position())
			}
			if enabled {
				if _, ok := owner.state.source.(FallDamageSource); !ok {
					t.Fatalf("pearl damage source = %T, want entity.FallDamageSource", owner.state.source)
				}
			}
		}
	})
}

type enderPearlResult struct{ pos mgl64.Vec3 }

func (r enderPearlResult) BBox() cube.BBox      { return cube.BBox{} }
func (r enderPearlResult) Position() mgl64.Vec3 { return r.pos }
func (r enderPearlResult) Face() cube.Face      { return cube.FaceUp }

type enderPearlOwnerConfig struct{}

func (enderPearlOwnerConfig) Apply(data *world.EntityData) { data.Data = new(enderPearlOwnerState) }

type enderPearlOwnerType struct{ player bool }

func (enderPearlOwnerType) Open(_ *world.Tx, h *world.EntityHandle, data *world.EntityData) world.Entity {
	return &enderPearlOwner{h: h, data: data, state: data.Data.(*enderPearlOwnerState)}
}
func (t enderPearlOwnerType) EncodeEntity() string {
	if t.player {
		return "minecraft:player"
	}
	return "test:ender_pearl_owner"
}
func (enderPearlOwnerType) BBox(world.Entity) cube.BBox                 { return cube.BBox{} }
func (enderPearlOwnerType) DecodeNBT(map[string]any, *world.EntityData) {}
func (enderPearlOwnerType) EncodeNBT(*world.EntityData) map[string]any  { return nil }

type enderPearlOwner struct {
	h     *world.EntityHandle
	data  *world.EntityData
	state *enderPearlOwnerState
}

type enderPearlOwnerState struct {
	damage    float64
	source    world.DamageSource
	fallReset bool
}

func (e *enderPearlOwner) H() *world.EntityHandle                    { return e.h }
func (e *enderPearlOwner) Position() mgl64.Vec3                      { return e.data.Pos }
func (e *enderPearlOwner) Rotation() cube.Rotation                   { return e.data.Rot }
func (e *enderPearlOwner) Close() error                              { return nil }
func (e *enderPearlOwner) Teleport(pos mgl64.Vec3)                   { e.data.Pos = pos }
func (e *enderPearlOwner) ResetFallDistance()                        { e.state.fallReset = true }
func (e *enderPearlOwner) Health() float64                           { return 20 - e.state.damage }
func (e *enderPearlOwner) MaxHealth() float64                        { return 20 }
func (e *enderPearlOwner) SetMaxHealth(float64)                      {}
func (e *enderPearlOwner) Dead() bool                                { return false }
func (e *enderPearlOwner) Heal(float64, world.HealingSource) float64 { return 0 }
func (e *enderPearlOwner) Hurt(damage float64, src world.DamageSource) (float64, bool) {
	e.state.damage += damage
	e.state.source = src
	return damage, true
}
func (e *enderPearlOwner) KnockBack(mgl64.Vec3, float64, float64) {}
func (e *enderPearlOwner) Velocity() mgl64.Vec3                   { return e.data.Vel }
func (e *enderPearlOwner) SetVelocity(v mgl64.Vec3)               { e.data.Vel = v }
func (e *enderPearlOwner) AddEffect(effect.Effect)                {}
func (e *enderPearlOwner) RemoveEffect(effect.Type)               {}
func (e *enderPearlOwner) Effects() []effect.Effect               { return nil }
func (e *enderPearlOwner) Speed() float64                         { return 0 }
func (e *enderPearlOwner) SetSpeed(float64)                       {}

type pearlGatewayRecorder struct {
	world.NopViewer
	actions []cube.Pos
	sounds  []mgl64.Vec3
}

func (r *pearlGatewayRecorder) ViewBlockAction(pos cube.Pos, a world.BlockAction) {
	if _, ok := a.(block.EndGatewayCooldownAction); ok {
		r.actions = append(r.actions, pos)
	}
}

func (r *pearlGatewayRecorder) ViewSound(pos mgl64.Vec3, s world.Sound) {
	if _, ok := s.(sound.Teleport); ok {
		r.sounds = append(r.sounds, pos)
	}
}

func TestEnderPearlSweepsIntoEndGateway(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Dim: world.End}.New()
	t.Cleanup(func() { _ = w.Close() })

	gwPos := cube.Pos{0, 75, 0}
	exitPos := cube.Pos{10, 75, 0}
	rec := &pearlGatewayRecorder{}

	var owner *enderPearlOwner
	var pearl *Ent
	mustDo(t, w, func(tx *world.Tx) {
		l := world.NewLoader(1, w, rec)
		l.Move(tx, gwPos.Vec3())
		l.Load(tx, 9)

		gw := block.NewEndGateway().DecodeNBT(map[string]any{
			"ExitPortal":    map[string]any{"X": int32(exitPos.X()), "Y": int32(exitPos.Y()), "Z": int32(exitPos.Z())},
			"ExactTeleport": uint8(1),
		}).(block.EndGateway)
		tx.SetBlock(gwPos, gw, nil)
		tx.SetBlock(cube.Pos{0, 75, 1}, block.Bedrock{}, nil)

		owner = tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 75.5, -2.5}}.New(enderPearlOwnerType{player: true}, enderPearlOwnerConfig{})).(*enderPearlOwner)
		pearl = tx.AddEntity(NewEnderPearl(world.EntitySpawnOpts{
			Position: mgl64.Vec3{0.5, 75.5, -0.5},
			Velocity: mgl64.Vec3{0, 0, 1.5},
		}, owner)).(*Ent)
		pearl.Tick(tx, 1)
	})

	if !pearl.H().Closed() {
		t.Fatal("ender pearl was not closed after sweeping into EndGateway")
	}
	if owner.Position() != exitPos.Vec3Middle() {
		t.Fatalf("owner position = %v, want %v", owner.Position(), exitPos.Vec3Middle())
	}
	if !owner.state.fallReset {
		t.Fatal("owner fall distance was not reset")
	}
	if owner.state.damage != 0 {
		t.Fatalf("owner took %v damage (pearl hit bedrock instead of entering gateway)", owner.state.damage)
	}
	if len(rec.actions) != 1 || rec.actions[0] != gwPos {
		t.Fatalf("gateway cooldown actions = %v, want [%v]", rec.actions, gwPos)
	}
	if len(rec.sounds) != 1 || rec.sounds[0] != exitPos.Vec3Middle() {
		t.Fatalf("teleport sounds = %v, want [%v]", rec.sounds, exitPos.Vec3Middle())
	}
}

func TestEnderPearlSweepsIntoNetherPortal(t *testing.T) {
	t.Parallel()
	overworld, nether := portalWorlds(t)
	sourcePortal, targetPortal := cube.Pos{80, 64, 80}, cube.Pos{10, 64, 10}
	mustDo(t, overworld, func(tx *world.Tx) {
		buildActivePortal(tx, sourcePortal)
	})
	mustDo(t, nether, func(tx *world.Tx) {
		buildActivePortal(tx, targetPortal)
	})

	handle := NewEnderPearl(world.EntitySpawnOpts{
		Position: mgl64.Vec3{79.5, 65.5, 80.5},
		Velocity: mgl64.Vec3{1.5, 0, 0},
	}, nil)
	var closed, flagClose bool
	mustDo(t, overworld, func(tx *world.Tx) {
		pearl := tx.AddEntity(handle).(*Ent)
		pearl.Tick(tx, 1)
		closed = pearl.H().Closed()
		flagClose = pearl.Behaviour().(*ProjectileBehaviour).close
	})
	if closed || flagClose {
		t.Fatalf("pearl closed=%v flagClose=%v after entering Nether portal, want false, false", closed, flagClose)
	}
	waitForEntityWorld(t, handle, nether)
}

func TestEnderPearlSweepsIntoEndPortal(t *testing.T) {
	t.Parallel()
	var overworld, end *world.World
	overworld = world.Config{PortalDestination: func(dim world.Dimension) *world.World {
		if dim == world.End {
			return end
		}
		return nil
	}}.New()
	end = world.Config{Dim: world.End, PortalDestination: func(dim world.Dimension) *world.World {
		if dim == world.End {
			return overworld
		}
		return nil
	}}.New()
	t.Cleanup(func() {
		_ = overworld.Close()
		_ = end.Close()
	})

	mustDo(t, overworld, func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{0, 64, 0}, block.EndPortal{}, nil)
		tx.SetBlock(cube.Pos{0, 63, 0}, block.Bedrock{}, nil)
	})

	handle := NewEnderPearl(world.EntitySpawnOpts{
		Position: mgl64.Vec3{0.5, 65.0, 0.5},
		Velocity: mgl64.Vec3{0, -1.5, 0},
	}, nil)
	var closed, flagClose bool
	mustDo(t, overworld, func(tx *world.Tx) {
		pearl := tx.AddEntity(handle).(*Ent)
		pearl.Tick(tx, 1)
		closed = pearl.H().Closed()
		flagClose = pearl.Behaviour().(*ProjectileBehaviour).close
	})
	if closed || flagClose {
		t.Fatalf("pearl closed=%v flagClose=%v after sweeping into End portal, want false, false", closed, flagClose)
	}
	waitForEntityWorld(t, handle, end)
}

func (e *enderPearlOwner) TeleportToWorld(tx *world.Tx, dest *world.World, pos mgl64.Vec3) {
	transfer, ok := world.BeginTransfer(tx)
	if !ok {
		return
	}
	handle := transfer.Remove(tx, e)
	dest.Do(func(dtx *world.Tx) {
		moved := dtx.AddEntity(handle).(*enderPearlOwner)
		moved.Teleport(pos)
	})
}

func TestEnderPearlCrossDimensionOwnerTeleport(t *testing.T) {
	t.Parallel()
	overworld, nether := portalWorlds(t)
	dest := mgl64.Vec3{12.5, 65, 14.5}
	rec := &pearlGatewayRecorder{}

	ownerHandle := world.EntitySpawnOpts{Position: mgl64.Vec3{80.5, 64, 80.5}}.New(enderPearlOwnerType{player: true}, enderPearlOwnerConfig{})
	mustDo(t, overworld, func(tx *world.Tx) {
		tx.AddEntity(ownerHandle)
	})

	pearlHandle := world.EntitySpawnOpts{Position: dest}.New(EnderPearlType, ProjectileBehaviourConfig{
		Owner:    ownerHandle,
		Gravity:  0.03,
		Drag:     0.01,
		Particle: enderPearlConf.Particle,
		Sound:    enderPearlConf.Sound,
		Hit:      teleport,
	})
	mustDo(t, nether, func(tx *world.Tx) {
		_ = tx.Block(cube.PosFromVec3(dest))
		l := world.NewLoader(1, nether, rec)
		l.Move(tx, dest)
		l.Load(tx, 9)

		nether.SetFallDamage(true)
		pearl := tx.AddEntity(pearlHandle).(*Ent)
		b := pearl.Behaviour().(*ProjectileBehaviour)
		b.portalTravel = true
		b.oldPos = dest
		teleport(pearl, tx, enderPearlResult{pos: dest})
	})

	waitForEntityWorld(t, ownerHandle, nether)
	var gotPos mgl64.Vec3
	var gotReset bool
	var gotDamage float64
	var gotSource world.DamageSource
	var gotSounds []mgl64.Vec3
	mustDo(t, nether, func(tx *world.Tx) {
		e, ok := ownerHandle.Entity(tx)
		if !ok {
			t.Fatal("owner not found in destination world")
		}
		owner := e.(*enderPearlOwner)
		gotPos = owner.Position()
		gotReset = owner.state.fallReset
		gotDamage = owner.state.damage
		gotSource = owner.state.source
		gotSounds = append([]mgl64.Vec3(nil), rec.sounds...)
	})
	if gotPos != dest {
		t.Fatalf("owner position = %v, want %v", gotPos, dest)
	}
	if !gotReset {
		t.Fatal("owner fall distance was not reset after cross-dimension pearl teleport")
	}
	if gotDamage != 5 {
		t.Fatalf("owner damage = %v, want 5", gotDamage)
	}
	if _, ok := gotSource.(FallDamageSource); !ok {
		t.Fatalf("owner damage source = %T, want entity.FallDamageSource", gotSource)
	}
	if len(gotSounds) != 1 || gotSounds[0] != dest {
		t.Fatalf("destination teleport sounds = %v, want [%v]", gotSounds, dest)
	}
}

func TestProjectilePortalTravelTriggeredUsesFreshFlag(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })

	mustDo(t, w, func(tx *world.Tx) {
		pearl := tx.AddEntity(NewEnderPearl(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}, nil)).(*Ent)
		b := pearl.Behaviour().(*ProjectileBehaviour)
		b.portalTravel = true
		if b.portalTravelTriggered(pearl, true) {
			t.Fatal("portalTravelTriggered returned true for stale portalTravel flag")
		}
		if !b.portalTravelTriggered(pearl, false) {
			t.Fatal("portalTravelTriggered returned false when portalTravel transitioned from false to true")
		}
	})
}
