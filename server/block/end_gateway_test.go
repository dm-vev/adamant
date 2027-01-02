package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

type endGatewayActionRecorder struct {
	world.NopViewer
	positions []cube.Pos
	actions   []EndGatewayCooldownAction
	sounds    []mgl64.Vec3
}

func (r *endGatewayActionRecorder) ViewBlockAction(pos cube.Pos, a world.BlockAction) {
	if act, ok := a.(EndGatewayCooldownAction); ok {
		r.positions = append(r.positions, pos)
		r.actions = append(r.actions, act)
	}
}

func (r *endGatewayActionRecorder) ViewSound(pos mgl64.Vec3, s world.Sound) {
	if _, ok := s.(sound.Teleport); ok {
		r.sounds = append(r.sounds, pos)
	}
}

type endGatewayTestEntity struct {
	pistonTestUser
	teleportedTo mgl64.Vec3
	teleported   bool
	fallReset    bool
}

func (e *endGatewayTestEntity) Teleport(pos mgl64.Vec3) {
	e.teleportedTo = pos
	e.teleported = true
}

func (e *endGatewayTestEntity) ResetFallDistance() {
	e.fallReset = true
}

type endGatewayPearlType struct{}

func (endGatewayPearlType) Open(_ *world.Tx, h *world.EntityHandle, data *world.EntityData) world.Entity {
	return &endGatewayPearlEntity{h: h, data: data, state: data.Data.(*endGatewayPearlState)}
}
func (endGatewayPearlType) EncodeEntity() string { return "minecraft:ender_pearl" }
func (endGatewayPearlType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.125, 0, -0.125, 0.125, 0.25, 0.125)
}
func (endGatewayPearlType) DecodeNBT(map[string]any, *world.EntityData) {}
func (endGatewayPearlType) EncodeNBT(*world.EntityData) map[string]any  { return nil }

type endGatewayPearlConfig struct{ owner *world.EntityHandle }

func (c endGatewayPearlConfig) Apply(data *world.EntityData) {
	data.Data = &endGatewayPearlState{owner: c.owner}
}

type endGatewayPearlState struct {
	owner      *world.EntityHandle
	closed     bool
	teleported bool
}

type endGatewayPearlEntity struct {
	h     *world.EntityHandle
	data  *world.EntityData
	state *endGatewayPearlState
}

func (p *endGatewayPearlEntity) H() *world.EntityHandle  { return p.h }
func (p *endGatewayPearlEntity) Position() mgl64.Vec3    { return p.data.Pos }
func (p *endGatewayPearlEntity) Rotation() cube.Rotation { return p.data.Rot }
func (p *endGatewayPearlEntity) Close() error            { p.state.closed = true; return nil }
func (p *endGatewayPearlEntity) CloseIn(tx *world.Tx) error {
	p.state.closed = true
	tx.RemoveEntity(p)
	_ = p.h.Close()
	return nil
}
func (p *endGatewayPearlEntity) Teleport(mgl64.Vec3)                  { p.state.teleported = true }
func (p *endGatewayPearlEntity) ProjectileOwner() *world.EntityHandle { return p.state.owner }

type endGatewayOwnerType struct{}

func (endGatewayOwnerType) Open(_ *world.Tx, h *world.EntityHandle, data *world.EntityData) world.Entity {
	return &endGatewayWorldOwner{h: h, data: data, state: data.Data.(*endGatewayOwnerState)}
}
func (endGatewayOwnerType) EncodeEntity() string                        { return "minecraft:player" }
func (endGatewayOwnerType) BBox(world.Entity) cube.BBox                 { return cube.BBox{} }
func (endGatewayOwnerType) DecodeNBT(map[string]any, *world.EntityData) {}
func (endGatewayOwnerType) EncodeNBT(*world.EntityData) map[string]any  { return nil }

type endGatewayOwnerConfig struct{}

func (endGatewayOwnerConfig) Apply(data *world.EntityData) { data.Data = new(endGatewayOwnerState) }

type endGatewayOwnerState struct {
	teleported   bool
	teleportedTo mgl64.Vec3
	fallReset    bool
}

type endGatewayWorldOwner struct {
	h     *world.EntityHandle
	data  *world.EntityData
	state *endGatewayOwnerState
}

func (o *endGatewayWorldOwner) H() *world.EntityHandle { return o.h }
func (o *endGatewayWorldOwner) Position() mgl64.Vec3   { return o.data.Pos }
func (o *endGatewayWorldOwner) Rotation() cube.Rotation {
	return o.data.Rot
}
func (o *endGatewayWorldOwner) Close() error { return nil }
func (o *endGatewayWorldOwner) Teleport(pos mgl64.Vec3) {
	o.data.Pos = pos
	o.state.teleported = true
	o.state.teleportedTo = pos
}
func (o *endGatewayWorldOwner) ResetFallDistance() { o.state.fallReset = true }

func TestEndGatewayCooldownActionOnCycleAndTeleport(t *testing.T) {
	t.Parallel()
	t.Run("periodic_2400_tick_cycle", func(t *testing.T) {
		w := world.Config{Synchronous: true, RandomTickSpeed: -1, Dim: world.End}.New()
		t.Cleanup(func() { _ = w.Close() })

		pos := cube.Pos{0, 75, 0}
		rec := &endGatewayActionRecorder{}
		gw := NewEndGateway()
		gw.age.Store(2398)
		<-w.Exec(func(tx *world.Tx) {
			l := world.NewLoader(1, w, rec)
			l.Move(tx, pos.Vec3())
			l.Load(tx, 9)
			tx.SetBlock(pos, gw, nil)
			gw.Tick(1, pos, tx)
		})
		if len(rec.actions) != 0 {
			t.Fatalf("at age 2399: got %d EndGatewayCooldownActions, want 0", len(rec.actions))
		}
		<-w.Exec(func(tx *world.Tx) {
			gw.Tick(2, pos, tx)
		})
		if len(rec.actions) != 1 || rec.positions[0] != pos {
			t.Fatalf("at age 2400: got actions=%v positions=%v, want 1 action at %v", rec.actions, rec.positions, pos)
		}
		if got := gw.teleportCooldown.Load(); got != 40 {
			t.Fatalf("teleportCooldown at age 2400 = %d, want 40", got)
		}
	})

	t.Run("entity_inside_teleport", func(t *testing.T) {
		w := world.Config{Synchronous: true, RandomTickSpeed: -1, Dim: world.End}.New()
		t.Cleanup(func() { _ = w.Close() })

		pos := cube.Pos{0, 75, 0}
		exit := cube.Pos{10, 75, 0}
		rec := &endGatewayActionRecorder{}
		gw := NewEndGateway()
		gw.exitPortal = exit
		gw.hasExitPortal = true
		gw.exactTeleport = true
		ent := &endGatewayTestEntity{pistonTestUser: pistonTestUser{pos: pos.Vec3Middle()}}
		<-w.Exec(func(tx *world.Tx) {
			l := world.NewLoader(1, w, rec)
			l.Move(tx, pos.Vec3())
			l.Load(tx, 9)
			tx.SetBlock(pos, gw, nil)
			gw.EntityInside(pos, tx, ent)
		})
		if !ent.teleported || ent.teleportedTo != exit.Vec3Middle() {
			t.Fatalf("entity teleported=%v to=%v, want true to %v", ent.teleported, ent.teleportedTo, exit.Vec3Middle())
		}
		if len(rec.actions) != 1 || rec.positions[0] != pos {
			t.Fatalf("after EntityInside: got actions=%v positions=%v, want 1 action at %v", rec.actions, rec.positions, pos)
		}
		if got := gw.teleportCooldown.Load(); got != 40 {
			t.Fatalf("teleportCooldown after EntityInside = %d, want 40", got)
		}
	})
}

func TestEndGatewayEnderPearlTeleportsOwner(t *testing.T) {
	t.Parallel()
	t.Run("with_owner", func(t *testing.T) {
		w := world.Config{Synchronous: true, RandomTickSpeed: -1, Dim: world.End}.New()
		t.Cleanup(func() { _ = w.Close() })

		pos := cube.Pos{0, 75, 0}
		exit := cube.Pos{10, 75, 0}
		rec := &endGatewayActionRecorder{}
		gw := NewEndGateway()
		gw.exitPortal = exit
		gw.hasExitPortal = true
		gw.exactTeleport = true

		var owner *endGatewayWorldOwner
		var pearl *endGatewayPearlEntity
		<-w.Exec(func(tx *world.Tx) {
			l := world.NewLoader(1, w, rec)
			l.Move(tx, pos.Vec3())
			l.Load(tx, 9)
			tx.SetBlock(pos, gw, nil)
			owner = tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 75, -3.5}}.New(endGatewayOwnerType{}, endGatewayOwnerConfig{})).(*endGatewayWorldOwner)
			pearl = tx.AddEntity(world.EntitySpawnOpts{Position: pos.Vec3Middle()}.New(endGatewayPearlType{}, endGatewayPearlConfig{owner: owner.H()})).(*endGatewayPearlEntity)
			gw.EntityInside(pos, tx, pearl)
		})
		if !owner.state.teleported || owner.state.teleportedTo != exit.Vec3Middle() {
			t.Fatalf("owner teleported=%v to=%v, want true to %v", owner.state.teleported, owner.state.teleportedTo, exit.Vec3Middle())
		}
		if !owner.state.fallReset {
			t.Fatal("owner fall distance was not reset")
		}
		if !pearl.state.closed || !pearl.H().Closed() {
			t.Fatal("ender pearl was not closed after entering gateway")
		}
		if pearl.state.teleported {
			t.Fatal("ender pearl itself was teleported instead of its owner")
		}
		if len(rec.actions) != 1 || rec.positions[0] != pos {
			t.Fatalf("got actions=%v positions=%v, want 1 action at %v", rec.actions, rec.positions, pos)
		}
		if len(rec.sounds) != 1 || rec.sounds[0] != exit.Vec3Middle() {
			t.Fatalf("got teleport sounds=%v, want [%v]", rec.sounds, exit.Vec3Middle())
		}
		if got := gw.teleportCooldown.Load(); got != 40 {
			t.Fatalf("teleportCooldown = %d, want 40", got)
		}
	})

	t.Run("without_owner", func(t *testing.T) {
		w := world.Config{Synchronous: true, RandomTickSpeed: -1, Dim: world.End}.New()
		t.Cleanup(func() { _ = w.Close() })

		pos := cube.Pos{0, 75, 0}
		exit := cube.Pos{10, 75, 0}
		rec := &endGatewayActionRecorder{}
		gw := NewEndGateway()
		gw.exitPortal = exit
		gw.hasExitPortal = true
		gw.exactTeleport = true

		var pearl *endGatewayPearlEntity
		<-w.Exec(func(tx *world.Tx) {
			l := world.NewLoader(1, w, rec)
			l.Move(tx, pos.Vec3())
			l.Load(tx, 9)
			tx.SetBlock(pos, gw, nil)
			pearl = tx.AddEntity(world.EntitySpawnOpts{Position: pos.Vec3Middle()}.New(endGatewayPearlType{}, endGatewayPearlConfig{})).(*endGatewayPearlEntity)
			gw.EntityInside(pos, tx, pearl)
		})
		if !pearl.state.closed || !pearl.H().Closed() {
			t.Fatal("ownerless ender pearl was not closed after entering gateway")
		}
		if len(rec.sounds) != 0 {
			t.Fatalf("ownerless pearl emitted teleport sounds=%v, want none", rec.sounds)
		}
		if got := gw.teleportCooldown.Load(); got != 40 {
			t.Fatalf("teleportCooldown = %d, want 40", got)
		}
	})

	t.Run("bare_end_gateway_lazy_init", func(t *testing.T) {
		w := world.Config{Synchronous: true, RandomTickSpeed: -1, Dim: world.End}.New()
		t.Cleanup(func() { _ = w.Close() })

		pos := cube.Pos{0, 75, 0}
		exit := cube.Pos{10, 75, 0}
		rec := &endGatewayActionRecorder{}
		gw := EndGateway{exitPortal: exit, hasExitPortal: true, exactTeleport: true}

		var owner *endGatewayWorldOwner
		var pearl *endGatewayPearlEntity
		<-w.Exec(func(tx *world.Tx) {
			l := world.NewLoader(1, w, rec)
			l.Move(tx, pos.Vec3())
			l.Load(tx, 9)
			tx.SetBlock(pos, gw, nil)
			owner = tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 75, -3.5}}.New(endGatewayOwnerType{}, endGatewayOwnerConfig{})).(*endGatewayWorldOwner)
			pearl = tx.AddEntity(world.EntitySpawnOpts{Position: pos.Vec3Middle()}.New(endGatewayPearlType{}, endGatewayPearlConfig{owner: owner.H()})).(*endGatewayPearlEntity)
			gw.EntityInside(pos, tx, pearl)
		})
		if !owner.state.teleported || owner.state.teleportedTo != exit.Vec3Middle() {
			t.Fatalf("bare gateway owner teleported=%v to=%v, want true to %v", owner.state.teleported, owner.state.teleportedTo, exit.Vec3Middle())
		}
		if !pearl.state.closed || !pearl.H().Closed() {
			t.Fatal("ender pearl was not closed after entering bare EndGateway")
		}
	})
}

func TestEndGatewayNotReplaceable(t *testing.T) {
	t.Parallel()
	if _, ok := any(EndGateway{}).(Replaceable); ok {
		t.Fatal("EndGateway must not implement Replaceable")
	}
}
