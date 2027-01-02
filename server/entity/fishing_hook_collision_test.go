package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestFishingHookIgnoresSpectatorAndDead(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		owner := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{10, 65, 0}})).(*Cow)
		hook := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}, Velocity: mgl64.Vec3{0.5, 0, 0}}.New(entityFishingHookType, fishingHookConfig{})).(*Ent)
		b := hook.Behaviour().(*FishingHookBehaviour)

		specType := hookTargetType{name: "minecraft:player", mode: world.GameModeSpectator}
		spec := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.6, 65, 0.5}}.New(specType, emptyEntityConfig{}))
		b.checkCollision(hook, tx, owner)
		if b.hookedIn != nil {
			t.Fatalf("fishing hook hooked spectator entity %v", spec.H().Type().EncodeEntity())
		}

		deadType := hookTargetType{name: "minecraft:cow", dead: true}
		_ = tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.6, 65, 0.5}}.New(deadType, emptyEntityConfig{}))
		b.checkCollision(hook, tx, owner)
		if b.hookedIn != nil {
			t.Fatal("fishing hook hooked dead living entity")
		}
	})
}

type hookTargetType struct {
	name string
	mode world.GameMode
	dead bool
}

func (t hookTargetType) EncodeEntity() string { return t.name }
func (t hookTargetType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.4, 0, -0.4, 0.4, 1.8, 0.4)
}
func (t hookTargetType) DecodeNBT(map[string]any, *world.EntityData) {}
func (t hookTargetType) EncodeNBT(*world.EntityData) map[string]any  { return nil }
func (t hookTargetType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return &hookTarget{Ent: &Ent{tx: tx, handle: h, data: d}, mode: t.mode, dead: t.dead}
}

type hookTarget struct {
	*Ent
	mode world.GameMode
	dead bool
}

func (e *hookTarget) GameMode() world.GameMode { return e.mode }
func (e *hookTarget) Dead() bool               { return e.dead }
func (e *hookTarget) Health() float64 {
	if e.dead {
		return 0
	}
	return 20
}
func (e *hookTarget) MaxHealth() float64                               { return 20 }
func (e *hookTarget) SetMaxHealth(float64)                             {}
func (e *hookTarget) Hurt(float64, world.DamageSource) (float64, bool) { return 0, false }
func (e *hookTarget) Heal(float64, world.HealingSource) float64        { return 0 }
func (e *hookTarget) KnockBack(mgl64.Vec3, float64, float64)           {}
func (e *hookTarget) AddEffect(effect.Effect)                          {}
func (e *hookTarget) RemoveEffect(effect.Type)                         {}
func (e *hookTarget) Effects() []effect.Effect                         { return nil }
func (e *hookTarget) Speed() float64                                   { return 0.1 }
func (e *hookTarget) SetSpeed(float64)                                 {}
