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
