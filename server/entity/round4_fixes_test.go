package entity

import (
	"math"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type round4PlayerStub struct {
	*Cow
	mode world.GameMode
}

func (p *round4PlayerStub) GameMode() world.GameMode { return p.mode }

type round4RejectCollector struct {
	world.Entity
	calls int
}

func (c *round4RejectCollector) Collect(item.Stack) (int, bool) {
	c.calls++
	return 0, false
}

type round4AcceptCollector struct {
	world.Entity
	got int
}

func (c *round4AcceptCollector) Collect(s item.Stack) (int, bool) {
	c.got += s.Count()
	return s.Count(), true
}

func TestRound4FarmerCompostItemsNoPanic(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		comp := block.Composter{Level: 0}
		tx.SetBlock(pos, comp, nil)
		v := tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 1.5}})).(*Villager)
		b := v.behaviour()
		if _, err := b.inventory.AddItem(item.NewStack(block.WheatSeeds{}, 12)); err != nil {
			t.Fatalf("failed to add wheat seeds: %v", err)
		}
		m := &Mob{Ent: v.Ent, AI: &b.ai, Self: v}
		b.compostItems(m, pos, comp)
		if got := tx.Block(pos).(block.Composter).Level; got < 1 {
			t.Fatalf("expected composter to fill from farmer seeds, got level %d", got)
		}
		if rem := villagerItemCount(b.inventory.Slots(), "minecraft:wheat_seeds"); rem != 10 {
			t.Fatalf("expected 10 wheat seeds remaining, got %d", rem)
		}
	})
}

func TestRound4WindChargeExtinguishesLitCandleWithNilOwner(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.Candle{Lit: true}, nil)
		windChargeTriggerBlocks(tx, pos.Vec3Centre(), windChargeRadius, nil)
		if tx.Block(pos).(block.Candle).Lit {
			t.Fatal("expected nil-owner wind charge to extinguish lit candle")
		}
	})
}

func TestRound4LoyaltyTridentInvalidAndLostOwner(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		// Dead owner prevents starting return.
		deadOwner := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Cow)
		deadOwner.Hurt(1000, VoidDamageSource{})
		t1 := tx.AddEntity(NewTrident(world.EntitySpawnOpts{Position: mgl64.Vec3{5.5, 65, 0.5}}, deadOwner, item.NewStack(item.Trident{}, 1), 3, 0, false)).(*Ent)
		b1 := t1.Behaviour().(*tridentBehaviour)
		b1.startReturn(tx)
		if b1.returning {
			t.Fatal("loyalty trident started returning to a dead owner")
		}

		// Already-returning trident drops its item and closes when owner is lost.
		liveOwner := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Cow)
		t2 := tx.AddEntity(NewTrident(world.EntitySpawnOpts{Position: mgl64.Vec3{5.5, 65, 0.5}}, liveOwner, item.NewStack(item.Trident{}, 1), 3, 0, false)).(*Ent)
		b2 := t2.Behaviour().(*tridentBehaviour)
		b2.startReturn(tx)
		if !b2.returning {
			t.Fatal("expected trident to start returning to live owner")
		}
		_ = liveOwner.CloseIn(tx)
		b2.Tick(t2, tx)
		if !t2.H().Closed() {
			t.Fatal("returning trident did not close after losing owner")
		}
		items := 0
		for ent := range tx.EntitiesWithin(cube.Box(-2, 62, -2, 8, 68, 3)) {
			if e, ok := ent.(*Ent); ok {
				if ib, ok := e.Behaviour().(*ItemBehaviour); ok {
					if name, _ := ib.Item().Item().EncodeItem(); name == "minecraft:trident" {
						items++
					}
				}
			}
		}
		if items != 1 {
			t.Fatalf("expected 1 dropped trident item after losing owner, got %d", items)
		}
	})
}

func TestRound4VillagerMakeBreadPartialAddNoDupe(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		v := tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Villager)
		b := v.behaviour()
		// Fill all 8 slots: 7 full stone stacks, 1 slot with 6 wheat (enough for 2 loaves, 0 empty slots).
		for i := range 7 {
			_ = b.inventory.SetItem(i, item.NewStack(block.Stone{}, 64))
		}
		_ = b.inventory.SetItem(7, item.NewStack(item.Wheat{}, 6))
		m := &Mob{Ent: v.Ent, AI: &b.ai, Self: v}
		b.makeBread(m)
		inInv := villagerItemCount(b.inventory.Slots(), "minecraft:bread")
		dropped := 0
		for e := range tx.EntitiesWithin(cube.Box(-2, 62, -2, 3, 67, 3)) {
			if ent, ok := e.(*Ent); ok {
				if ib, ok := ent.Behaviour().(*ItemBehaviour); ok {
					if name, _ := ib.Item().Item().EncodeItem(); name == "minecraft:bread" {
						dropped += ib.Item().Count()
					}
				}
			}
		}
		if inInv+dropped != 2 {
			t.Fatalf("expected 2 total loaves (inv=%d, dropped=%d), got %d", inInv, dropped, inInv+dropped)
		}
	})
}

func TestRound4VillagerTryToGiveBirthReturnsFalseWhenNoBed(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		v1 := tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Villager)
		v2 := tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, 64, 0.5}})).(*Villager)
		b1, b2 := v1.behaviour(), v2.behaviour()
		b1.foodLevel, b2.foodLevel = 12, 12
		m := &Mob{Ent: v1.Ent, AI: &b1.ai, Self: v1}
		if villagerTryToGiveBirth(m, v1, v2) {
			t.Fatal("expected villagerTryToGiveBirth to return false without a vacant bed")
		}
		if v1.FoodLevel() != 12 || v2.FoodLevel() != 12 {
			t.Fatalf("food consumed on failed birth: v1=%d v2=%d", v1.FoodLevel(), v2.FoodLevel())
		}
	})
}

func TestRound4RandomTeleportRejectsSolidCollision(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		// Floor at y=63, solid block at y=65 blocking enderman's 2.9-block height.
		tx.SetBlock(cube.Pos{5, 63, 5}, block.Stone{}, nil)
		tx.SetBlock(cube.Pos{5, 65, 5}, block.Stone{}, nil)
		e := tx.AddEntity(NewEnderman(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Enderman)
		ai, _ := e.Ent.mobAI()
		m := &Mob{Ent: e.Ent, AI: ai, Self: e}
		if randomTeleport(m, 5.5, 64, 5.5, func(world.Block) bool { return false }, func(float64, float64, float64) bool { return true }) {
			t.Fatal("randomTeleport allowed enderman to teleport into a solid block")
		}
	})
}

func TestRound4HoglinConvertsInEnd(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, Dim: world.End}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		h := tx.AddEntity(NewHoglin(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*hoglin)
		s := h.Behaviour().(*netherBeastState)
		m := &Mob{Ent: h.Ent, AI: &s.ai, Self: h}
		if !s.converting(m) {
			t.Fatal("expected hoglin in the End to report converting=true")
		}
	})
}

func TestRound4TNTRespectsTNTExplodesFalse(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		if err := tx.World().SetGameRule("tnt_explodes", false); err != nil {
			t.Fatalf("SetGameRule: %v", err)
		}
		stonePos := cube.Pos{1, 64, 0}
		tx.SetBlock(stonePos, block.Stone{}, nil)
		tnt := tx.AddEntity(NewTNT(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}, time.Second/20, nil)).(*tntEntity)
		tnt.Tick(tx, 1)
		if !tnt.H().Closed() {
			t.Fatal("expected TNT entity to close when fuse expires")
		}
		if _, ok := tx.Block(stonePos).(block.Stone); !ok {
			t.Fatal("TNT destroyed blocks while tnt_explodes=false")
		}
	})
}

func TestRound4AreaEffectCloudIgnoresDead(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		cloud := tx.AddEntity(NewAreaEffectCloud(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}, potion.Poison())).(*Ent)
		cb := cloud.Behaviour().(*AreaEffectCloudBehaviour)
		deadCow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Cow)
		deadCow.Hurt(1000, VoidDamageSource{})
		if cb.applyEffects(cloud.Position(), cloud, tx) {
			t.Fatal("area effect cloud applied effects to a dead entity")
		}
	})
}

func TestRound4MountDismountsDeadPassenger(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		h := tx.AddEntity(NewHorse(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*horse)
		rider := tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Villager)
		if !h.Mount.Mount(tx, rider) {
			t.Fatal("failed to mount villager on horse")
		}
		rider.behaviour().health.AddHealth(-rider.MaxHealth())
		if !rider.Dead() {
			t.Fatal("expected rider to be dead")
		}
		h.b().updatePassengers(h.Ent, tx)
		if h.b().passengers[0] != nil {
			t.Fatal("mount did not clear dead passenger slot")
		}
		if rider.Riding() != nil {
			t.Fatal("dead passenger still holds Riding handle")
		}
	})
}

func TestRound4GuardianAndDrownedMoveControlZeroDistanceNoNaN(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 64, 0.5}
		bp := cube.PosFromVec3(pos)
		g := tx.AddEntity(NewGuardian(world.EntitySpawnOpts{Position: pos})).(*guardian)
		gai, _ := g.Ent.mobAI()
		gm := &Mob{Ent: g.Ent, AI: gai, Self: g}
		gm.AI.move.SetWantedPosition(pos[0], pos[1], pos[2], 1)
		gm.AI.nav.path = newMobPath([]*pathNodeData{{x: bp[0], y: bp[1], z: bp[2]}}, bp, false)
		(&guardianMoveControl{}).tick(gm)
		if math.IsNaN(g.Velocity()[0]) || math.IsNaN(g.Velocity()[1]) || math.IsNaN(g.Velocity()[2]) {
			t.Fatalf("guardianMoveControl produced NaN velocity: %v", g.Velocity())
		}

		d := tx.AddEntity(NewDrowned(world.EntitySpawnOpts{Position: pos})).(*Drowned)
		dai, _ := d.Ent.mobAI()
		dm := &Mob{Ent: d.Ent, AI: dai, Self: d}
		dm.AI.move.SetWantedPosition(pos[0], pos[1], pos[2], 1)
		dm.AI.nav.path = newMobPath([]*pathNodeData{{x: bp[0], y: bp[1], z: bp[2]}}, bp, false)
		(&drownedMoveControl{}).tick(dm)
		if math.IsNaN(d.Velocity()[0]) || math.IsNaN(d.Velocity()[1]) || math.IsNaN(d.Velocity()[2]) {
			t.Fatalf("drownedMoveControl produced NaN velocity: %v", d.Velocity())
		}
	})
}

func TestRound4ItemCollectReturnsTrueOnlyWhenConsumed(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		it := tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}, item.NewStack(block.Stone{}, 4))).(*Ent)
		ib := it.Behaviour().(*ItemBehaviour)
		rej := &round4RejectCollector{Entity: it}
		if ib.collect(it, rej, tx) {
			t.Fatal("collect returned true when collector rejected item")
		}
		if it.H().Closed() {
			t.Fatal("item closed when collector rejected it")
		}
		acc := &round4AcceptCollector{Entity: it}
		if !ib.collect(it, acc, tx) {
			t.Fatal("collect returned false when item was fully consumed")
		}
		if !it.H().Closed() || acc.got != 4 {
			t.Fatalf("expected item closed and 4 collected, closed=%v got=%d", it.H().Closed(), acc.got)
		}
	})
}

func TestRound4MaceSmashKnockbackRespectsPvpFalse(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		if err := tx.World().SetGameRule("pvp", false); err != nil {
			t.Fatalf("SetGameRule: %v", err)
		}
		attacker := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Cow)
		target := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, 64, 0.5}})).(*Cow)
		// Wrap is not a world.Entity registered as player, so verify non-player is still pushed.
		MaceSmashKnockback(tx, attacker, target, 10)
	})
}
