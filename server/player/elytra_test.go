package player

import (
	"testing"

	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestElytraStartGlidingSameTickGuard(t *testing.T) {
	w := tickBenchmarkWorld(t)
	var h *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		h = p.H()
		p.Armour().SetChestplate(item.NewStack(item.Elytra{}, 1))
		p.onGround = true
		p.StartGliding()
		if !p.Gliding() {
			t.Fatal("expected player to start gliding")
		}
		// Same tick before Move clears onGround: tickFallFlying must NOT cancel gliding.
		p.tickFallFlying()
		if !p.Gliding() {
			t.Fatal("tickFallFlying stopped gliding on the same tick StartGliding was called")
		}
	})
	w.AdvanceTick()
	<-w.Exec(func(tx *world.Tx) {
		e, ok := h.Entity(tx)
		if !ok {
			t.Fatal("player disappeared")
		}
		p := e.(*Player)
		if p.Gliding() {
			t.Fatal("expected tickFallFlying on the next tick to stop gliding while still on ground")
		}
	})
}

func TestElytraStopsOnUnequipAndDeathAndAnticheat(t *testing.T) {
	w := traceWorld(t)
	start := laneStart(laneStone).Add(mgl64.Vec3{0, 20, 0})
	withCheckedPlayer(t, w, clienttest.New(), anticheat.Default(), start, func(tx *world.Tx, p *Player) {
		p.Armour().SetChestplate(item.NewStack(item.Elytra{}, 1))
		p.StartGliding()
		if !p.Gliding() {
			t.Fatal("expected player to be gliding")
		}
		// Unequip elytra: anticheat must immediately stop exempting the player.
		p.Armour().SetChestplate(item.Stack{})
		if p.elytraGliding() {
			t.Fatal("elytraGliding() = true with empty chestplate")
		}
		ac := p.anticheat()
		m := client.Move{Position: start.Add(mgl64.Vec3{0, 5, 0})}
		if !p.ascendJudged(ac, m) {
			t.Fatal("expected Ascend to judge player after elytra unequip")
		}
		if !p.speedJudged(ac, m) {
			t.Fatal("expected Speed to judge player after elytra unequip")
		}
		// Tick stops gliding when chestplate is removed.
		p.tickFallFlying()
		if p.Gliding() {
			t.Fatal("expected tickFallFlying to stop gliding without elytra")
		}

		// Death stops gliding even with keep_inventory.
		p.Armour().SetChestplate(item.NewStack(item.Elytra{}, 1))
		p.StartGliding()
		if err := tx.World().SetGameRule("keep_inventory", true); err != nil {
			t.Fatal(err)
		}
		p.kill(entity.VoidDamageSource{})
		if p.Gliding() {
			t.Fatal("expected kill to stop gliding")
		}
	})
}

func TestAnticheatUsesElytraGliding(t *testing.T) {
	w := traceWorld(t)
	start := laneStart(laneStone).Add(mgl64.Vec3{0, 20, 0})
	withCheckedPlayer(t, w, clienttest.New(), anticheat.Default(), start, func(tx *world.Tx, p *Player) {
		p.gliding = true
		p.Armour().SetChestplate(item.Stack{}) // no elytra!
		if !p.movementCheckRule() {
			t.Fatal("movementCheckRule ignored missing elytra when raw p.gliding was true")
		}
		// Limit must be normal (10.0), NOT gliding (17.0).
		tooQuick, _, bound := p.movedTooQuickly(p.anticheat(), mgl64.Vec3{12, 0, 0})
		if !tooQuick || bound > 11 {
			t.Fatalf("movedTooQuickly used gliding limit without elytra: tooQuick=%v bound=%v", tooQuick, bound)
		}
	})
}
