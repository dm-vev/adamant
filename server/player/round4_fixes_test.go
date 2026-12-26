package player

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestRound4DeadPlayerCannotUseItem(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.Hurt(1000, entity.VoidDamageSource{})
		if !p.Dead() {
			t.Fatal("expected player to be dead")
		}
		p.SetHeldItems(item.NewStack(item.Snowball{}, 4), item.Stack{})
		p.UseItem()
		held, _ := p.HeldItems()
		if held.Count() != 4 {
			t.Fatalf("dead player consumed item via UseItem: count=%d", held.Count())
		}
	})
}

func TestRound4DropItemsClearsUIAndHonoursVanishing(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		// Fill entire main inventory with stone so MoveItemsToInventory could not move UI items.
		for i := range p.inv.Size() {
			_ = p.inv.SetItem(i, item.NewStack(block.Stone{}, 64))
		}
		vanishing := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1).WithEnchantments(item.NewEnchantment(enchantment.CurseOfVanishing, 1))
		_ = p.ui.SetItem(0, vanishing)
		p.dropItems()
		if got, _ := p.ui.Item(0); !got.Empty() {
			t.Fatalf("UI slot 0 was not cleared on death: %v", got)
		}
		for e := range tx.EntitiesWithin(cube.Box(-3, tickBenchmarkGround-2, -3, 4, tickBenchmarkGround+4, 4)) {
			if ent, ok := e.(*entity.Ent); ok {
				if ib, ok := ent.Behaviour().(*entity.ItemBehaviour); ok {
					if name, _ := ib.Item().Item().EncodeItem(); name == "minecraft:diamond_sword" {
						t.Fatal("Curse of Vanishing item in UI slot dropped on death")
					}
				}
			}
		}
	})
}

func TestRound4StartCrawlingAndAutoUncrawl(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		// No ceiling above: StartCrawling must refuse.
		p.StartCrawling()
		if p.Crawling() {
			t.Fatal("StartCrawling succeeded without a solid ceiling")
		}
		// Place ceiling at y+1: StartCrawling succeeds.
		ceilPos := cube.PosFromVec3(pos).Add(cube.Pos{0, 1, 0})
		tx.SetBlock(ceilPos, block.Stone{}, nil)
		p.StartCrawling()
		if !p.Crawling() {
			t.Fatal("StartCrawling failed under a solid ceiling")
		}
		// Remove ceiling: tickCrawling clears crawling.
		tx.SetBlock(ceilPos, block.Air{}, nil)
		p.tickCrawling()
		if p.Crawling() {
			t.Fatal("tickCrawling did not clear crawling after ceiling was removed")
		}
	})
}

func TestRound4VehicleClearsStaleCrossWorldHandle(t *testing.T) {
	w1 := world.Config{Synchronous: true, Dim: world.Overworld}.New()
	w2 := world.Config{Synchronous: true, Dim: world.Nether}.New()
	t.Cleanup(func() {
		_ = w2.Close()
		_ = w1.Close()
	})
	var boatHandle *world.EntityHandle
	<-w1.Exec(func(tx *world.Tx) {
		boatHandle = tx.AddEntity(entity.NewBoat(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}, 0)).H()
	})
	<-w2.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 70, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.SetRiding(boatHandle)
		if p.SteerVehicle(1, 1, false) {
			t.Fatal("SteerVehicle returned true for cross-world vehicle handle")
		}
		if p.Riding() != nil {
			t.Fatalf("SteerVehicle left stale Riding handle: %v", p.Riding())
		}
		p.SetRiding(boatHandle)
		if p.DismountVehicle() {
			t.Fatal("DismountVehicle returned true for cross-world vehicle handle")
		}
		if p.Riding() != nil {
			t.Fatalf("DismountVehicle left stale Riding handle: %v", p.Riding())
		}
	})
}

func TestRound4KillDismountsRider(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		boat := tx.AddEntity(entity.NewBoat(world.EntitySpawnOpts{Position: pos}, 0))
		p.SetRiding(boat.H())
		p.kill(entity.VoidDamageSource{})
		if p.Riding() != nil {
			t.Fatalf("kill left stale Riding handle: %v", p.Riding())
		}
	})
}

func TestRound4MaceSmashKnockbackPvpFalse(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		if err := tx.World().SetGameRule("pvp", false); err != nil {
			t.Fatalf("SetGameRule: %v", err)
		}
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p1 := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p2 := tx.AddEntity(world.EntitySpawnOpts{Position: pos.Add(mgl64.Vec3{1, 0, 0})}.New(Type, Config{Position: pos.Add(mgl64.Vec3{1, 0, 0}), GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		target := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: pos.Add(mgl64.Vec3{0.5, 0, 0})}))
		entity.MaceSmashKnockback(tx, p1, target, 10)
		if p2.Velocity().LenSqr() > 0 {
			t.Fatalf("MaceSmashKnockback launched another player while pvp=false: vel=%v", p2.Velocity())
		}
	})
}
