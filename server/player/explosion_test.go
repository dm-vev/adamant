package player

import (
	"testing"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestPlayerExplosionVelocityAndArmour(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	pos := mgl64.Vec3{1, 2, 3}
	initialVelocity := mgl64.Vec3{0.25, 0.5, -0.25}
	var health [3]float64
	<-w.Exec(func(tx *world.Tx) {
		for armourType := range 3 {
			armour := inventory.NewArmour(nil)
			helm := item.NewStack(item.Helmet{Tier: item.ArmourTierLeather{}}, 1)
			switch armourType {
			case 1:
				helm = helm.WithEnchantments(item.NewEnchantment(enchantment.BlastProtection, 4))
			case 2:
				helm = item.NewStack(item.Helmet{Tier: item.ArmourTierNetherite{}}, 1)
			}
			armour.SetHelmet(helm)
			conf := Config{Position: pos, Velocity: initialVelocity, Health: 100, MaxHealth: 100, Armour: armour}
			p := tx.AddEntity(world.EntitySpawnOpts{Position: pos, Velocity: initialVelocity}.New(Type, conf)).(*Player)
			p.Explode(playerTestExplosionSource{pos: pos}, 0.5)
			wantImpulse := 0.5
			if armourType == 2 {
				wantImpulse *= 0.9
			}
			if got, want := p.Velocity(), initialVelocity.Add(mgl64.Vec3{0, wantImpulse, 0}); got != want {
				t.Fatalf("armour type %v velocity = %v, want %v", armourType, got, want)
			}
			health[armourType] = p.Health()
		}
	})
	if health[1] <= health[0] {
		t.Fatalf("Blast Protection health = %v, want greater than unprotected health %v", health[1], health[0])
	}
}

type playerTestExplosionSource struct{ pos mgl64.Vec3 }

func (s playerTestExplosionSource) Position() mgl64.Vec3 { return s.pos }
func (playerTestExplosionSource) Size() float64          { return 1 }

func TestExplodeSkipsKnockbackForDeadSpectatorFlying(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })

	pos := mgl64.Vec3{1, 2, 3}
	initVel := mgl64.Vec3{0, 0, 0}
	<-w.Exec(func(tx *world.Tx) {
		// Dead player.
		deadP := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{
			Position: pos, Velocity: initVel, Health: 1, MaxHealth: 20, GameMode: world.GameModeSurvival,
		})).(*Player)
		deadP.Explode(playerTestExplosionSource{pos: pos}, 0.5)
		if !deadP.Dead() {
			t.Fatal("expected player to die from explosion")
		}
		if deadP.Velocity() != initVel {
			t.Fatalf("dead player got explosion knockback: %v", deadP.Velocity())
		}

		// Spectator player.
		specP := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{
			Position: pos, Velocity: initVel, Health: 20, MaxHealth: 20, GameMode: world.GameModeSpectator,
		})).(*Player)
		specP.Explode(playerTestExplosionSource{pos: pos}, 0.5)
		if specP.Velocity() != initVel {
			t.Fatalf("spectator player got explosion knockback: %v", specP.Velocity())
		}

		// Flying creative player.
		flyP := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{
			Position: pos, Velocity: initVel, Health: 20, MaxHealth: 20, GameMode: world.GameModeCreative,
		})).(*Player)
		flyP.StartFlying()
		flyP.Explode(playerTestExplosionSource{pos: pos}, 0.5)
		if flyP.Velocity() != initVel {
			t.Fatalf("flying creative player got explosion knockback: %v", flyP.Velocity())
		}
	})
}
