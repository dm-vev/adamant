package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestRandomContainerSlotNilInventory(t *testing.T) {
	if got := randomContainerSlot(nil, func() uint32 { return 0 }); got != -1 {
		t.Fatalf("randomContainerSlot(nil) = %d, want -1", got)
	}
}

func TestConduitClearsTargetOnDeactivateAndIgnoresDryTarget(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 100, 0}

	tick := func(tx *world.Tx, n int64) Conduit {
		tx.Block(pos).(Conduit).Tick(n*40, pos, tx)
		return tx.Block(pos).(Conduit)
	}
	target := func(c Conduit) int64 { return c.EncodeNBT()["Target"].(int64) }

	<-w.Exec(func(tx *world.Tx) {
		for x := -1; x <= 1; x++ {
			for y := -1; y <= 1; y++ {
				for z := -1; z <= 1; z++ {
					tx.SetLiquid(pos.Add(cube.Pos{x, y, z}), Water{Still: true, Depth: 8})
				}
			}
		}
		for x := -2; x <= 2; x++ {
			for y := -2; y <= 2; y++ {
				for z := -2; z <= 2; z++ {
					ax, ay, az := abs(x), abs(y), abs(z)
					if (ax > 1 || ay > 1 || az > 1) && ((x == 0 && (ay == 2 || az == 2)) || (y == 0 && (ax == 2 || az == 2)) || (z == 0 && (ax == 2 || ay == 2))) {
						tx.SetBlock(pos.Add(cube.Pos{x, y, z}), Prismarine{}, nil)
					}
				}
			}
		}
		tx.SetBlock(pos, Conduit{}, nil)

		dry := &conduitTestState{id: "minecraft:drowned", health: 20}
		dryHandle := world.EntitySpawnOpts{Position: mgl64.Vec3{3.5, 100, 0.5}}.New(conduitTestEntityType{dry.id}, dry)
		tx.SetLiquid(cube.Pos{3, 100, 0}, Water{Still: true, Depth: 8})
		tx.AddEntity(dryHandle)

		c := tick(tx, 1)
		if !c.Active() || target(c) != dryHandle.UniqueID() {
			t.Fatalf("cycle 1: active=%v target=%d, want active target=%d", c.Active(), target(c), dryHandle.UniqueID())
		}

		// Drain the water at the mob's position: dry target must not take damage.
		tx.SetLiquid(cube.Pos{3, 100, 0}, nil)
		tx.SetBlock(cube.Pos{3, 100, 0}, Air{}, nil)
		_ = tick(tx, 2)
		if dry.health != 20 {
			t.Fatalf("dry target took damage: health=%v, want 20", dry.health)
		}

		// Put the mob back in water so target is definitely active, then deactivate conduit.
		tx.SetLiquid(cube.Pos{3, 100, 0}, Water{Still: true, Depth: 8})
		tx.SetBlock(pos.Add(cube.Pos{1, 1, 1}), Stone{}, nil)
		c = tick(tx, 3)
		if c.Active() || target(c) != -1 {
			t.Fatalf("deactivated conduit: active=%v target=%d, want inactive target=-1", c.Active(), target(c))
		}
	})
}
