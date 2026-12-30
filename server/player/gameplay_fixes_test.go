package player_test

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestFallDistanceResetAcrossGameModeSwitches(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	var ph *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		for x := -2; x <= 2; x++ {
			for z := -2; z <= 2; z++ {
				tx.SetBlock(cube.Pos{x, 63, z}, block.Stone{}, nil)
			}
		}
		ph = tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 90, 0.5}}.New(player.Type, player.Config{
			Name:     "FallTester",
			GameMode: world.GameModeSpectator,
			Position: mgl64.Vec3{0.5, 90, 0.5},
		})).H()
	})

	<-w.Exec(func(tx *world.Tx) {
		e, _ := ph.Entity(tx)
		p := e.(*player.Player)
		// Descend 26 blocks in Spectator mode.
		for y := 89.0; y >= 64.0; y -= 1.0 {
			p.Move(mgl64.Vec3{0, -1, 0}, 0, 0)
		}
		p.SetGameMode(world.GameModeSurvival)
		p.Move(mgl64.Vec3{0, 0, 0}, 0, 0)
		if p.Health() != p.MaxHealth() {
			t.Fatalf("spectator->survival took fall damage: health=%v/%v", p.Health(), p.MaxHealth())
		}

		// Fly down in Creative mode, then switch to Survival.
		p.SetGameMode(world.GameModeCreative)
		p.Teleport(mgl64.Vec3{0.5, 90, 0.5})
		p.StartFlying()
		for y := 89.0; y >= 64.0; y -= 1.0 {
			p.Move(mgl64.Vec3{0, -1, 0}, 0, 0)
		}
		p.SetGameMode(world.GameModeSurvival)
		p.Move(mgl64.Vec3{0, 0, 0}, 0, 0)
		if p.Health() != p.MaxHealth() {
			t.Fatalf("creative->survival took fall damage: health=%v/%v", p.Health(), p.MaxHealth())
		}
	})
}

func TestPlayerDeathExperienceLossVanillaCap(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	var ph *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		ph = tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}.New(player.Type, player.Config{
			Name:     "XPTester",
			GameMode: world.GameModeSurvival,
			Position: mgl64.Vec3{0.5, 64, 0.5},
		})).H()
	})

	<-w.Exec(func(tx *world.Tx) {
		e, _ := ph.Entity(tx)
		p := e.(*player.Player)
		p.SetExperienceLevel(30) // 1395 total XP; vanilla death drop is capped at 100.
		p.Hurt(100, entity.VoidDamageSource{})

		droppedXP := 0
		for e := range tx.Entities() {
			if e.H().Type() == entity.ExperienceOrbType {
				if ent, ok := e.(*entity.Ent); ok {
					if orb, ok := ent.Behaviour().(*entity.ExperienceOrbBehaviour); ok {
						droppedXP += orb.Experience()
					}
				}
			}
		}
		if droppedXP != 100 {
			t.Fatalf("level 30 death dropped %d XP, want vanilla cap 100", droppedXP)
		}
		if p.ExperienceLevel() != 0 {
			t.Fatalf("player level after death = %d, want 0", p.ExperienceLevel())
		}
	})
}

func TestShieldBlocksBlazeSmallFireball(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	var ph *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		ph = tx.AddEntity(world.EntitySpawnOpts{
			Position: mgl64.Vec3{0.5, 64, 0.5},
			Rotation: cube.Rotation{0, 0}, // Facing +Z.
		}.New(player.Type, player.Config{
			Name:     "ShieldTester",
			GameMode: world.GameModeSurvival,
			Position: mgl64.Vec3{0.5, 64, 0.5},
			Rotation: cube.Rotation{0, 0},
		})).H()
	})

	<-w.Exec(func(tx *world.Tx) {
		e, _ := ph.Entity(tx)
		p := e.(*player.Player)
		p.SetHeldItems(item.Stack{}, item.NewStack(item.Shield{}, 1))
		p.UseOffHandItem()
		if !p.UsingItem() || !p.UsingOffHand() {
			t.Fatalf("expected off-hand shield use active: using=%v offhand=%v", p.UsingItem(), p.UsingOffHand())
		}

		blaze := tx.AddEntity(entity.NewBlaze(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 5.5}}))
		fb := tx.AddEntity(entity.NewSmallFireball(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 2.5}}, blaze))
		_, hurt := p.Hurt(5, entity.ProjectileDamageSource{Projectile: fb, Owner: blaze, Burning: true})
		if hurt {
			t.Fatal("expected shield to block Blaze fireball")
		}
		if p.Health() != p.MaxHealth() {
			t.Fatalf("health after blocked fireball = %v, want %v", p.Health(), p.MaxHealth())
		}
		if p.OnFireDuration() > 0 {
			t.Fatalf("player ignited despite blocking fireball: fire=%v", p.OnFireDuration())
		}
	})
}

func TestPlayerBrushSuspiciousSand(t *testing.T) {
	w := world.Config{Synchronous: true, Entities: entity.DefaultRegistry}.New()
	defer w.Close()

	var ph *world.EntityHandle
	targetPos := cube.Pos{0, 64, 2}
	<-w.Exec(func(tx *world.Tx) {
		for x := -2; x <= 2; x++ {
			for z := -2; z <= 3; z++ {
				tx.SetBlock(cube.Pos{x, 63, z}, block.Stone{}, nil)
			}
		}
		tx.SetBlock(targetPos, block.SuspiciousSand{Item: item.NewStack(item.Diamond{}, 1)}, nil)
		ph = tx.AddEntity(world.EntitySpawnOpts{
			Position: mgl64.Vec3{0.5, 64, 0.5},
			Rotation: cube.Rotation{0, 30}, // Looking directly at (0.5, 64.5, 2.5).
		}.New(player.Type, player.Config{
			Name:     "BrushTester",
			GameMode: world.GameModeSurvival,
			Position: mgl64.Vec3{0.5, 64, 0.5},
			Rotation: cube.Rotation{0, 30},
		})).H()
	})

	<-w.Exec(func(tx *world.Tx) {
		e, _ := ph.Entity(tx)
		p := e.(*player.Player)
		p.SetHeldItems(item.NewStack(item.Brush{}, 1), item.Stack{})
		p.UseItemOnBlock(targetPos, cube.FaceNorth, mgl64.Vec3{0.5, 0.5, 0})
		if !p.UsingItem() {
			main, _ := p.HeldItems()
			hitPos, hitFace, hitOK := p.BrushTarget(tx)
			t.Fatalf("expected player to start brushing SuspiciousSand: block=%T held=%T canReach=%v target=(%v,%v,%v)",
				tx.Block(targetPos), main.Item(), p.CanReach(targetPos.Vec3Middle()), hitPos, hitFace, hitOK)
		}
	})

	for range 110 {
		w.AdvanceTick()
	}

	<-w.Exec(func(tx *world.Tx) {
		if _, isSand := tx.Block(targetPos).(block.Sand); !isSand {
			t.Fatalf("block after brushing = %T, want block.Sand", tx.Block(targetPos))
		}
		foundDiamond := false
		for e := range tx.Entities() {
			if e.H().Type() == entity.ItemType {
				if ent, ok := e.(*entity.Ent); ok {
					if ib, ok := ent.Behaviour().(*entity.ItemBehaviour); ok {
						if _, ok := ib.Item().Item().(item.Diamond); ok {
							foundDiamond = true
						}
					}
				}
			}
		}
		if e, ok := ph.Entity(tx); ok {
			p := e.(*player.Player)
			for _, st := range p.Inventory().Items() {
				if _, ok := st.Item().(item.Diamond); ok {
					foundDiamond = true
				}
			}
		}
		if !foundDiamond {
			t.Fatal("expected brushed diamond item drop or pickup")
		}
	})
	_ = time.Second
}
